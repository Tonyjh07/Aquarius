package boot

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

type stubEnvDir struct{ infos []port.EnvInfo }

func (d stubEnvDir) List() []port.EnvInfo { return append([]port.EnvInfo(nil), d.infos...) }

func (d stubEnvDir) Lookup(id string) (port.EnvInfo, bool) {
	for _, info := range d.infos {
		if info.ID == id {
			return info, true
		}
	}
	return port.EnvInfo{}, false
}

func (d stubEnvDir) Default() (port.EnvInfo, bool) {
	for _, info := range d.infos {
		if info.Online {
			return info, true
		}
	}
	return port.EnvInfo{}, false
}

// TestLiveEnvBindingUsesDirectoryState 快照里的绑定在线状态以环境目录当前登记为准：
// 会话镜像残留 online=true 时，运行端已断开必须在快照里变成离线。
func TestLiveEnvBindingUsesDirectoryState(t *testing.T) {
	dir := stubEnvDir{infos: []port.EnvInfo{{
		ID: "env-1", Name: "build-box", Platform: "windows", WorkDir: `C:\work`,
		PathStyle: "windows", Online: false,
	}}}
	got := liveEnvBinding(dir, port.EnvBinding{
		ID: "env-1", Name: "stale", Platform: "linux", WorkDir: "/stale", PathStyle: "posix", Online: true,
	})
	if got.Online || got.Name != "build-box" || got.Platform != "windows" || got.WorkDir != `C:\work` || got.PathStyle != "windows" {
		t.Fatalf("refreshed binding = %+v", got)
	}

	// 目录里查不到（如服务器重启后运行端尚未回连）：按离线，而不是相信会话镜像。
	missing := liveEnvBinding(stubEnvDir{}, port.EnvBinding{ID: "gone", Name: "gone", Online: true})
	if missing.Online || missing.ID != "gone" {
		t.Fatalf("missing env binding = %+v", missing)
	}

	// 空绑定与无目录原样返回。
	if got := liveEnvBinding(dir, port.EnvBinding{}); got.ID != "" || got.Online {
		t.Fatalf("empty binding = %+v", got)
	}
	if got := liveEnvBinding(nil, port.EnvBinding{ID: "env-1", Online: true}); !got.Online {
		t.Fatalf("nil dir changed binding: %+v", got)
	}
}
