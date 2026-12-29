package wire

// connect.go 界面端连接地址的规范化：启动参数、连接页与「关于」页的更换服务器共用同一份
// 规则，三处各写一份迟早会出现「旗标收了、页面不收」的错位。

import (
	"errors"
	"net/url"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// NormalizeBaseURL 校验并规范化界面端要连接的服务器根地址。
//
// 只填主机与端口时补 http://（局域网里最常手敲的就是 `192.168.1.10:8765`）；接受 http 与
// https，必须带主机名；带路径前缀的反向代理地址保留路径，去掉末尾斜杠。拒绝带账号密码、
// 查询串或锚点的写法：那些拼进 `/events` 之类路径后不会得到用户以为的地址。
func NormalizeBaseURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New(i18n.T("remote.connect.err_empty"))
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New(i18n.Tf("remote.connect.err_invalid", "url", strings.TrimSpace(raw)))
	}
	return strings.TrimRight(u.String(), "/"), nil
}
