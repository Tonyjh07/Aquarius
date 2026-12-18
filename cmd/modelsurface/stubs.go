package main

import (
	"context"
	"encoding/json"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 本文件的桩只用于生成文档：让 toolbuiltin.New 把按装配条件才注册的工具
// （窗口/桌面/宿主说明/转交）也一起构建出来，从而遍历到它们的 Spec()。
// 所有方法都不会被调用——生成器只问 Spec()。

type docCapture struct{}

func (docCapture) Windows(context.Context) ([]port.WindowInfo, error)  { return nil, nil }
func (docCapture) Screen(context.Context) (port.Image, error)          { return port.Image{}, nil }
func (docCapture) Window(context.Context, uintptr) (port.Image, error) { return port.Image{}, nil }

type docComputer struct{}

func (docComputer) Capabilities() port.ComputerCapabilities {
	return port.ComputerCapabilities{
		Platform:        "windows",
		Desktop:         port.DesktopOK,
		Accessibility:   true,
		ScreenRecording: true,
	}
}

func (docComputer) Apps(context.Context) ([]port.ComputerApp, error) { return nil, nil }
func (docComputer) Windows(context.Context, port.ComputerAppID) ([]port.ComputerWindow, error) {
	return nil, nil
}

func (docComputer) Snapshot(context.Context, port.ComputerSnapshotRequest) (port.ComputerSnapshot, error) {
	return port.ComputerSnapshot{}, nil
}

func (docComputer) Act(context.Context, port.ComputerSnapshotID, port.ComputerElementID, string, json.RawMessage) (port.ComputerActResult, error) {
	return port.ComputerActResult{}, nil
}

func (docComputer) Screenshot(context.Context, port.ComputerWindowID) (port.Image, error) {
	return port.Image{}, nil
}

type docDelegate struct{}

func (docDelegate) List(context.Context) ([]port.DelegateInfo, error) { return nil, nil }
func (docDelegate) Start(context.Context, port.DelegateSpec) (port.DelegateTask, error) {
	return port.DelegateTask{}, nil
}

func (docDelegate) Wait(context.Context, port.DelegateID) (port.DelegateRun, error) {
	return port.DelegateRun{}, nil
}

func (docDelegate) Kill(context.Context, port.DelegateID) error { return nil }

type docSkills struct{}

func (docSkills) List(context.Context) ([]port.SkillInfo, error) {
	return []port.SkillInfo{{Name: "example-skill", Description: "Example installed skill"}}, nil
}
func (docSkills) Load(context.Context, string) (port.SkillContent, error) {
	return port.SkillContent{}, nil
}
func (docSkills) Warnings(context.Context) []string { return nil }
