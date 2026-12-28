package boot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/acpgate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/asrchat"
	"github.com/Tonyjh07/Aquarius/internal/adapter/asrdeepseek"
	"github.com/Tonyjh07/Aquarius/internal/adapter/asrfunasr"
	"github.com/Tonyjh07/Aquarius/internal/adapter/asropenai"
	"github.com/Tonyjh07/Aquarius/internal/adapter/asrwhisper"
	"github.com/Tonyjh07/Aquarius/internal/adapter/audioplay"
	"github.com/Tonyjh07/Aquarius/internal/adapter/blobfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/budget"
	"github.com/Tonyjh07/Aquarius/internal/adapter/characterfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/envhub"
	"github.com/Tonyjh07/Aquarius/internal/adapter/exchange"
	"github.com/Tonyjh07/Aquarius/internal/adapter/filesapi"
	"github.com/Tonyjh07/Aquarius/internal/adapter/gptsovitstts"
	"github.com/Tonyjh07/Aquarius/internal/adapter/ingestmic"
	"github.com/Tonyjh07/Aquarius/internal/adapter/jobproc"
	"github.com/Tonyjh07/Aquarius/internal/adapter/llm"
	"github.com/Tonyjh07/Aquarius/internal/adapter/memoryfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/micwin"
	"github.com/Tonyjh07/Aquarius/internal/adapter/mimotts"
	"github.com/Tonyjh07/Aquarius/internal/adapter/notify"
	"github.com/Tonyjh07/Aquarius/internal/adapter/outputfile"
	"github.com/Tonyjh07/Aquarius/internal/adapter/outputtts"
	"github.com/Tonyjh07/Aquarius/internal/adapter/probe"
	"github.com/Tonyjh07/Aquarius/internal/adapter/skillfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/starlarkrun"
	"github.com/Tonyjh07/Aquarius/internal/adapter/storejson"
	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/adapter/toolrun"
	"github.com/Tonyjh07/Aquarius/internal/adapter/ttsdeepseek"
	"github.com/Tonyjh07/Aquarius/internal/adapter/vadsilero"
	"github.com/Tonyjh07/Aquarius/internal/adapter/vitstts"
	"github.com/Tonyjh07/Aquarius/internal/adapter/zhconv"
	"github.com/Tonyjh07/Aquarius/internal/app"
	appsignal "github.com/Tonyjh07/Aquarius/internal/app/signal"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// assembleStores 装配存储面：会话树 store、附件库与记忆（全部落 profile 内，
// D110 修订①）。
func (w *wiring) assembleStores(ctx context.Context) error {
	// 信号总线（BUS）：进程级一个，流水与 dead letter 落 <profile>/signals；未打开会话的
	// 缺省订阅按配置的显式订阅算（与 Session 同一口径）。放在存储装配最前，各生产者与
	// 会话装配时都已可引用。
	w.signals = appsignal.New(appsignal.Options{
		Dir:         filepath.Join(w.profileDir, "signals"),
		Log:         w.logFrom,
		DefaultSubs: func() []port.SignalSubscription { return w.cfg.signalDefaultSubs() },
	})
	convDir := filepath.Join(w.profileDir, "conversations")
	store, err := storejson.NewWithKeep(convDir, w.cfg.backupKeep())
	if err != nil {
		return err
	}
	w.store = store
	w.sessionDir = convDir // /doctor 的会话一项要逐个解码（List 静默跳过坏文件，D306）
	// 每日花费预算台账（BUDGET）：与会话 JSON 同目录的 quota-YYYY-MM-DD.json；
	// 多会话共享同一份，重启从当天文件续账。文件损坏启动即报，不静默清零。
	if bg, berr := budget.New(convDir, systemClock{}, w.cfg.budgetLimits()); berr != nil {
		return berr
	} else {
		w.budget = bg
	}
	// 回收站（D311）：/rmconv 的删除落点；启动清扫超 30 天的条目（失败只告警，与附件 GC 同一姿态）。
	w.trashDir = filepath.Join(w.profileDir, "trash")
	w.runTrashGC(ctx, store)
	// 附件库（§4.2）：sha256 内容寻址存 <profile>/attachments（随 profile
	// 隔离，D110 修订①）；启动 GC 按全量会话引用清扫（引用收集不完整则跳过，宁可漏清不误删）。
	blobs, err := blobfs.New(filepath.Join(w.profileDir, "attachments"))
	if err != nil {
		return err
	}
	w.blobs = blobs
	w.blobFS = blobs
	w.runAttachmentGC(ctx, w.store, blobs)
	// 会话进出（/export 与 /import）：导入侧要往附件库回填归档里的字节，故与附件库同期。
	w.exchange = exchange.New(exchange.Options{Blobs: blobs})
	// 记忆（D23 布局）：全局 memories.md + 会话 <id>.memory.md（与会话树同目录）。
	mem, err := memoryfs.New(filepath.Join(w.profileDir, port.GlobalMemoryDoc), filepath.Join(w.profileDir, "conversations"))
	if err != nil {
		return err
	}
	w.mem = mem
	// 合并记忆（§6.3）：主存储 + 插件 resources 只读投影；宿主建好前 extras 为空。
	// 写/删与 /memory 编辑器仍走主存储（mem.Path 是 memoryfs 专有面）。
	w.merged = &mergedMemory{
		primary: mem,
		extras: func() []port.MemoryStore {
			// 内置回答者不在位时不投影 MCP resources（D337 决策 3 / D372）：插件选中时它是
			// 唯一的记忆所有者，关掉注入时更不该再混进一份只读投影。
			if w.memRoute != nil && !w.memRoute.BuiltinAnswering() {
				return nil
			}
			if w.host == nil {
				return nil
			}
			ready := w.host.Ready()
			out := make([]port.MemoryStore, 0, len(ready))
			for _, name := range sortedStoreNames(ready) {
				out = append(out, ready[name].Memory())
			}
			return out
		},
		log:     w.logFrom,
		timeout: 5 * time.Second, // 插件投影单次上限（卡死的插件不得拖垮 Turn）
	}
	// 记忆挂载点（D337）：默认回答者是内置文档记忆（叠了上面的 resources 投影），
	// 记忆插件启用后由 memRoute 改问插件。Agent 只认这一个句柄，切换在它背后发生。
	w.memRoute = newMemoryRoute(memoryfs.NewSource(w.merged), w.logFrom)
	return nil
}

// noteUnsupportedFor 返回服务端不认参数的记录回调（D34/D110②）：LLM 适配器剥离
// 重试成功后写回 config providers[<name>].unsupported_params（此后启动直接省略）；
// 写回失败只记日志（下次仍会剥离）。按 provider 名定位条目——fallback（D110②）
// 会按 provider 各建 client，回调须记到产生剥离的那一条。
func (w *wiring) noteUnsupportedFor(providerName string) func(string) {
	return func(field string) {
		w.log.Info(logging.LLM, "log.llm.param_rejected", "log.act.recorded_unsupported",
			"field", field, "provider", providerName)
		if err := persistConfig(w.cfgPath, func(generic map[string]any) {
			p := providerSection(generic, providerName)
			if p == nil {
				return // providers 结构被外部改动：放弃记录，下次启动仍会剥离
			}
			list, _ := p["unsupported_params"].([]any)
			for _, v := range list {
				if v == field {
					return // 已记录
				}
			}
			p["unsupported_params"] = append(list, field)
		}); err != nil {
			w.log.Warn(logging.LLM, "log.llm.param_record_failed", "log.act.retry_next_start", "err", err)
		}
	}
}

// noteServerCapFor 返回「端点不认某项服务端能力」的记录回调（D307）：与
// noteUnsupportedFor 同一套——发起方确认 400 指向哪一项，这里写回 config
// providers[<name>].unsupported_server_caps，此后启动与运行期都不再发。
//
// **不就地改内存里的 cfg**：消费方在本次运行里自己记住不再发（D34 的 `omit` 表同理），
// 免得配置在请求路径上被并发改写。
func (w *wiring) noteServerCapFor(providerName string) func(string) {
	return func(capName string) {
		w.log.Info(logging.LLM, "log.llm.cap_rejected", "log.act.recorded_unsupported_cap",
			"cap", capName, "provider", providerName)
		if err := persistConfig(w.cfgPath, func(generic map[string]any) {
			p := providerSection(generic, providerName)
			if p == nil {
				return // providers 结构被外部改动：放弃记录，下次启动仍会试一次
			}
			list, _ := p["unsupported_server_caps"].([]any)
			for _, v := range list {
				if v == capName {
					return // 已记录
				}
			}
			p["unsupported_server_caps"] = append(list, capName)
		}); err != nil {
			w.log.Warn(logging.LLM, "log.llm.cap_record_failed", "log.act.retry_next_start", "err", err)
		}
	}
}

// logServerCaps 装配期记一行该端点的生效能力（D307）。这是「host 猜出来的缺省」与
// 「用户显式声明的」唯一可见出口：真发出去 400 之前，想查为什么某项能力没生效只能看这行。
func (w *wiring) logServerCaps(p *providerConfig) {
	family := p.endpointFamily()
	if family == "" {
		family = i18n.T("log.llm.family_unknown")
	}
	caps := strings.Join(p.serverCaps().Names(), ",")
	if caps == "" {
		caps = i18n.T("log.llm.caps_none")
	}
	w.log.Info(logging.LLM, "log.llm.server_caps", "log.act.caps_resolved",
		"provider", p.Name, "family", family, "caps", caps)
}

// buildClient 构建 provider 客户端（D173）：base_url/tokenizer 构造期固化
// （port.LLM 不可热换）。密钥池在这里展开：一把钥匙一具 client（有的钥匙可能
// 解析失败——那种钥匙不进池，启动打一行警告而不是整体失败），多把时用 KeyPool
// 装饰器串起来（重试罩在 KeyPool 外面，见 stackDecorators）。
func (w *wiring) buildClient(p *providerConfig) (port.LLM, port.TokenCounter, error) {
	refs := p.keyRefs()
	keys := make([]decorate.KeyEntry, 0, len(refs))
	var counter port.TokenCounter
	var firstErr error
	for i, ref := range refs {
		key, err := resolveAPIKey(context.Background(), p.Name, ref, w.secrets, w.warnPlaintext)
		if err != nil {
			// 单把解析失败不打断启动：还有别的钥匙可用（D141 的「任一把可用即算配置完整」
			// 同一套规则）。一把都没有才算失败，用第一条错误报因。
			if firstErr == nil {
				firstErr = err
			}
			w.log.Warn(logging.LLM, "log.llm.key_unavailable", "log.act.skip_key_this_run",
				"provider", p.Name, "n", i+1, "err", err)
			continue
		}
		c, cnt, cerr := w.newLLMClient(p, key, w.noteUnsupportedFor(p.Name), true)
		if cerr != nil {
			return nil, nil, cerr
		}
		if counter == nil {
			counter = cnt
		}
		keys = append(keys, decorate.KeyEntry{Label: strings.TrimSpace(p.keyLabelAt(i)), LLM: c})
	}
	if len(keys) == 0 {
		if firstErr != nil {
			return nil, nil, firstErr
		}
		return nil, nil, fmt.Errorf("%s", i18n.Tf("cmd.asm.err.no_key", "provider", p.Name))
	}
	if len(keys) == 1 {
		return keys[0].LLM, counter, nil // 没有别的钥匙可换，轮换层没有存在意义
	}
	// 提示走 presentener 扇出：presenter 晚于 buildLLMs 才装配，故用惰性回调
	// （调用时才读 w.presenter），装配顺序不成为约束。
	pool := decorate.NewKeyPool(keys).
		OnRotate(func(ctx context.Context, from, to string) {
			w.emitNotice(ctx, i18n.Tf("cmd.asm.key.rotated", "from", from, "to", to))
		}).
		OnExhaust(func(ctx context.Context, until time.Time) {
			w.emitNotice(ctx, i18n.Tf("cmd.asm.key.exhausted", "provider", p.Name, "time", until.Format("15:04:05")))
		})
	return pool, counter, nil
}

// emitNotice 发一条面向用户的提示（presenter 未就绪时静默——装配早期没有界面可发）。
func (w *wiring) emitNotice(ctx context.Context, text string) {
	if w.presenter == nil {
		return
	}
	_ = w.presenter.Emit(ctx, port.NoticeEvent{Text: text})
}

// newLLMClient 建客户端本体（协议分派的唯一落点，D175 规则一）：config 里的 `kind`
// 词表与适配器的 `llm.Protocol` 是同一套，这里做一次映射就够，两处不会再各定义一遍。
// key 由调用方解析（密钥池逐把解析后再进来）。note 为 nil = 不记录服务端不认的参数
// （能力探测用：探测刻意发可能不被支持的参数，不该把结论记成正式请求的剥离清单）。
// rec = 留原始响应给 `/raw`（§7.1）：只有真正进会话的那条链要，探测不该占这个位置。
func (w *wiring) newLLMClient(p *providerConfig, key string, note func(string), rec bool) (*llm.Client, port.TokenCounter, error) {
	cfg := llm.Config{
		BaseURL: p.BaseURL, APIKey: key, Tokenizer: p.Tokenizer,
		Protocol:          llmProtocol(p.protocolKind()),
		UnsupportedParams: p.UnsupportedParams,
		NoteUnsupported:   note,
		Headers:           p.Headers,
		// D307：端点实测不认的服务端能力（启动注入 + 本次运行记录），三项协议共用一份。
		UnsupportedServerCaps: p.UnsupportedServerCaps,
		// D393：配置声明认的能力（前缀缓存断点用它决定标不标）。
		ServerCaps: p.serverCaps(),
	}
	// 探测（note == nil）刻意发可能不被支持的字段，结论不该写进正式清单（同 NoteUnsupported）。
	if note != nil {
		cfg.NoteServerCap = w.noteServerCapFor(p.Name)
	}
	if rec {
		// Agent 晚于客户端构造，故经 atomic 指针惰性取（调用时才读）。
		cfg.Trace = func(t port.WireTrace) {
			if a := w.agentPtr.Load(); a != nil {
				a.RecordWire(t)
			}
		}
	}
	c, cerr := llm.New(cfg)
	if cerr != nil {
		return nil, nil, cerr
	}
	var counter port.TokenCounter
	if cc, ok := any(c).(port.TokenCounter); ok {
		counter = cc
	}
	return c, counter, nil
}

// llmProtocol config 的 kind → 适配器协议标识（D175）。认得的词在这里一一对上；
// 不认得的词原样传给适配器，由适配器统一 fail-fast 报因——启动时的配置错误该由校验拦下
// （config.normalize 已拦），这里是第二道保险。
func llmProtocol(kind string) llm.Protocol {
	switch kind {
	case kindOpenAIResponses:
		return llm.ProtoResponses
	case kindAnthropic:
		return llm.ProtoAnthropic
	default:
		return llm.ProtoChat
	}
}

// buildLLMs 为 primary 与 fallback[] 各建一具客户端（含 fallback——避免降级时才
// 发现缺配置），填好降级链条目与逐 provider 计数器表。
// filesUploader 服务端文件解析上传口（D315）：purpose 空（显式关闭）或还没配 provider =
// nil（未接入，文档只走本地解析）。端点与密钥**借当前 primary provider**（D222 借用模式；
// provider/base_url 重启生效，构造期固化即可——能力位也是装配期取交的）。不做重试。
// filesUploader2 purpose/ttl 与上传口一并返回（SessionDeps 三个字段一次填齐；D315）。
func (w *wiring) filesUploader2(ctx context.Context) (port.FileUploader, string, time.Duration, error) {
	purpose, ttl, err := w.cfg.filesOptions()
	if err != nil {
		return nil, "", 0, err
	}
	up, err := w.filesUploader(ctx)
	return up, purpose, ttl, err
}

func (w *wiring) filesUploader(ctx context.Context) (port.FileUploader, error) {
	purpose, _, err := w.cfg.filesOptions()
	if err != nil {
		return nil, err
	}
	if purpose == "" || w.primary == nil {
		return nil, nil
	}
	key, err := resolveAPIKey(ctx, "files", w.primary.keyRefs()[0], w.secrets, w.warnPlaintext)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSuffix(w.primary.BaseURL, "/")
	return filesapi.New(filesapi.Options{BaseURL: base, APIKey: key}), nil
}

func (w *wiring) buildLLMs() error {
	// 插件模型注册表是跨 provider 共享的（D382）：每条 provider 链最内层都挂一层按名
	// 路由，插件启停只需要往这张表里加减，哪一家的链头都能立刻用到它。
	w.llmReg = newPluginModels()
	// 空态（D278 决策 3）：一条 provider 都没有时没有客户端可建。装一个只会回
	// 「还没有配置模型提供商」的占位实现，让后面的装配链照常走完——发消息时才报因，
	// 而不是在启动这里 fatal。
	if w.primary == nil {
		w.llmRoute = newLLMRoute(unconfiguredLLM{}, w.llmReg)
		w.client = w.llmRoute
		return nil
	}
	w.logServerCaps(w.primary)
	w.providerClients = make(map[string]port.LLM, len(w.cfg.Model.Providers))
	w.providerCounters = make(map[string]port.TokenCounter, len(w.cfg.Model.Providers))
	// 逐 provider 建客户端（D382）：`/model provider/model` 能在运行期把请求引到任一家，
	// 所以每家都得有链。启动时一次建好，比切换时现建省去并发与缓存两件事——构造一个
	// 客户端只是拼配置，不连网。
	fallbackSet := make(map[string]bool, len(w.cfg.Model.Fallback))
	for _, fb := range w.cfg.Model.Fallback {
		fallbackSet[fb.Provider] = true
	}
	for i := range w.cfg.Model.Providers {
		p := &w.cfg.Model.Providers[i]
		if p.Name != w.primary.Name {
			w.logServerCaps(p)
		}
		client, counter, err := w.buildClient(p)
		if err != nil {
			switch {
			// D278 决策 3 的延伸，但只对 gui 成立：首跑模板写的是 `secret:DEEPSEEK_API_KEY`，
			// 机器上没设这个变量是常态；把用户挡在主窗之外，用户连设置窗都进不去补 key。
			// repl / tui 没有设置窗，缺密钥仍是启动期报因（D141 的原规则）。
			case p.Name == w.primary.Name && w.cfg.UI.Kind == "gui":
				w.note(logging.LevelWarn, logging.LLM, "log.llm.provider_unconfigured",
					"log.act.start_without_key", "provider", p.Name, "err", err)
				client, counter = unconfiguredLLM{err: err}, nil
			case p.Name == w.primary.Name:
				return err
			// 降级目标缺密钥只丢这一条降级链，不影响主链启动；否则一条配错的 fallback
			// 又把整个程序按回 fatal，与上面同一个道理。非 gui 形态沿用原规则。
			case fallbackSet[p.Name] && w.cfg.UI.Kind != "gui":
				return err
			// gui 下的降级目标缺密钥：只丢这条降级链。与「没人引用的 provider 建不出来」
			// 分开记——前者的后果是那条兜底路径没了，后者只是暂时切不过去。
			case fallbackSet[p.Name]:
				w.note(logging.LevelWarn, logging.LLM, "log.llm.provider_unconfigured",
					"log.act.fallback_skipped", "provider", p.Name, "err", err)
				continue
			default:
				// 声明了但没人引用的 provider（既不主也不降级）：建不出来就先空着，
				// 真有人切过去时 setHead 会明确报「当前不可用」，不会静默发错端点。
				w.note(logging.LevelWarn, logging.LLM, "log.llm.provider_unconfigured",
					"log.act.provider_skipped", "provider", p.Name, "err", err)
				continue
			}
		}
		// D356：每家链最内层换成插件路由层——请求模型名命中插件模型走插件（照样吃
		// 截断/审计/重试），没命中回落该 provider 的裸客户端；Models 并集让 /model
		// 选得到插件模型。外面再套一层打标器：清单里每项带上它属于哪家（D382），
		// 插件模型不带标（它们不挂在任何 provider 上）。
		route := newLLMRoute(newProviderTag(p.Name, client), w.llmReg)
		w.providerClients[p.Name] = route
		if counter != nil {
			w.providerCounters[p.Name] = counter
		}
		if p.Name == w.primary.Name {
			w.llmRoute = route
		}
	}
	w.client = w.llmRoute
	// 降级链条目（D173）：只放**配置里声明的降级项**。链头在装配链时按 provider 拼
	// （stackDecorators），同一条降级项对不同链头含义不变——它只是「这一家失败之后
	// 试哪家」。
	w.fallbackEntries = nil
	for _, fb := range w.cfg.Model.Fallback {
		p := w.cfg.Model.byName(fb.Provider)
		if p == nil {
			return fmt.Errorf("%s", i18n.Tf("cmd.asm.err.fallback_missing", "provider", fb.Provider))
		}
		if w.providerClients[fb.Provider] == nil {
			continue // 客户端没建起来（gui 已记告警），这条降级项不参与拼链
		}
		target := fb.Model
		if target == "" {
			target = p.models0()
		}
		// D204：降级目标带自己那份合并后的采样参数（model.sampling 叠该模型的覆盖），
		// 由降级装饰器在改写模型名时一并换上——模型名在装饰器里才确定，参数得跟着走。
		sampling := w.cfg.Model.samplingFor(fb.Provider, target)
		w.fallbackEntries = append(w.fallbackEntries, decorate.FallbackEntry{
			Name: fb.Provider, LLM: nil, Model: target, Sampling: &sampling,
		})
	}
	return nil
}

// focusID 焦点会话的 ID（事件寻址用）。走会话上的原子镜像而不是 s.cur：装饰器在会话
// goroutine 之外调用，直接读当前树会和切会话抢同一块内存。
func (w *wiring) focusID() conversation.ID {
	if s := w.sessPtr.Load(); s != nil {
		return s.LiveID()
	}
	return ""
}

// injector 注入端口的现取：交给外壳按目标会话挑槽（多实例），外壳未就绪时没有可用
// 会话——三个后台观察者都在装配早期就把这个闭包收了去，只能惰性取。
func (w *wiring) injector() port.Injector {
	if h := w.sessHostPtr.Load(); h != nil {
		return h
	}
	return nil
}

// buildPresenter 装配输出器扇出（D28/D14）：Presenter 装饰器包住实际 UI，仅
// output.notify 开启时装配；app 与 repl 均不感知输出器，Deliver 失败只记日志（§5.7）。
func (w *wiring) buildPresenter() {
	if w.ctlEvents == nil {
		w.ctlEvents = ctl.NewEventLog(0)
		w.ctlConfirms = newConfirmBroker(w.ctlEvents)
	}
	var outs []port.OutputAdapter
	if w.cfg.Output.Notify {
		// 通知走界面提供的进程内通知口（D415）：Windows GUI 是托盘气泡/系统 toast，无子进程。
		// 当前界面或平台没有该能力（repl/TUI/服务器、非 Windows）→ 跳过并记一行，不挂
		// 只会反复报错的输出器。
		if n := desktopNotifierFrom(w.ui); n != nil && n.CanNotify() {
			w.notifier = n
			outs = append(outs, notify.New(n.Notify))
		} else {
			w.note(logging.LevelWarn, logging.UI, "log.ui.notify_unavailable", "log.act.skip")
		}
	}
	if w.cfg.Output.TTS && w.ttsSynth != nil {
		out, err := outputtts.New(outputtts.Config{
			Synth:  w.ttsSynth,
			Player: w.player,
			Blobs:  w.blobs,
			Voice:  w.cfg.Audio.TTS.Voice,
			Design: w.cfg.Audio.TTS.Design,
			Style:  w.cfg.Audio.TTS.Style,
			Tags:   w.cfg.Audio.TTS.Tags,
			Log:    w.logFrom,
		})
		if err != nil {
			w.note(logging.LevelWarn, logging.UI, "log.ui.tts_output_unavailable",
				"log.act.voice_off", "err", err)
		} else {
			w.ttsOut = out
			outs = append(outs, out)
		}
	}
	// 回答镜像（output.file）：路径非空才装配；空 = 关闭。设置窗保存可运行期切换/摘除。
	if raw := strings.TrimSpace(w.cfg.Output.File); raw != "" {
		w.fileOut = outputfile.New(w.profileDir, raw)
		outs = append(outs, w.fileOut)
	}
	// 事件寻址（多会话）：焦点门贴着界面，只把焦点会话的增量放进转写区；输出器在它外层，
	// 后台会话跑完照样发通知。会话出口再套一层 Scoped 盖 ID（下面那行），顺序是契约。
	// 服务器角色不装焦点门：连接层按订阅会话过滤，各端视图互不干扰。
	var inner port.Presenter = decorate.FocusGate(w.ui, w.focusID)
	if w.role == RoleServer {
		inner = w.ui
	}
	w.presenter = &outputsPresenter{
		inner: w.wrapPresenterTap(inner),
		outs:  outs,
		log: func(err error) {
			w.note(logging.LevelWarn, logging.UI, "log.ui.output_failed",
				"log.act.dropped", "err", err)
		},
	}
	// 会话出口：盖 ID 的那层**每会话一份**，由 sessionHost 造槽时建（共用一份就只能
	// 盖焦点会话的 ID，后台会话的增量会被焦点门认成自己的）。顺序仍是契约：
	// scoped → outputs → focusGate → 界面。
	// 上次崩过就在这里说一声：提示一次即记账，同一个报告不会每次启动都弹（D299）。
	w.noticePendingCrash(context.Background())
}

// assembleAudio 装配语音端口（D179/D222）：录音/播放恒在（未配置时执行报因），识别与
// 合成按 audio.* 的协议位与端点现建——可以独立填，也可以借 model.providers 里的条目。
// 配错（借的条目不存在、密钥取不到、本地模型读不到）只让该能力不可用——启动时已提示，
// 不阻断对话。
func (w *wiring) assembleAudio(ctx context.Context) {
	// D356：语音两槽位先立容器——内置选型建出来后填进去，插件接管只换槽位内里，
	// 消费者（ingestmic / outputtts / 语音键）只见容器。
	w.asrRoute = newTranscribeRoute(nil)
	w.ttsRoute = newSynthesizeRoute(nil)
	// D316：deepseek 识别单段上限 120 秒——录音硬顶联动降到同一根线，整段模式最长也
	// 只能录到那里；其他后端保持 240 秒（VAD 关时的启动警告在 bootstrap_profile）。
	recMax := time.Duration(0)
	if w.cfg.Audio.ASR.Kind == kindDeepSeek {
		recMax = deepseekSegmentCap
	}
	w.recorder = micwin.New(micwin.Options{MaxDuration: recMax})
	w.player = audioplay.New()

	if w.cfg.Audio.ASR.configured() {
		if c, why := w.buildASR(ctx); why != "" {
			w.note(logging.LevelWarn, logging.Audio, "log.audio.asr_unavailable",
				"log.act.voice_input_off", "why", why)
		} else {
			w.asrRoute.setBuiltin(c)
			w.asr = w.asrRoute
		}
	}

	if w.cfg.Audio.TTS.configured() {
		if c, why := w.buildTTS(ctx); why != "" {
			w.note(logging.LevelWarn, logging.Audio, "log.audio.tts_unavailable",
				"log.act.voice_off", "why", why)
		} else {
			w.ttsRoute.setBuiltin(c)
			w.ttsSynth = w.ttsRoute
		}
	}

	// 语音键与 /mic 共用同一摄取器：录 → 分段 → 附件库 → 逐段转写。
	// 分段关掉时注入整段实现，下游因此只有一条路径（D295）。
	w.mic = ingestmic.New(w.recorder, w.blobs, w.asr, w.cfg.Input.Language, w.segmenterFactory())
}

// segmenterFactory 每次采集现开一个分段器（D295：检测器带跨帧隐状态，不能跨采集复用）。
//
// 关掉分段（`audio.vad.enabled=false`）返回整段实现——行为与分段能力上线前一致。
// 参数配错（阈值越界）不该让语音整个不可用：退回整段并记一条警告，语音还能用。
func (w *wiring) segmenterFactory() func() (port.SpeechSegmenter, error) {
	if !w.cfg.Audio.VAD.enabled() {
		return func() (port.SpeechSegmenter, error) { return vadsilero.NewWhole(), nil }
	}
	opts := vadsilero.Options{
		Threshold:    w.cfg.Audio.VAD.thresholdOrDefault(),
		MinSilence:   w.cfg.Audio.VAD.minSilenceOrDefault(),
		MinSpeech:    w.cfg.Audio.VAD.minSpeechOrDefault(),
		SpeechPad:    w.cfg.Audio.VAD.padOrDefault(),
		NegThreshold: w.cfg.Audio.VAD.negThresholdOrDefault(),
	}
	return func() (port.SpeechSegmenter, error) {
		seg, err := vadsilero.New(opts)
		if err != nil {
			w.note(logging.LevelWarn, logging.Audio, "log.audio.vad_fallback",
				"log.act.use_whole_recording", "why", err.Error())
			return vadsilero.NewWhole(), nil
		}
		return seg, nil
	}
}

// buildASR 按 audio.asr.kind 现建识别适配器。第二个返回值非空 = 不可用的原因。
func (w *wiring) buildASR(ctx context.Context) (port.Transcriber, string) {
	ch := &w.cfg.Audio.ASR
	if ch.Kind == kindASRWhisper {
		// 本地引擎不需要端点与密钥，只读模型文件。
		c, err := asrwhisper.New(asrwhisper.Config{ModelPath: ch.ModelPath, Blobs: w.blobs})
		if err != nil {
			return nil, err.Error()
		}
		if conv, err := zhconv.New(zhconv.ModeTW2SP); err != nil {
			w.note(logging.LevelWarn, logging.Audio, "log.audio.zhconv_unavailable",
				"log.act.keep_raw", "err", err)
			return c, ""
		} else {
			return &zhSimplifier{inner: c, conv: conv, logf: func(err error) {
				w.note(logging.LevelWarn, logging.Audio, "log.audio.zhconv_failed",
					"log.act.keep_raw", "err", err)
			}}, ""
		}
	}
	ep, why := w.cfg.audioProvider("asr")
	if why != "" {
		return nil, why
	}
	key, err := resolveAPIKey(ctx, i18n.T("cmd.asm.name.asr"), ep.KeyRef, w.secrets, w.warnPlaintext)
	if err != nil {
		return nil, err.Error()
	}
	switch ch.Kind {
	case kindASROpenAI:
		c, err := asropenai.New(asropenai.Config{
			BaseURL: ep.BaseURL, APIKey: key, Model: ch.Model, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewTranscriberRetry(c), ""
	case kindASRFunASR:
		c, err := asrfunasr.New(asrfunasr.Config{
			BaseURL: ep.BaseURL, APIKey: key, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewTranscriberRetry(c), ""
	case kindDeepSeek: // D316：multipart 只带 file，无语种参数
		c, err := asrdeepseek.New(asrdeepseek.Config{
			BaseURL: ep.BaseURL, APIKey: key, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewTranscriberRetry(c), ""
	default: // kindChatAudio
		c, err := asrchat.New(asrchat.Config{
			BaseURL: ep.BaseURL, APIKey: key, Model: ch.Model, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewTranscriberRetry(c), ""
	}
}

// buildTTS 按 audio.tts.kind 现建合成适配器。第二个返回值非空 = 不可用的原因。
func (w *wiring) buildTTS(ctx context.Context) (port.Synthesizer, string) {
	ch := &w.cfg.Audio.TTS
	ep, why := w.cfg.audioProvider("tts")
	if why != "" {
		return nil, why
	}
	key, err := resolveAPIKey(ctx, i18n.T("cmd.asm.name.tts"), ep.KeyRef, w.secrets, w.warnPlaintext)
	if err != nil {
		return nil, err.Error()
	}
	switch ch.Kind {
	case kindTTSVITS:
		// 语种不取 input.language：那是「录音说什么话」的提示，合成要说的是播报
		// 文本，由服务端自己判断更准（VITS 的 lang=auto 就是干这个的）。
		c, err := vitstts.New(vitstts.Config{
			BaseURL: ep.BaseURL, APIKey: key, Speaker: ch.Voice, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewSynthesizerRetry(c), ""
	case kindTTSGPTSovits:
		c, err := gptsovitstts.New(gptsovitstts.Config{
			BaseURL: ep.BaseURL, RefAudio: ch.Voice, PromptText: ch.Design, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewSynthesizerRetry(c), ""
	case kindDeepSeek: // D316：音色只认 stella/tide（归一化已拦），JSON 裸字节响应
		c, err := ttsdeepseek.New(ttsdeepseek.Config{
			BaseURL: ep.BaseURL, APIKey: key, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewSynthesizerRetry(c), ""
	default: // kindChatAudio
		c, err := mimotts.New(mimotts.Config{
			BaseURL: ep.BaseURL, APIKey: key, Model: ch.Model, Blobs: w.blobs,
		})
		if err != nil {
			return nil, err.Error()
		}
		return decorate.NewSynthesizerRetry(c), ""
	}
}

// deepseekSegmentCap deepseek 识别单段上限 120 秒（D316）：录音硬顶联动到同一根线。
const deepseekSegmentCap = 120 * time.Second

// zhSimplifier 在识别结果上加一道繁转简（本地引擎默认输出繁体）。
//
// 为什么不在适配器里做：转换是「中文的书写习惯」而不是「whisper 协议的一部分」，
// 别的引擎换成输出简体时这道包装自然就撤掉了。转换失败只降级（保持原文），不报错。
type zhSimplifier struct {
	inner port.Transcriber
	conv  converter
	// logf 转换失败的落点（装配处接到 stderr；nil = 不记）。
	logf func(error)
}

// converter 繁转简的能力（*zhconv.Converter 满足该接口；测试可注入会失败的那种）。
type converter interface {
	Convert(text string) (string, error)
}

// Transcribe 转写后把繁体转成简体。
func (z *zhSimplifier) Transcribe(ctx context.Context, audio conversation.BlobRef, lang string) (string, error) {
	text, err := z.inner.Transcribe(ctx, audio, lang)
	if err != nil {
		return text, err
	}
	out, convErr := z.conv.Convert(text)
	if convErr != nil {
		if z.logf != nil {
			z.logf(convErr)
		}
		return text, nil
	}
	return out, nil
}

// closeAudio 收尾：停播放并清临时文件。
func (w *wiring) closeAudio() {
	if w.ttsOut != nil {
		w.ttsOut.Close()
	}
	w.silence()
}

// silence 停掉正在播放的语音（停止键与退出共用）。
func (w *wiring) silence() {
	if w.player != nil {
		w.player.Stop()
	}
}

// assembleTools 装配内置工具 + ToolRunner 门面（D25：查找/权限判定/确认/超时/裁剪）。
// 后台任务（§5.8/D8）：日志写入磁盘 <profile>/jobs，任务表内存态。
func (w *wiring) assembleTools(ctx context.Context, confirmer port.Confirmer, asker port.Asker) error {
	if err := w.assembleDelegates(ctx, confirmer); err != nil {
		return err
	}
	// 密钥读面交给任务管理器（SEC-4）：引用在 Start 里解析，spec 本身只留占位符，
	// 台账、日志头与任务列表因此天然只见名字。
	jobs, err := jobproc.New(filepath.Join(w.profileDir, "jobs"), jobproc.Options{Secrets: w.modelSecrets()})
	if err != nil {
		return err
	}
	w.jobMgr = jobs
	// D189：任务收尾观察者阻塞在 JobManager.Wait 上（完成事件，不轮询），终态注入 + 唤醒；
	// 注入端口延迟取（会话在工具装配之后才建好），Wake 走 UI 的空闲唤醒通道。
	w.jobWatch = app.NewJobWatcher(app.JobWatcherOptions{
		Jobs:     jobs,
		Injector: w.injector,
		Bus:      w.signals,
		Wake:     w.uiWake,
		// D264：报告送达并写入磁盘后才销账。销早了，退出时那一段「已结束、报告在路上」
		// 就成了既没有报告、也没有对账的静默丢失。
		Landed: func(id port.JobID) {
			if err := jobs.Settle(context.Background(), id); err != nil {
				w.note(logging.LevelError, logging.Job, "log.job.settle_failed",
					"log.act.deferred_next_start", "id", id, "err", err)
			}
		},
		Log:    w.logFrom,
		Notify: w.cfg.Tasks.Notify,
	})
	autoBackground := w.cfg.Tasks.autoBackgroundEnabled()
	w.jobs = app.NewWatchingJobs(jobs, w.jobWatch, autoBackground)
	// D190：观察器与任务收尾是两件事——任务有终态（等完成事件），观察器盯不确定的
	// 外部状态（按模型给的节奏取样）。探针走端口，注入与唤醒复用同一条通道。
	// 密钥读面交给探针（SEC-5）：kind=command 的引用在 exec 之前展开，
	// WatchSpec.Target 本身不动，watch_list 与命中报告因此只见占位符。
	prober := probe.New()
	prober.Secrets = w.modelSecrets()
	w.watcher = app.NewWatcher(app.WatcherOptions{
		Prober:   prober,
		Injector: w.injector,
		Bus:      w.signals,
		Wake:     w.uiWake,
		Log:      w.logFrom,
	})
	toolTimeout := time.Duration(w.cfg.Limits.ToolTimeoutSec) * time.Second
	if w.cfg.Limits.ToolTimeoutSec <= 0 {
		toolTimeout = 60 * time.Second
	}
	w.toolTimeout = toolTimeout
	maxOutput := w.cfg.Limits.ToolOutputChars
	if maxOutput <= 0 {
		maxOutput = 20000
	}
	// D197：联网能力按配置顺序装配（缺密钥只警告并跳过该家）；未配置 = nil，工具
	// 照常注册但执行时明确报因。
	webSearch, webFetch := w.buildWeb(ctx)
	// D201：技能清单（config 追加根在前，<profile>/skills 恒垫底）。坏技能只记警告，
	// 不阻断启动——先扫一次，把跳过的条目打到 stderr（/skill 里也能再看）。
	skills := skillfs.New(skillfs.Options{
		Dirs: append(append([]string{}, w.cfg.Skills.Dirs...),
			filepath.Join(w.profileDir, "skills")),
		Disabled: w.cfg.Skills.Disabled, // HOST-4：隐藏的内置技能（启动即不出现）
	})
	for _, warn := range skills.Warnings(ctx) {
		w.note(logging.LevelWarn, logging.Skill, "log.skill.entry_skipped",
			"log.act.skip", "text", warn)
	}
	w.skills = skills
	// D202：安装面内核（副本落 `<profile>/skills`、git 检出进 `skill-cache`、台账
	// `skill-installs.json`）。装配根在 internal/boot/skillsadmin.go 把安装器适配成
	// uiapi.SkillsAdmin / app.SkillAdmin 两套消费方接口。
	installer, err := skillfs.NewInstaller(skillfs.InstallOptions{
		Root:       filepath.Join(w.profileDir, "skills"),
		CacheDir:   filepath.Join(w.profileDir, "skill-cache"),
		LedgerPath: filepath.Join(w.profileDir, "skill-installs.json"),
		Catalog:    skills,
		Log:        w.logFrom,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.asm.err.skill_installer"), err)
	}
	w.skillInstall = installer
	// 角色卡目录（§5.17）：`<profile>/characters`。卡目录是唯一事实来源，坏条目在 List 里
	// 带警告跳过；导入 / 删除经同一份 app.CharacterAdmin（命令面与设置窗共用）。
	charStore, err := characterfs.New(characterfs.Options{
		Root: filepath.Join(w.profileDir, "characters"),
		Log:  w.logFrom,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.asm.err.characters_dir"), err)
	}
	w.characters = charStore
	hostFacts := w.hostFacts() // HOST-2：与 `@host` 常驻块同源
	builtinTools := toolbuiltin.New(toolbuiltin.Deps{
		Memory: w.merged,
		PathOf: func(name string) (string, bool) {
			p, err := w.mem.Path(name)
			return p, err == nil
		},
		Jobs:           w.jobs,
		ToolTimeout:    toolTimeout,
		AutoBackground: w.cfg.Tasks.AutoBackground,
		OnJobCall: func(callID tool.CallID, j port.Job) {
			if h, ok := w.ui.(interface{ NoteJobCall(tool.CallID, port.JobID) }); ok {
				h.NoteJobCall(callID, j.ID)
			}
		},
		OnJobWait: func(sid conversation.ID, callID tool.CallID, j port.Job, waiting bool) {
			if h, ok := w.ui.(interface {
				NoteJobWait(conversation.ID, tool.CallID, port.Job, bool)
			}); ok {
				h.NoteJobWait(sid, callID, j, waiting)
			}
		},
		Secrets:     w.modelSecrets(),
		SecretAdmin: w.modelSecretAdmin(),
		SecretAudit: w.audit,
		Sandbox:     w.sandboxDir,
		Blobs:       w.blobs,
		Vision:      w.cfg.Model.chainCaps().Vision,
		Computer:    computerAdapter(w.cfg.computerEnabled()),
		Asker:       asker,
		Watches:     w.watcher,
		WebSearch:   webSearch,
		WebFetch:    webFetch,
		WebCount:    w.cfg.Web.Search.Count,
		WebMaxChars: w.cfg.Web.Fetch.MaxChars,
		// SignalHistory 信号流水查询（BUS）：只在配置了 signals.agent 时交给工具，默认
		// 不声明 signal_history（不给既有用户的工具表凭空多一项）。
		SignalHistory: func() port.SignalHistory {
			if w.cfg.signalsEnabled() {
				return w.signals
			}
			return nil
		}(),
		Skills:         skills,      // D201：skill 工具（nil 时工具明确报「本构建未提供」）
		Delegates:      w.delegates, // §5.18：零可用代理时这三个工具不注册
		DelegateAgents: w.delegateAgents,
		// HOST-2：host_help 的事实面与 `@host` 常驻块同源；命令清单经原子槽取会话快照
		// （工具装配早于会话构造，取用时已就绪）。
		Host: toolbuiltin.HostFacts{
			Surface:  hostFacts.Surface,
			Render:   hostFacts.Render,
			DataDir:  hostFacts.DataDir,
			Sandbox:  w.sandboxDir,
			Commands: sessionCommands{p: &w.sessPtr},
		},
	}) // D143：内置工具禁用集（config tools.disabled 推导；启动期定值，运行期经
	// toolsAdmin.SetBuiltinEnabled 热更——不再装配期摘 think）。
	w.disabledTools = newDisabledHolder(w.builtinDisabled())
	// SRV4b：服务器角色把环境工具替换成运行端代理，保持原注册序与声明字节不变；
	// 全量端本地模式 envHub=nil，工具面与从前完全一致。
	if w.envHub != nil {
		for i, t := range builtinTools {
			if toolbuiltin.IsEnvTool(t.Spec().Name) {
				builtinTools[i] = envhub.NewProxyTool(t, w.envHub)
			}
		}
	}
	// 呈现模式（D319，实验性）：词表外启动报错；ptc 档模型面只发 run_code 一个声明。
	toolsMode, err := w.cfg.Tools.toolsMode()
	if err != nil {
		return err
	}
	// 脚本执行限额（D320，tools.ptc 四键）：工具描述里的预算数字随这份配置现取。
	ptcLimits, err := w.cfg.Tools.PTC.ptcLimits()
	if err != nil {
		return err
	}
	// 折叠规则（TSC-4，tools.defer）：缺省折叠 MCP；空表 = 不折叠。
	deferRules, err := w.cfg.Tools.deferRules()
	if err != nil {
		return err
	}
	w.runner = toolrun.New(toolrun.Options{
		Tools:         builtinTools,
		Disabled:      w.disabledTools.snapshot(),
		Confirmer:     confirmer,
		Level:         w.levelFor,
		Overrides:     w.policy.Get,
		Permit:        w.permitOverride,
		Sensitive:     w.sensitiveRoots(),
		SandboxPath:   w.sandboxDir,
		Timeout:       toolTimeout,
		MaxOutput:     maxOutput,
		PTC:           toolsMode == "ptc",
		Defer:         deferRules,
		CatalogTokens: ptcLimits.CatalogTokens,
		Pinned:        ptcLimits.Pinned,
	})
	if toolsMode == "ptc" {
		// run_code 与 context_compact 同权经 Add 接入；脚本内调用回到 runner 自身
		//（确认、裁剪、超时同一条链），stub 生成用全量声明快照（含 MCP 动态工具）。
		w.runner.Add(starlarkrun.New(starlarkrun.Deps{
			Inner:  w.runner,
			Limits: ptcLimits,
			Log:    w.logFrom,
			AllSpecs: func() []tool.Spec {
				specs, err := w.runner.AllSpecs(context.Background())
				if err != nil {
					return nil
				}
				return specs
			},
		}))
		// kv 是「名, 值」成对给（与 i18n.Tf 同一套）：单给一个值不会被填进 {mode}，
		// 占位符原样印在终端上。
		w.note(logging.LevelWarn, logging.Boot, "log.boot.ptc_experimental", "log.act.mode", "mode", toolsMode)
	}
	// Tier-1 插件：私有目录与 Host 的接线在这里，注册表只做清单校验（禁用不产生副作用）。
	// 工具源的挂载与记忆接管要按 D340 的顺序来（先撤内置 memory_* 再挂源再启用），
	// 落在会话装配之后那一处。
	w.assembleTierOne(confirmer, builtinTools)
	// P4-6：任务与委派都已就位，把面板数据面发布到原子槽（UI 构造得更早），再让界面
	// 登记变更订阅。订阅放在这里而不是 UI 构造里，是因为管理器此刻才存在。
	w.publishJobPanels()
	return nil
}

// publishJobPanels 发布任务面板数据面，并让界面挂上变更订阅（P4-6）。
//
// 停止用的面是 `w.jobs` / `w.delegates`，即套了收尾观察者装饰器的那两份：管理器本体
// 被人从面板上停掉时，观察者不会知道，模型会再收到一条「任务已结束」的注入。
func (w *wiring) publishJobPanels() {
	w.jobPanels.Store(jobPanels{
		jobs:          w.jobs,
		jobKill:       w.jobs,
		jobDetach:     w.jobs,
		jobWatch:      w.jobMgr,
		delegateRuns:  w.delegateMgr,
		delegateKill:  w.delegates,
		delegateWatch: w.delegateMgr,
	})
	// 订阅只有 GUI 需要（面板在事件循环 goroutine 里读表）；repl/TUI 没有这块面。
	if starter, ok := w.ui.(interface{ StartJobWatch() }); ok {
		starter.StartJobWatch()
	}
}

// assembleDelegates 外部代理转交（§5.18/D244）：配置 → acpgate → 收尾观察者 → 装饰器。
//
// 零可用代理不是错误：工具面里不出现 delegate*，/delegate 给配置指引——比「注册一个必然
// 失败的工具」诚实。可用性是装配期快照（PATH 不随运行变）。
func (w *wiring) assembleDelegates(ctx context.Context, confirmer port.Confirmer) error {
	logf := w.logFrom
	// 当前会话（D261 无人应答判定）：走已发布的事实快照无锁读，跨 goroutine 安全
	// （转交观察者与确认回落都不在会话 goroutine 里）。
	current := func() conversation.ID {
		if s := w.sessPtr.Load(); s != nil {
			return conversation.ID(s.Facts().ConvID)
		}
		return ""
	}
	opts, err := w.cfg.delegateOptions(w.secrets, confirmer, current, logf)
	if err != nil {
		return err
	}
	// 放行策略（D280）：与本地工具共用一张表，来源维区分两条线。
	opts.Overrides = w.policy.Get
	opts.Sensitive = w.sensitiveRoots()
	// D269：台账与任务台账同目录——这两份台账回答的是同一类问题「上次退出时还有什么没收尾」。
	opts.LedgerPath = filepath.Join(w.profileDir, "jobs", "delegates.json")
	mgr := acpgate.New(opts)
	w.delegateMgr = mgr
	w.delegateWatch = app.NewDelegateWatcher(app.DelegateWatcherOptions{
		Delegates: mgr,
		Injector:  w.injector,
		Bus:       w.signals,
		Wake:      w.uiWake,
		Settle:    mgr.Settle,
		Log:       logf,
	})
	w.delegates = app.NewWatchingDelegates(mgr, w.delegateWatch)
	w.delegateAgents = mgr.Available(ctx)
	return nil
}

// maxContextBudget 装配与截断共用的上下文预算（D177）：min(当前模型窗口, 全局上限)。
// 压缩阈值（Agent）、/usage 占用、装饰器硬保底截断三处必须同源——各算各的就会出现
// 「界面说还有空间，发出去却被服务端拒」这种最难查的分叉。全局值 <= 0 时用内置缺省。
func (w *wiring) maxContextBudget() int {
	global := w.cfg.Limits.MaxContextTokens
	if global <= 0 {
		global = app.DefaultMaxContextTokens
	}
	return w.cfg.Model.effectiveMaxContext(global)
}

// modelCatalog 实现 app.ModelCatalog、app.ModelProbe 与 app.ModelSwitcher（`/model` 的
// 装配根一半）。三者合在一个类型里，因为都只触 `wiring` 的同一份启动期快照、同一个
// cfgWriter；但**在 app 侧仍是三个接口**——读侧是纯查询，切换与探测都是带副作用的动作。
type modelCatalog struct{ w *wiring }

var (
	_ app.ModelCatalog  = modelCatalog{}
	_ app.ModelProbe    = modelCatalog{}
	_ app.ModelSwitcher = modelCatalog{}
)

// Models /model 无参的可用清单：服务端名字表 + 配置里的能力位/窗口（D177）。
func (c modelCatalog) Models(ctx context.Context) ([]port.ModelInfo, error) {
	return c.w.listModels(ctx)
}

// Current 当前 provider / 能力 / 降级链 / 预算的静态快照（启动期确定，切换 = 重启生效）。
//
// D382 之后「当前」有两层，这里各取各的那一份：
//   - Provider 与 Chain 取**运行态**（`/model provider/model` 切到哪家就是哪家）——
//     请求此刻发往那里，链的排序也按那家重排（重启后落盘的也是这个顺序）。
//   - Caps 与 Budget 取**启动快照**：能力位、上下文预算、压缩阈值在会话构造时就定了，
//     运行中换家不会重算。两者不一致时 Pending 为真，展示面据此说清楚「要重启」。
func (c modelCatalog) Current() app.ModelStatus {
	run := c.w.currentRun()
	st := app.ModelStatus{Provider: run.Provider, Budget: c.w.contextBudget()}
	// 能力位按「整链取与」给出。nil 与「三项都关」是两件事：前者表示装配根根本没接
	// 模型服务（测试或未接线），展示面改从 Chain 推导；后者是明确的「声明了但全关」。
	caps := c.w.cfg.Model.chainCaps()
	st.Caps = &caps
	st.Chain = c.w.cfg.Model.modelChainOf(run.Provider, run.Model)
	st.Pending = run.Provider != c.w.cfg.Model.primaryName() || run.Model != c.w.cfg.Model.Name
	return st
}

// Probe 能力探测（D174）：造一次性客户端 → 真请求 → 写回 config → 返回逐项结论。
func (c modelCatalog) Probe(ctx context.Context, model string) (app.ProbeReport, error) {
	return c.w.probeModel(ctx, model)
}

// Resolve 解析并校验模型引用（CFGSC）：**不写 config**——会话内切模型只改本会话，
// 部署那份是「新会话的初值」。带 provider 的写法在这里就把家认下来，Apply 据此换链头。
func (c modelCatalog) Resolve(name string) (port.ModelRef, error) {
	return c.w.resolveModel(name)
}

// Apply 把运行态位置切过去（provider 链头 + 请求模型）。名字已经由 Resolve 校验过。
func (c modelCatalog) Apply(r port.ModelRef) { c.w.setRunModel(r.Provider, r.Model) }

// levelFor 这一轮该用哪一档权限：按 ctx 里的会话 ID 找它的活槽，取不到退回焦点会话，
// 再取不到用部署默认档（宿主还没建起来的启动期）。
//
// 为什么按 ctx：档位是会话级设置，而判定发生在某一轮里。读进程级的那一份，两个会话
// 各改一档就互相盖掉——A 调到 full-access，B 的调用也按 full-access 判。
func (w *wiring) levelFor(ctx context.Context) perm.Level {
	if h := w.sessHostPtr.Load(); h != nil {
		if s := h.sessionFor(ctx); s != nil {
			return s.LevelNow()
		}
	}
	return w.defaultLevel()
}

// unattendedFor 同一条规则，管的是无人值守开关（确认链与提问链现取）。
func (w *wiring) unattendedFor(ctx context.Context) bool {
	// 任务发起的轮一律非交互（AUTO）：矩阵内照常执行、矩阵外当场拒绝，不弹确认不挂起。
	if port.TaskRunFrom(ctx) {
		return true
	}
	if h := w.sessHostPtr.Load(); h != nil {
		if s := h.sessionFor(ctx); s != nil {
			return s.UnattendedNow()
		}
	}
	return w.unattended != nil && w.unattended.Get()
}

// focusLevel / focusUnattended 焦点会话的活值（状态行、设置窗、菜单勾选读它）。
//
// 与 levelFor 只差「不看 ctx」：界面没有请求级上下文，看的就是用户眼前这个会话。
// 后台会话改了档不该改掉眼前这一行——状态行写的是「你现在手上这个会话是什么档」。
func (w *wiring) focusLevel() perm.Level {
	if s := w.sessPtr.Load(); s != nil {
		return s.LevelNow()
	}
	return w.defaultLevel()
}

// defaultLevel 部署那一档的活值（未接线时按内置默认档，与 levelFor 的兜底同源）。
func (w *wiring) defaultLevel() perm.Level {
	if w.lvl == nil {
		return perm.DefaultLevel
	}
	return w.lvl.Get()
}

func (w *wiring) focusUnattended() bool {
	if s := w.sessPtr.Load(); s != nil {
		return s.UnattendedNow()
	}
	return w.unattended != nil && w.unattended.Get()
}

// permSettings 实现 app.PermissionSettings（部署级 `permissions` 段的写回）与
// uiapi.LevelSwitcher（界面侧的改档热路径）。
//
// 两种写回不是一层：PersistLevel / PersistUnattended 改的是**部署默认**（新建会话照
// 那份来）；会话内的改档落在会话文件里，活值由会话自己留着（见 app.Session.LevelNow），
// 不经过这个类型。
type permSettings struct{ w *wiring }

var _ app.PermissionSettings = permSettings{}

func (p permSettings) PersistUnattended(on bool) error { return p.w.persist.persistUnattended(on) }

// PersistLevel 部署级档位的写回点：改的是新会话的初值，不是任何活会话的档位。
// 会话内的改档不再经过它——那条路径落在会话文件里，见 app.Session.SetSessionSettings。
func (p permSettings) PersistLevel(level perm.Level) error {
	err := p.w.persist.persistLevel(level)
	p.w.note(logging.LevelInfo, logging.Perm, "log.perm.level_changed", "log.act.level_written",
		"level", string(level))
	return err
}

var _ uiapi.LevelSwitcher = permSettings{}

// SetLevel 界面侧的改档热路径（D331）：确认卡选档与运行中的菜单改档直接调这里。
//
// 改的是**焦点会话**的档位，走与 `/permission` 同一条写回（先落会话设置再生效），
// 区别只在不经命令通道——命令要等主循环回到取用边界才执行，而运行中改档等的就是
// 这一次。落盘与会话侧其它热路径同规则：攒待写值，由会话 goroutine 写（UI 线程直接
// 写整棵树会和 Append 抢节点表）。
func (p permSettings) SetLevel(level string) (string, error) {
	lv, err := perm.Parse(level)
	if err != nil {
		return "", err
	}
	sess := p.w.sessPtr.Load()
	if sess == nil {
		return "", errors.New(i18n.T("mode.err.no_session"))
	}
	if lv == sess.LevelNow() {
		return i18n.Tf("session.permission.already", "level", lv), nil
	}
	raw := string(lv)
	if err := sess.SetSessionSettingsHot(app.SessionSettingsPatch{Permission: &raw}); err != nil {
		return "", err
	}
	// 部署上限压下来的时候要说明：不作声的话，用户会以为「切到 full-access 没生效」。
	if eff := sess.EffectiveSettings(); eff.Permission != lv {
		return i18n.Tf("session.permission.clamped", "level", eff.Permission, "want", lv,
			"max", eff.PermCeiling), nil
	}
	return i18n.Tf("session.permission.switched", "level", lv), nil
}

// modeSettings 实现 uiapi.ModeSwitcher（MODE-2）：输入栏 chip 的选档。
//
// 与 permSettings 同理走热路径而不是投 `/mode`：命令要等主循环回到取用边界，运行中改
// 档的用户看到的是「点了不管用」。档位随会话落盘（MODE-4，写会话文件而不是配置），
// 所以 chip 的每一次选择都会在重启、切回该会话之后仍然生效。
type modeSettings struct{ w *wiring }

var _ uiapi.ModeSwitcher = modeSettings{}

func (m modeSettings) SetMode(tier string) (string, error) {
	sess := m.w.sessPtr.Load()
	if sess == nil {
		return "", errors.New(i18n.T("mode.err.no_session"))
	}
	// 界面点击没有请求级的 ctx，也不在会话 goroutine 里：只热切 + 攒待写值（MODE-4），
	// 落盘由会话的排空点与退出收尾完成——UI 线程直接写整棵树会和 Append 抢节点表。
	return sess.SetModeHot(tier)
}

// effortSettings 实现 uiapi.EffortSwitcher（MODE-2）：输入栏面板里的推理强度刻度。
//
// 与档位不同，effort 是**写盘**的全局值（D34）：改一次就是下次启动的默认，面板上
// 因此标「全局」。仍走热路径——运行中调档不该等本轮结束。
type effortSettings struct{ w *wiring }

var _ uiapi.EffortSwitcher = effortSettings{}

func (e effortSettings) SetEffort(level string) (string, error) {
	sess := e.w.sessPtr.Load()
	if sess == nil {
		return "", errors.New(i18n.T("mode.err.no_session"))
	}
	return sess.SetEffortHot(level)
}

// uiWake 空闲唤醒（D167/D264）：接 UI 的唤醒通道，未装配前端时为空操作。
// 两个轮询器与带回执的注入共用这一条路，唤醒本身是合并式的（容量 1），多敲无害。
func (w *wiring) uiWake() {
	if w.ui != nil {
		w.ui.Wake()
	}
}

// watchCancel 实现 app.WatcherCanceller（D262）：两个轮询器都要撤——任务观察器与
// 观察器各管一类后台任务，会话删掉之后两边的报告都无处可落。
type watchCancel struct{ w *wiring }

var _ app.WatcherCanceller = watchCancel{}

func (c watchCancel) CancelSession(id conversation.ID) {
	c.w.jobWatch.CancelSession(id)
	c.w.watcher.CancelSession(id)
	c.w.delegateWatch.CancelSession(id)
}

// memoryOpener 实现 app.MemoryOpener（D24）：路径解析与外部编辑器拉起都由装配根管
// （app 不碰文件系统与进程）。
type memoryOpener struct{ w *wiring }

var _ app.MemoryOpener = memoryOpener{}

func (m memoryOpener) Open(name string) (string, error) {
	return m.w.memoryEditor(m.w.ui)(name)
}

// contextBudget /model 展示用的预算规则（D177）：生效值 + 这个值是谁决定的。
func (w *wiring) contextBudget() app.ContextBudget {
	global := w.cfg.Limits.MaxContextTokens
	if global <= 0 {
		global = app.DefaultMaxContextTokens
	}
	return app.ContextBudget{
		Effective:   w.cfg.Model.effectiveMaxContext(global),
		ModelWindow: w.cfg.Model.currentContextWindow(),
		GlobalLimit: global,
	}
}

// listModels /model 无参的可用清单：服务端名字表 + 配置里的能力位/窗口（D177）。
// 经路由层取当前链头那家的清单（D382：链头换到别家，清单跟着换），清单里每项已带
// provider 标，展示面据此拼 `provider/model`。
func (w *wiring) listModels(ctx context.Context) ([]port.ModelInfo, error) {
	src := w.client
	if w.router != nil {
		src = w.router
	}
	infos, err := src.Models(ctx)
	if err != nil {
		return nil, err
	}
	run := w.currentRun()
	return w.cfg.Model.enrichModels(infos, run.Provider, run.Model), nil
}

// stackDecorators 叠横切装饰器链（D14/§10，装配根叠加，铁律 9）：审计记每次真实
// 调用，重试包在审计之外（一次用户可见的 Generate = 多条审计行），硬保底截断最内
// （发给服务端前裁到预算内）；跨 provider 降级（D110②）罩全体最外——
// 重试在内、降级在外。审计句柄存 wiring（run 据此登记退出时关闭）。
func (w *wiring) stackDecorators(ctx context.Context) (port.LLM, error) {
	// 审计通常在确认链之前就打开了（决策模型的判定要落同一条日志），这里只补开。
	// 补开失败时 w.audit 仍为 nil：Audit 的方法对 nil 安全，这条链照常装（只是不记审计）。
	w.openAudit()
	audit := w.audit
	maxCtx := w.maxContextBudget()
	// fit 闭包工厂：逐 provider 用各自 tokenizer 计数（fallback client 可配不同
	// tokenizer；est 链恒取 primary）。
	fitFor := func(cnt port.TokenCounter) func(context.Context, port.GenerateRequest) (port.GenerateRequest, int) {
		return func(fctx context.Context, req port.GenerateRequest) (port.GenerateRequest, int) {
			// 缺密钥的占位链没有计数器：这一环本来就发不出去，不必再估体积。
			if cnt == nil {
				return req, 0
			}
			reserve := req.Budget.MaxOutputTokens
			if reserve < minOutputReserve {
				reserve = minOutputReserve
			}
			kept, omitted := app.TrimOldest(fctx, cnt, req.Messages, maxCtx-reserve, req.Tools...)
			req.Messages = kept
			return req, omitted
		}
	}
	truncateNotice := func(omitted int) {
		// 截断改变了本轮模型看到的内容 → 必须立刻可见（D267）。
		_ = w.presenter.Emit(ctx, port.NoticeEvent{
			Text:      i18n.Tf("cmd.asm.notice.truncate", "n", omitted),
			Attention: true,
		})
	}
	// 每 provider 一条内链：硬保底截断最内（发给服务端前裁到预算内）→ 审计（记每次
	// 真实调用）→ 同 provider 重试（外）；跨 provider 降级（D110②）罩在每条
	// 链头上——重试在内、降级在外（铁律 9：装饰器只在装配根叠加）。
	//
	// D382：按 provider 建，不再只给 primary 与 fallback 建。`/model provider/model`
	// 能把请求引到任一家，而单价、tokenizer、审计归属都是「哪家」的属性，热切换不该
	// 让请求借用别人的那套规则。
	stacked := make(map[string]port.LLM, len(w.providerClients))
	for name, client := range w.providerClients {
		// D205：费用折算贴在最内（最靠近适配器）——只加工流末的 Usage，不改请求；放在
		// 降级之内，改写后的模型名才能取到正确单价。单价按**本条链自己那家 provider**
		// 查：不同 provider 可能给同名模型标不同价。
		provider := name
		price := func(model string) port.ModelRate {
			return w.cfg.Model.rateFor(provider, model)
		}
		var inner port.LLM = decorate.NewCost(client, price)
		inner = decorate.NewTruncate(inner, fitFor(w.providerCounters[name]), truncateNotice)
		inner = decorate.AuditLLM(inner, audit)
		inner = decorate.NewRetry(inner)
		stacked[name] = inner
	}
	if len(stacked) == 0 {
		return w.client, nil // 空态：没有真实调用可截断、可审计、可降级
	}
	// 链头链：以某家为链头时，它自己在前，配置里的降级项按原序跟在后面（跳过与链头
	// 同一家的那条——自己降级到自己没有意义，只会在同一端点上重试一遍）。
	onDegrade := func(from, to string) {
		_ = w.presenter.Emit(ctx, port.NoticeEvent{
			Text: i18n.Tf("cmd.asm.notice.fallback", "from", from, "to", to),
		})
	}
	chains := make(map[string]port.LLM, len(stacked))
	for name, self := range stacked {
		entries := []decorate.FallbackEntry{{Name: name, LLM: self}}
		for _, fb := range w.fallbackEntries {
			next := stacked[fb.Name]
			if fb.Name == name || next == nil {
				continue
			}
			entries = append(entries, decorate.FallbackEntry{
				Name: fb.Name, LLM: next, Model: fb.Model, Sampling: fb.Sampling,
			})
		}
		if len(entries) == 1 {
			chains[name] = self
			continue
		}
		chains[name] = decorate.NewFallback(entries, onDegrade)
	}
	w.providerStack = stacked
	w.router = newProviderRouter(chains, w.primary.Name)
	if err := w.router.setHead(w.cfg.Model.Primary); err != nil {
		return nil, err
	}
	gen := port.LLM(w.router)
	// len(stacked) == 0 = 空态：没有真实调用可截断、可审计、可降级，直接用占位实现。
	return gen, nil
}

// modelSecrets 模型侧的密钥读面（SEC-3）：库本体直接实现，**不经** secretChain
// 的三级回落——回落等于绕过「模型可用」位。
//
// 这里显式判 nil 再装进接口：把一个 nil 指针赋给接口会得到一个非 nil 接口，
// 工具侧 `secrets == nil` 就判不到了，调用时才在 nil 上取字段。
func (w *wiring) modelSecrets() port.ModelSecrets {
	if w.secretsBin == nil {
		return nil
	}
	return w.secretsBin
}

// modelSecretAdmin 模型侧的密钥写面（SEC-7）：与读面同一份库，单独取接口是为了让
// 只读消费方（job_run / jobproc / probe）不必拿到写能力。nil 判法同 modelSecrets。
func (w *wiring) modelSecretAdmin() port.SecretAdmin {
	if w.secretsBin == nil {
		return nil
	}
	return w.secretsBin
}
