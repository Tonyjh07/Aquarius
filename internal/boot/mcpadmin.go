package boot

// 设置窗「工具与 MCP」页的 MCP server 声明管理面（v1.2.0）：实现 uiapi.MCPAdmin。
//
// 三条规矩：
//  1. **写盘先行、失败回滚**：先校验再落 config，宿主没接住就把 config 改回去——留着一条
//     只写在盘上的声明，下次启动才炸，比当场报错难查得多。
//  2. **只动 config 来源**：plugins 目录里的条目由 plugin.json 定义，界面拒绝编辑它们，
//     理由与快照里的 Editable 标记同一条。
//  3. **拆命令行只在装配根做**：新增区交上来的是一整行（含参数），拆引号的规则与外部代理
//     页共用同一份实现，界面不重复解析。

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// mcpAdmin uiapi.MCPAdmin 的装配根实现。
type mcpAdmin struct{ w *wiring }

var _ uiapi.MCPAdmin = (*mcpAdmin)(nil)

// Add 新增一条 config 声明并立即连接。
func (a *mcpAdmin) Add(d uiapi.ServerDraft) error {
	if err := a.checkFree(d.Name); err != nil {
		return err
	}
	srv, err := a.serverOf(d)
	if err != nil {
		return err
	}
	if err := srv.Validate(d.Name); err != nil {
		return err
	}
	if err := a.w.persist.persistMCPServer(d.Name, &srv); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.mcp.err.persist_config"), err)
	}
	decl := plugin.Decl{
		Name: d.Name, MCPConfig: srv.MCPConfig,
		Capabilities: srv.Capabilities, Risk: srv.Risk, Source: plugin.SourceConfig,
	}
	if err := a.w.host.AddDecl(context.Background(), decl); err != nil {
		_ = a.w.persist.persistMCPServer(d.Name, nil) // 宿主没接住：别在盘上留一条孤声明
		return err
	}
	return nil
}

// Update 改一条已有的 config 声明并重连。
func (a *mcpAdmin) Update(name string, d uiapi.ServerDraft) error {
	old, ok := a.w.host.Decl(name)
	if !ok {
		return errors.New(i18n.Tf("plugin.host.err_missing", "name", name))
	}
	if old.Source != plugin.SourceConfig {
		return errors.New(i18n.Tf("cmd.mcp.err.not_config", "name", name))
	}
	d.Name = name
	srv, err := a.serverOf(d)
	if err != nil {
		return err
	}
	if err := srv.Validate(name); err != nil {
		return err
	}
	if err := a.w.persist.persistMCPServer(name, &srv); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.mcp.err.persist_config"), err)
	}
	decl := plugin.Decl{
		Name: name, MCPConfig: srv.MCPConfig,
		Capabilities: srv.Capabilities, Risk: srv.Risk, Source: plugin.SourceConfig,
	}
	if err := a.w.host.UpdateDecl(context.Background(), decl); err != nil {
		// 宿主没换成功：配置退回旧值，别留下「盘上新、内存里旧」两套事实。
		oldSrv := plugin.MCPServer{MCPConfig: old.MCPConfig, Capabilities: old.Capabilities, Risk: old.Risk}
		_ = a.w.persist.persistMCPServer(name, &oldSrv)
		return err
	}
	return nil
}

// Remove 删一条 config 声明并断开。
func (a *mcpAdmin) Remove(name string) error {
	old, ok := a.w.host.Decl(name)
	if !ok {
		return errors.New(i18n.Tf("plugin.host.err_missing", "name", name))
	}
	if old.Source != plugin.SourceConfig {
		return errors.New(i18n.Tf("cmd.mcp.err.not_config", "name", name))
	}
	if err := a.w.persist.persistMCPServer(name, nil); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("cmd.mcp.err.persist_config"), err)
	}
	if err := a.w.host.RemoveDecl(name); err != nil {
		oldSrv := plugin.MCPServer{MCPConfig: old.MCPConfig, Capabilities: old.Capabilities, Risk: old.Risk}
		_ = a.w.persist.persistMCPServer(name, &oldSrv)
		return err
	}
	return nil
}

// Probe 用草稿测一次连通（不保存、不登记）。
func (a *mcpAdmin) Probe(d uiapi.ServerDraft) (uiapi.ServerProbe, error) {
	srv, err := a.serverOf(d)
	if err != nil {
		return uiapi.ServerProbe{}, err
	}
	decl := plugin.Decl{
		Name: d.Name, MCPConfig: srv.MCPConfig,
		Capabilities: srv.Capabilities, Risk: srv.Risk, Source: plugin.SourceConfig,
	}
	res, err := a.w.host.Probe(context.Background(), decl)
	if err != nil {
		return uiapi.ServerProbe{}, err
	}
	return uiapi.ServerProbe{Tools: res.Tools, Prompts: res.Prompts}, nil
}

// Retrust 重新过一次信任门（撤销之后的回头路）：启用即重走信任门与授权。
func (a *mcpAdmin) Retrust(name string) error {
	return a.w.host.Enable(context.Background(), name)
}

// checkFree 名字未被占用：Tier-1 / Tier-3 插件与已有 server 都不能撞名。
// 撞名不会让工具面出错（命名空间不同），但 /plugin 清单与设置页会出现两条同名的东西。
func (a *mcpAdmin) checkFree(name string) error {
	if name == "" {
		return errors.New(i18n.T("plugin.cfg.name_empty"))
	}
	if _, ok := a.w.host.Decl(name); ok {
		return errors.New(i18n.Tf("plugin.host.err_exists", "name", name))
	}
	if a.w.plugins1 != nil {
		if _, ok := a.w.plugins1.Record(name); ok {
			return errors.New(i18n.Tf("cmd.mcp.err.name_taken", "name", name))
		}
	}
	return nil
}

// serverOf 界面草稿 → config 条目。Launch 非空时按配置同一套规则拆成 command + args。
func (a *mcpAdmin) serverOf(d uiapi.ServerDraft) (plugin.MCPServer, error) {
	out := plugin.MCPServer{
		MCPConfig: plugin.MCPConfig{
			Transport: d.Transport,
			Command:   d.Command,
			Args:      d.Args,
			Env:       d.Env,
			URL:       d.URL,
			Headers:   d.Headers,
		},
		Capabilities: d.Capabilities,
		Risk:         d.Risk,
	}
	if d.Launch != "" {
		cmd, args, err := splitCommandLine(d.Launch)
		if err != nil {
			return plugin.MCPServer{}, err
		}
		out.Command, out.Args = cmd, args
	}
	return out, nil
}
