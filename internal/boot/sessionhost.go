package boot

// sessionhost.go 多实例装配外壳：每个会话一个执行槽，焦点在它们之间移动。
//
// 三条规则在这里定死：
//
//  1. **一个会话同时只有一个执行槽**。树变更只发生在 Handle 内（§7.5），两个槽并发
//     跑同一个会话就是两套 Parent 指针——静默写坏树。
//  2. **焦点只决定三件事**：输入投给谁、增量进不进转写区、停止键取消谁。它不决定
//     谁能跑——正在跑的会话不会因为失焦而停下。
//  3. **换会话由执行槽自己经 adopt 完成**，槽随后重新登记到新 ID 上（rebind）。这样
//     `/switch` `/fork` `/load` 等十来处 adopt 调用点一处都不用改，也不会出现「换了
//     门庭的实例还在替旧会话跑」。
//
// 为什么 /switch 与 /new 要走控制通道而不能投进队列：焦点会话在跑的时候，它的队列
// 要等这一轮结束才动。用户按「切到 B」的意思是「现在就看 B」，排在这一轮后面等于
// 切不过去。

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// runnerQueue 单会话排队上限。用户输入是手速级的，16 件已经远超正常节奏；满了就
// 明确回一句「没送出去」，不静默丢。
const runnerQueue = 16

// sessionParts 造执行槽要的长期依赖：启动期备一次，之后每开一个会话复用（都是自带
// 同步的端口，或者只读的表）。
type sessionParts struct {
	llm          port.LLM
	ids          port.IDGen
	tools        port.ToolRunner
	persona      *app.PersonaComposer
	presets      app.PromptPresets
	confirmer    port.Confirmer
	filesUp      port.FileUploader
	filesPurpose string
	filesTTL     time.Duration
	version      string
	// cfg 每个会话都一样的 Agent 配置（模型/上下文/采样……全是启动期的 config 快照；
	// 逐会话会变的那几项走会话设置，进 Agent 后由 applySettings 推）。
	cfg app.Config
}

// sessionHost 执行槽表 + 焦点 + 控制通道。
type sessionHost struct {
	w     *wiring
	parts sessionParts

	mu         sync.Mutex
	runners    map[conversation.ID]*sessionRunner
	focus      *sessionRunner
	quitCancel context.CancelFunc
	// openMu 串行化「查无则建槽」：并发打开同一会话不能造出两个 Agent。
	openMu sync.Mutex

	// hidden 当前隐藏的内置命令（D337：记忆被接管时 /memory 退出）。
	// 存在这里而不是各实例里：新建的会话也要按这一份设，否则 /new 之后刚藏起来的
	// 命令又回来了。
	hideMu sync.Mutex
	hidden []string

	quitReq atomic.Bool
	// active 已经投进队列、还没跑完的件数。退出前要等它归零——脚本化前端读到 EOF
	// 不等于「别做了」，用户关窗口时那一轮也该写完再走。
	active atomic.Int64
}

// runnerOp 执行槽队列里的一件事：要么是一条输入（走 Handle），要么是一次会话侧动作
// （换焦点后重新铺屏这类）。两者共用一条队列，是为了都排在「没有轮在跑」的时刻执行。
type runnerOp struct {
	in port.UserInput
	fn func(ctx context.Context)
}

// sessionRunner 一个会话的执行槽：一条队列、一个 goroutine、一轮一把。
type sessionRunner struct {
	host *sessionHost

	id    conversation.ID // 登记键；只在 host.mu 下读写（LiveID 会随 adopt 变）
	sess  *app.Session
	agent *app.Agent
	pres  port.Presenter

	in   chan runnerOp
	stop chan struct{}
	done chan struct{}

	mu      sync.Mutex
	cancel  context.CancelFunc // 当前轮的中断句柄；没在跑时为 nil
	running bool
	// doneCount 单调递增的本轮完成计数：界面轮询靠它判断「非焦点会话刚跑完」，
	// 不依赖是否恰好看到了 running 状态，快轮次也不会漏。
	doneCount uint64
}

// openStartSession 启动期收尾：工具面唯一的 context_compact、待确认重启收尾、
// 打开首个执行槽并把焦点会话挂到 w.sess。done=true 时 code 是退出码。
func (w *wiring) openStartSession(ctx context.Context) (code int, done bool) {
	// 工具面里唯一那份 context_compact：真正干活的 Agent 由这一轮的会话决定
	// （每会话一份 Agent，按名字注册会互相覆盖）。
	w.runner.Add(w.sessHost.compactTool())
	if err := w.recoverPendingConfirms(ctx); err != nil {
		w.note(logging.LevelWarn, logging.Boot, "log.boot.confirm_journal", "log.act.dropped", "err", err)
	}
	r0, err := w.sessHost.open(ctx, "") // 空 = 启动语义：恢复最近，没有就新建
	if err != nil {
		if ctx.Err() != nil {
			return 0, true // 启动期 Ctrl+C：ctx 早于主循环创建，按取消干净收尾（不报错退出）
		}
		return w.abort("%v", err), true
	}
	if ctx.Err() != nil {
		return 0, true
	}
	w.sess = r0.sess
	return 0, false
}

// newSessionHost 建外壳。调用方随后必须 open 至少一个会话，否则焦点为空。
func (w *wiring) newSessionHost(p sessionParts) *sessionHost {
	return &sessionHost{w: w, parts: p, runners: map[conversation.ID]*sessionRunner{}}
}

// open 打开（或复用）一个会话的执行槽。want 为空 = 启动语义（恢复最近，没有就新建）。
func (h *sessionHost) open(ctx context.Context, want conversation.ID) (*sessionRunner, error) {
	h.openMu.Lock()
	defer h.openMu.Unlock()
	if want != "" {
		if r := h.byID(want); r != nil {
			return r, nil
		}
	}
	r, err := h.build(ctx, want)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	if other := h.runners[r.id]; other != nil && other != r {
		// 同一会话已经有一份：留先来的，扔掉刚造好的（它没跑过任何东西）。
		h.mu.Unlock()
		if h.w != nil && h.w.signals != nil {
			h.w.signals.Unregister(r.sess) // 丢掉的新槽已登记过总线：摘掉，否则留下空 LiveID 订阅者
		}
		return other, nil
	}
	h.runners[r.id] = r
	if h.focus == nil {
		h.focus = r
	}
	h.mu.Unlock()
	go r.loop(ctx)
	h.publishFocus()
	return r, nil
}

// build 造一个槽：每会话一份 Agent（model/think/档位/预算都是会话态，共享会串台）。
//
// 事件盖 ID 的那层也每槽一份：共用一份就只能盖「焦点会话」的 ID，后台会话的增量会被
// 盖上别人的章，焦点门认成自己的——那正是串流。
func (h *sessionHost) build(ctx context.Context, want conversation.ID) (*sessionRunner, error) {
	var box atomic.Pointer[app.Session] // 会话晚于装饰器构造，闭包经它惰性取
	pres := decorate.Scoped(h.w.presenter, func() conversation.ID {
		if s := box.Load(); s != nil {
			return s.LiveID()
		}
		return ""
	})
	agent, err := h.w.newSessionAgent(h.parts, pres)
	if err != nil {
		return nil, err
	}
	sess, err := app.NewSessionFor(ctx, want, h.w.sessionDeps(agent, pres, h.parts))
	if err != nil {
		return nil, err
	}
	box.Store(sess)
	sess.SetHiddenCommands(h.hiddenNow()) // 新会话也要继承当前的命令可见性
	return &sessionRunner{
		host: h, id: sess.LiveID(), sess: sess, agent: agent, pres: pres,
		in:   make(chan runnerOp, runnerQueue),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}, nil
}

// setHidden 换掉隐藏的内置命令集，并推给每一个活着的会话（整体替换语义）。
func (h *sessionHost) setHidden(names []string) {
	h.hideMu.Lock()
	h.hidden = append([]string(nil), names...) // 存副本：调用方可能复用自己那份切片
	h.hideMu.Unlock()
	for _, r := range h.snapshot() {
		r.sess.SetHiddenCommands(names)
	}
}

// hiddenNow 当前隐藏集合（造新槽时按它设）。
func (h *sessionHost) hiddenNow() []string {
	h.hideMu.Lock()
	defer h.hideMu.Unlock()
	return h.hidden
}

// byID 取某个会话的活槽（没有则 nil）。
func (h *sessionHost) byID(id conversation.ID) *sessionRunner {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runners[id]
}

// focusRunner 当前的焦点槽。
func (h *sessionHost) focusRunner() *sessionRunner {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.focus
}

// snapshot 取一份槽列表（广播唤醒用；锁外遍历，免得持锁调会话）。
func (h *sessionHost) snapshot() []*sessionRunner {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*sessionRunner, 0, len(h.runners))
	for _, r := range h.runners {
		out = append(out, r)
	}
	return out
}

// runnerActivity 单个执行槽的活动投影（给界面三态状态机用；不含挂起确认数，
// 确认数由装配根从确认中转补上）。
type runnerActivity struct {
	ID   conversation.ID
	Busy bool
	Done uint64
}

// activities 取焦点会话 ID 与全部执行槽的活动投影。
// 先持 host.mu 拷下 (槽, ID) 再释放，随后逐槽取 runner.mu——与 end() 的
// runner.mu → host.mu 顺序不交叉，避免锁序反转。
func (h *sessionHost) activities() (conversation.ID, []runnerActivity) {
	type pair struct {
		r  *sessionRunner
		id conversation.ID
	}
	h.mu.Lock()
	pairs := make([]pair, 0, len(h.runners))
	for id, r := range h.runners {
		pairs = append(pairs, pair{r: r, id: id})
	}
	var focus conversation.ID
	if h.focus != nil {
		focus = h.focus.id
	}
	h.mu.Unlock()

	out := make([]runnerActivity, 0, len(pairs))
	for _, p := range pairs {
		p.r.mu.Lock()
		busy, done := p.r.running, p.r.doneCount
		p.r.mu.Unlock()
		out = append(out, runnerActivity{ID: p.id, Busy: busy, Done: done})
	}
	return focus, out
}

// isFocus r 是不是当前焦点。
func (h *sessionHost) isFocus(r *sessionRunner) bool {
	return h.focusRunner() == r
}

// loop 执行槽的主循环：一次一件，串行。
func (r *sessionRunner) loop(ctx context.Context) {
	defer close(r.done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.stop:
			return
		case op := <-r.in:
			r.exec(ctx, op)
		}
	}
}

// exec 跑一件活，跑完把账消掉（账在投递时记，见 post）。
func (r *sessionRunner) exec(ctx context.Context, op runnerOp) {
	defer r.host.active.Add(-1)
	if op.fn != nil {
		op.fn(ctx)
		return
	}
	r.turn(ctx, op.in)
}

// turn 跑一件输入（一轮）。中断句柄、回执、引导重放都按槽算，不按进程算。
func (r *sessionRunner) turn(ctx context.Context, in port.UserInput) {
	hctx, hcancel := context.WithCancel(ctx)
	r.begin(hcancel)
	defer func() {
		hcancel()
		r.end()
		r.host.afterTurn(ctx, r)
	}()
	out, err := r.sess.Handle(hctx, in)
	if out != "" {
		// 回执走该会话自己的出口：带会话 ID，本地焦点门按焦点过滤，服务器按订阅推给
		// 订阅了目标会话的客户端（非焦点会话的命令回执不再丢）。
		_ = r.pres.Emit(ctx, port.NoticeEvent{Text: out})
	}
	if errors.Is(err, app.ErrQuit) {
		r.host.quit()
		return
	}
	// 停止键中断，而嘴边还有一句引导（D274）：不把这次中断当成「本轮出错」，直接拿
	// 这句重新起一轮——用户按停止的意思是「先别跑这个，听我说这句话」。
	if ctx.Err() == nil && r.sess.Stopped() {
		if text, ok := r.sess.TakeSteer(); ok {
			_ = r.pres.Emit(ctx, port.NoticeEvent{Text: i18n.T("cmd.boot.steer_retry")})
			r.post(runnerOp{in: port.UserInput{Text: text}})
			return
		}
	}
	if err != nil {
		// 报错照常走这个会话自己的出口（焦点不在它时会被焦点门挡掉——别人的报错出现在
		// 当前转写区里是噪声）；日志里留一份，后台会话出错才有据可查。
		_ = r.pres.Emit(ctx, port.ErrorEvent{Err: err})
		r.host.w.note(logging.LevelWarn, logging.Session, "log.session.turn_failed",
			"log.act.dropped", "id", r.sess.LiveID(), "err", err)
	}
}

// begin / end 记「本轮在跑」并刷新界面那颗停止键（只有焦点会话该被它取消）。
func (r *sessionRunner) begin(cancel context.CancelFunc) {
	r.mu.Lock()
	r.cancel, r.running = cancel, true
	r.mu.Unlock()
	r.host.refreshInterrupt()
}

func (r *sessionRunner) end() {
	r.mu.Lock()
	r.cancel, r.running = nil, false
	r.doneCount++
	r.mu.Unlock()
	r.host.refreshInterrupt()
}

// busy 本轮是否在跑（控制通道据此决定要不要绕开队列）。
func (r *sessionRunner) busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// abort 取消本轮（停止键）。没在跑时是空操作。
func (r *sessionRunner) abort() {
	r.mu.Lock()
	c := r.cancel
	r.mu.Unlock()
	if c != nil {
		c()
	}
}

// post 投一件活；队列满 = 没送出去（调用方决定怎么报）。
//
// 账先记再投：投递成功就由执行侧消账，投递失败当场退回。反过来做（投成了才记账）会
// 出现「执行侧已经跑完并消账、记账才发生」——账会变成负数，退出前的等待就永远不成立。
func (r *sessionRunner) post(op runnerOp) bool {
	select {
	case <-r.done: // 已退役：投进去没人跑，账也白记
		return false
	default:
	}
	r.host.active.Add(1)
	select {
	case r.in <- op:
		return true
	default:
		r.host.active.Add(-1)
		return false
	}
}

// postFn 投一次会话侧动作（与输入共用队列，因此一定排在「没有轮在跑」的时刻）。
func (r *sessionRunner) postFn(fn func(ctx context.Context)) bool {
	return r.post(runnerOp{fn: fn})
}

// retire 收槽：先取消在跑的那一轮（不等它自然结束），再等 goroutine 退出，最后把热
// 路径攒下的值落盘——「切走就丢」在这里兜住。
func (r *sessionRunner) retire() {
	r.abort()
	select {
	case <-r.stop:
	default:
		close(r.stop)
	}
	<-r.done
	// 队列里没跑到的那几件永远不会跑了（goroutine 已退出）：把账退掉，否则退出前的
	// 「等它干完」会一直等。
	for {
		select {
		case <-r.in:
			r.host.active.Add(-1)
		default:
			ctx := context.Background()
			_ = r.sess.FlushMode(ctx)
			_ = r.sess.FlushSettings(ctx)
			// 总线注销（BUS）：退休的槽不再接收信号；删除会话后该 ID 没有活订阅者，定向
			// 信号按缺省订阅判断后由活槽代收或落 dead letter，不会投进已退出的队列。
			if r.host != nil && r.host.w != nil && r.host.w.signals != nil {
				r.host.w.signals.Unregister(r.sess)
			}
			return
		}
	}
}

// refreshInterrupt 把界面那颗停止键对准焦点会话的当前轮：焦点在跑才装、否则卸掉。
//
// 不这么做的话，两个槽各注册一次会互相覆盖——最后起跑的那个赢，用户按停止取消的是
// 另一个会话的轮（而且另一个还在继续花钱）。
func (h *sessionHost) refreshInterrupt() {
	if h.w.ui == nil {
		return
	}
	r := h.focusRunner()
	if r == nil || !r.busy() {
		h.w.ui.SetInterrupt(nil)
		return
	}
	h.w.ui.SetInterrupt(func() {
		r.abort()
		h.w.silence() // D179：正在播报的回答不该继续念
	})
}

// publishFocus 把焦点槽发布到界面读的原子槽：状态行、只读树、设置窗都按它取。
func (h *sessionHost) publishFocus() {
	r := h.focusRunner()
	if r == nil {
		h.w.sessPtr.Store(nil)
		h.w.agentPtr.Store(nil)
		h.refreshInterrupt()
		return
	}
	h.w.sessPtr.Store(r.sess)
	h.w.agentPtr.Store(r.agent)
	h.refreshInterrupt()
}

// afterTurn 一轮结束后对齐登记：槽换了会话（adopt 改过 LiveID）就重新登记并接焦点。
func (h *sessionHost) afterTurn(ctx context.Context, r *sessionRunner) {
	id := r.sess.LiveID()
	if id == "" {
		return
	}
	h.mu.Lock()
	if id == r.id {
		h.mu.Unlock()
		h.refreshInterrupt()
		return
	}
	delete(h.runners, r.id)
	victim := h.runners[id]
	r.id = id
	h.runners[id] = r
	h.mu.Unlock()
	if victim != nil && victim != r {
		// 同一会话出现两个槽（只可能来自竞态下的两次打开）：留新的，旧的异步收——
		// 同步等它会在这里阻塞一个正在跑的轮次。
		go victim.retire()
	}
	h.focusOn(r)
}

// focusOn 把焦点移到 r 上。
func (h *sessionHost) focusOn(r *sessionRunner) {
	if r == nil {
		return
	}
	h.mu.Lock()
	h.focus = r
	h.mu.Unlock()
	h.publishFocus()
}

// route 主循环的唯一分派点：唤醒广播、控制通道、普通输入。
func (h *sessionHost) route(ctx context.Context, in port.UserInput) error {
	if in.Wake {
		// 空闲唤醒（D167）：后台任务完成这类事件不知道自己叫醒哪个会话，全叫一遍。
		// 每个槽只排空自己的注入队列，没欠账的就是一次空转。
		for _, r := range h.snapshot() {
			r.post(runnerOp{in: port.UserInput{Wake: true}})
		}
		return nil
	}
	if in.Session != "" {
		r, err := h.open(ctx, in.Session)
		if err != nil {
			return err
		}
		if !r.post(runnerOp{in: in}) {
			return errors.New(i18n.T("ui.state.buf_full_line"))
		}
		return nil
	}
	if in.Command != nil && isControlCommand(in.Command.Name) && h.bypassNeeded() {
		h.control(ctx, *in.Command)
		return nil
	}
	r := h.focusRunner()
	if r == nil {
		return errors.New(i18n.T("mode.err.no_session"))
	}
	if !r.post(runnerOp{in: in}) {
		return errors.New(i18n.T("ui.state.buf_full_line"))
	}
	return nil
}

// isControlCommand 必须能「现在就到」的命令。其余命令照旧排在轮次边界上执行。
func isControlCommand(name string) bool {
	return name == "switch" || name == "new"
}

// bypassNeeded 现在要不要绕开焦点槽的队列：只有当它正忙着，绕开才有意义。
//
// 树编辑未退出时不绕：那个模式切走要先问「保存 / 放弃」，问不了就先把改动悬在半空。
// 让它排在队尾，用户拿到的是今天的行为（这一轮结束再问）。
func (h *sessionHost) bypassNeeded() bool {
	r := h.focusRunner()
	if r == nil || !r.busy() {
		return false
	}
	if active, _ := r.sess.TreeEditState(); active {
		return false
	}
	return true
}

// control 控制通道：焦点在跑时也要立刻生效的两条命令。
func (h *sessionHost) control(ctx context.Context, cmd port.Command) {
	switch cmd.Name {
	case "switch":
		h.ctlSwitch(ctx, cmd)
	case "new":
		h.ctlNew(ctx, cmd)
	}
}

// ctlSwitch 直接换焦点（不经过源会话的队列）。
func (h *sessionHost) ctlSwitch(ctx context.Context, cmd port.Command) {
	if len(cmd.Args) != 1 {
		h.say(i18n.T("usage.switch"))
		return
	}
	var cur conversation.ID
	if r := h.focusRunner(); r != nil {
		cur = r.sess.LiveID()
	}
	id, err := app.ResolveConversationID(ctx, h.w.store, cur, cmd.Args[0])
	if err != nil {
		h.say(err.Error())
		return
	}
	r, err := h.open(ctx, id)
	if err != nil {
		h.say(i18n.Tf("err.load_conversation", "id", id))
		return
	}
	h.focusOn(r)
	h.reopen(r)
	h.say(i18n.Tf("tree.switch.done", "id", id))
}

// ctlNew 直接建会话并换过去（同样不经过源会话的队列）。
func (h *sessionHost) ctlNew(ctx context.Context, cmd port.Command) {
	c, err := app.NewConversation(app.NewConversationDeps{
		IDs:      h.parts.ids,
		Clock:    systemClock{},
		Persona:  h.parts.persona,
		Settings: h.w.defaultSettings(), // CFGSC：物化当前 profile 的那一份
		Title:    app.JoinArgs(cmd.Args),
	})
	if err != nil {
		h.say(err.Error())
		return
	}
	if err := h.w.store.Save(ctx, c); err != nil {
		h.say(i18n.Tf("err.new_conversation", "err", err))
		return
	}
	r, err := h.open(ctx, c.ID)
	if err != nil {
		h.say(i18n.Tf("tree.new.done", "id", c.ID))
		return
	}
	h.focusOn(r)
	h.reopen(r)
	h.say(i18n.Tf("tree.new.done", "id", c.ID))
}

// reopen 让刚接上焦点的槽把屏幕换成自己的（清屏 + 回放）。
//
// 走队列而不是当场调：会话侧动作只许在会话 goroutine 里发生（§7.5）。槽此时是空闲的
// （刚建或本来就空），所以这一件下一拍就执行。
func (h *sessionHost) reopen(r *sessionRunner) {
	r.postFn(func(ctx context.Context) {
		if err := r.sess.Reopen(ctx); err != nil {
			_ = r.pres.Emit(ctx, port.ErrorEvent{Err: err})
		}
	})
}

// say 一行用户可见文本（控制通道的回执；失败与成功都从这里出去）。
func (h *sessionHost) say(text string) {
	if text == "" || h.w.ui == nil {
		return
	}
	h.w.ui.Say(text)
}

// Inject 实现 port.Injector（多实例）：目标会话有活槽就投给它。
//
// 为什么必须投给「目标那个槽」而不是焦点槽：焦点槽收到后会按 D261 的异地送达写进
// 目标会话的磁盘，而目标槽内存里那份还是旧的——它下一次保存就把刚落的节点盖掉了。
// 没有活槽时退回焦点槽，那正是今天的路径（写磁盘，等下次打开）。
func (h *sessionHost) Inject(ctx context.Context, in port.Injection) error {
	if in.Session != "" {
		if r := h.byID(in.Session); r != nil {
			if err := r.sess.Inject(ctx, in); err != nil {
				return err
			}
			r.post(runnerOp{in: port.UserInput{Wake: true}}) // 叫醒它去排空
			return nil
		}
	}
	r := h.focusRunner()
	if r == nil {
		return errors.New(i18n.T("mode.err.no_session"))
	}
	return r.sess.Inject(ctx, in)
}

// armQuit 把「让主循环醒过来」的取消函数交给宿主：/quit 可能发生在主循环正阻塞等
// 输入的时候，光置一个标志它看不见。
func (h *sessionHost) armQuit(cancel context.CancelFunc) {
	h.mu.Lock()
	h.quitCancel = cancel
	h.mu.Unlock()
}

// quit 请求退出：置标志 + 叫醒主循环。
func (h *sessionHost) quit() {
	h.quitReq.Store(true)
	h.mu.Lock()
	c := h.quitCancel
	h.mu.Unlock()
	if c != nil {
		c()
	}
}

// quitting 是否已经请求退出。
func (h *sessionHost) quitting() bool { return h.quitReq.Load() }

// waitIdle 等已经投进来的活跑完（外部取消时不再等）。
//
// 为什么退出前必须等：前端读到 EOF 说的是「没有下一条输入了」，不是「别再干活了」。
// 不等的话，脚本化前端一读完就把 ctx 取消，最后那一轮半路夭折——用户看到的是
// 「说了一句话，回答没了」。
func (h *sessionHost) waitIdle(ctx context.Context) {
	for h.active.Load() > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(4 * time.Millisecond):
		}
	}
}

// shutdown 退出收尾：收掉全部槽（取消在跑的轮次、等 goroutine 退出、落盘热值）。
//
// 不这样做的话，进程退出时可能有会话 goroutine 正写到一半——半截文件比丢一轮坏得多。
func (h *sessionHost) shutdown() {
	for _, r := range h.snapshot() {
		r.retire()
	}
}

// sessionFor 按 ctx 里的会话 ID 取那个会话，取不到退回焦点会话（都没有 = nil）。
//
// ctx 里没有会话 ID 的情形是启动期与用户面命令（不是某一轮的产物）：那时按焦点算，
// 与改动之前的行为一致。ID 过期（一轮里 adopt 换过会话、登记还没搬）时要么仍命中
// 同一个槽、要么退回焦点——两种都落在「这一轮实际在跑的那个会话」上。
func (h *sessionHost) sessionFor(ctx context.Context) *app.Session {
	if id, ok := port.SessionIDFrom(ctx); ok {
		if r := h.byID(id); r != nil {
			return r.sess
		}
	}
	if r := h.focusRunner(); r != nil {
		return r.sess
	}
	return nil
}

// compactTool 工具面里那份唯一的 context_compact（详见 app.CompactTool）。
func (h *sessionHost) compactTool() port.Tool {
	return app.CompactTool(func(id conversation.ID) *app.Agent {
		if r := h.byID(id); r != nil {
			return r.agent
		}
		return nil
	})
}
