//go:build windows

package computerwin

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unsafe"

	"github.com/Tonyjh07/Aquarius/internal/adapter/screencap"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var (
	procIsWindow                = user32.NewProc("IsWindow")
	procGetWindowThreadProcess  = user32.NewProc("GetWindowThreadProcessId")
	procGetForegroundWindowHWND = user32.NewProc("GetForegroundWindow")
)

func appIDFromPID(pid int) port.ComputerAppID {
	return port.ComputerAppID("app:" + strconv.Itoa(pid))
}

func parseAppID(id port.ComputerAppID) (int, bool) {
	s := string(id)
	if !strings.HasPrefix(s, "app:") {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(s, "app:"))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func windowIDFromHandle(pid int, hwnd uintptr) port.ComputerWindowID {
	return port.ComputerWindowID(fmt.Sprintf("win:%d:%x", pid, hwnd))
}

func parseWindowID(id port.ComputerWindowID) (pid int, hwnd uintptr, ok bool) {
	parts := strings.Split(string(id), ":")
	if len(parts) != 3 || parts[0] != "win" {
		return 0, 0, false
	}
	pid, err := strconv.Atoi(parts[1])
	if err != nil || pid <= 0 {
		return 0, 0, false
	}
	h, err := strconv.ParseUint(parts[2], 16, 64)
	if err != nil || h == 0 {
		return 0, 0, false
	}
	return pid, uintptr(h), true
}

func foregroundWindow() uintptr {
	h, _, _ := procGetForegroundWindowHWND.Call()
	return h
}

func isWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	ok, _, _ := procIsWindow.Call(hwnd)
	return ok != 0
}

func windowPID(hwnd uintptr) (int, bool) {
	if hwnd == 0 {
		return 0, false
	}
	var pid uint32
	ok, _, _ := procGetWindowThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if ok == 0 || pid == 0 {
		return 0, false
	}
	return int(pid), true
}

// windowStillValid 校验窗口句柄仍存在且仍属于原进程；句柄被别的进程复用时视为换窗。
func windowStillValid(hwnd uintptr, wantPID int) bool {
	if !isWindow(hwnd) {
		return false
	}
	pid, ok := windowPID(hwnd)
	return ok && pid == wantPID
}

// resolveTargetWindow 把不透明窗口 id 解析成当前窗口快照；空 id 取前台窗口。
func resolveTargetWindow(ctx context.Context, id port.ComputerWindowID) (screencap.WindowInfo, error) {
	wins, err := screencap.Windows(ctx)
	if err != nil {
		return screencap.WindowInfo{}, err
	}
	if id == "" {
		for _, w := range wins {
			if w.Foreground {
				return w, nil
			}
		}
		return screencap.WindowInfo{}, errors.New("no foreground window")
	}
	pid, hwnd, ok := parseWindowID(id)
	if !ok {
		return screencap.WindowInfo{}, port.ErrComputerWindowChanged
	}
	for _, w := range wins {
		if w.Handle == hwnd {
			if w.PID != pid {
				return screencap.WindowInfo{}, port.ErrComputerWindowChanged
			}
			return w, nil
		}
	}
	return screencap.WindowInfo{}, port.ErrComputerWindowChanged
}
