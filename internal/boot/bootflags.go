package boot

// bootflags.go 启动参数的声明与解析：run 只消费结果，不再自己铺一串 flag。
//
// 拆出来是因为 run 已经贴着行数上限（funcsize_test）：参数只增不减，留在里面迟早要为
// 多一个参数去挤压装配段，而那些行的顺序本身是有意义的。flag 名是对外的契约，只在这一
// 处声明；cmd/aquarius 不重复解析。

import (
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// bootFlags 一次启动的全部参数（§8 / §7.9）。
type bootFlags struct {
	data         string // 数据根目录
	profile      string // 本次运行临时覆盖根指针
	model        string // 覆盖 model.name
	baseURL      string // 覆盖 primary provider 的 base_url
	logLevel     string // 覆盖 ui.log_level
	logFmt       string // 运行日志形态
	mode         string // 进程角色（只有全量构建认这个键）
	listen       string // 服务器监听地址（服务器角色与 -mode=server 用）
	token        string // 服务器访问令牌（服务器角色用，也用于界面端连接鉴权）
	allowNoToken bool   // 显式允许非回环无令牌监听
	connect      string // 界面端连接远程服务器地址（界面角色用）
	name         string // 界面端设备名（界面角色用）
	version      bool   // 打印版本后退出
	doctor       bool   // 命令行体检后退出
}

// parseFlags 解析启动参数。done = 不必继续启动（-h 或参数写错），按 code 退出。
// role 是构建期固定的角色：只有全量端注册 -mode；固定角色收到它就按未知参数报错，
// 并指出该用哪份产物。
func parseFlags(args []string, stderr io.Writer, role Role) (f bootFlags, code int, done bool) {
	if role != RoleFull {
		if bad, ok := hasModeFlag(args); ok {
			fmt.Fprintln(stderr, i18n.Tf("cmd.boot.err.mode_fixed", "arg", bad, "artifact", role.artifact()))
			return bootFlags{}, 2, true
		}
	}
	// 集合名用产物名：`-h` 的输出第一行是「Usage of aquarius-server:」，用户拿错产物时
	// 一眼能看出自己在跑哪一份。
	flags := flag.NewFlagSet(role.artifact(), flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&f.data, "data", "", i18n.T("cmd.boot.flag.data"))
	flags.StringVar(&f.profile, "profile", "", i18n.T("cmd.boot.flag.profile"))
	flags.StringVar(&f.model, "model", "", i18n.T("cmd.boot.flag.model"))
	flags.StringVar(&f.baseURL, "base-url", "", i18n.T("cmd.boot.flag.base_url"))
	flags.StringVar(&f.logLevel, "log-level", "", i18n.T("cmd.boot.flag.log_level"))
	flags.StringVar(&f.logFmt, "log-format", "", i18n.T("cmd.boot.flag.log_format"))
	if role == RoleFull {
		flags.StringVar(&f.mode, "mode", "", i18n.T("cmd.boot.flag.mode"))
	}
	// 服务器监听与令牌：服务器产物与全量构建（-mode=server）用得上，其余角色不注册。
	if role == RoleFull || role == RoleServer {
		flags.StringVar(&f.listen, "listen", "", i18n.T("cmd.boot.flag.listen"))
		flags.StringVar(&f.token, "token", "", i18n.T("cmd.boot.flag.token"))
		flags.BoolVar(&f.allowNoToken, "allow-no-token", false, i18n.T("cmd.boot.flag.allow_no_token"))
	}
	if role == RoleUI || role == RoleFull || role == RoleRuntime {
		flags.StringVar(&f.connect, "connect", "", i18n.T("cmd.boot.flag.connect"))
		flags.StringVar(&f.name, "name", "", i18n.T("cmd.boot.flag.name"))
		if role == RoleUI || role == RoleRuntime {
			flags.StringVar(&f.token, "token", "", i18n.T("cmd.boot.flag.token"))
		}
	}
	flags.BoolVar(&f.version, "version", false, i18n.T("cmd.boot.flag.version"))
	flags.BoolVar(&f.doctor, "doctor", false, i18n.T("cmd.boot.flag.doctor"))
	if err := flags.Parse(args); err != nil {
		return bootFlags{}, 2, true
	}
	return f, 0, false
}

// tokenSetting 解析访问令牌：-token 优先，留空时读环境变量 AQUARIUS_TOKEN（令牌不落盘、
// 不进配置与日志；界面端连接页里填的令牌只用于本次运行）。
func tokenSetting(flagVal string) string {
	if v := strings.TrimSpace(flagVal); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("AQUARIUS_TOKEN"))
}

// hasModeFlag 参数里是否出现了 -mode（含 -mode=x 与 --mode）。固定角色在建 flag
// 集合之前先扫一遍：注册都没注册的键，交给 flag 包只会报一句看不出该用哪份产物的话。
func hasModeFlag(args []string) (string, bool) {
	for _, a := range args {
		if a == "--" {
			return "", false
		}
		if a == "-mode" || a == "--mode" || strings.HasPrefix(a, "-mode=") || strings.HasPrefix(a, "--mode=") {
			return a, true
		}
	}
	return "", false
}

// early 两个「打印完就退出」的模式：`-version` 与 `-doctor`。
//
// 两者都在摘控制台之前跑：出口就是终端上的几行字，先把控制台脱离掉，字就打给一个已经
// 看不见的句柄了。`-doctor` 还额外要求只读——所以 `-doctor` 在端口装配之前，见 runDoctorMode。
func (f bootFlags) early(stdout, stderr io.Writer) (code int, done bool) {
	switch {
	case f.version:
		fmt.Fprintf(stdout, "Aquarius %s (%s/%s, %s)\n",
			version, runtime.GOOS, runtime.GOARCH, runtime.Version())
		fmt.Fprintf(stdout, "%s\n", procRole.versionSuffix())
		return 0, true
	case f.doctor:
		return runDoctorMode(f.data, f.profile, stdout, stderr), true
	}
	return 0, false
}
