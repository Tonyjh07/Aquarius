//go:build windows

package ctl

import (
	"io"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
)

var (
	ctlKernel32        = syscall.NewLazyDLL("kernel32.dll")
	ctlGetConsoleOutCP = ctlKernel32.NewProc("GetConsoleOutputCP")
	ctlGetConsoleCP    = ctlKernel32.NewProc("GetConsoleCP")
	ctlGetConsoleMode  = ctlKernel32.NewProc("GetConsoleMode")
	ctlGetOEMCP        = ctlKernel32.NewProc("GetOEMCP")
)

func codePageOutput() uint32 {
	if p, _, _ := ctlGetConsoleOutCP.Call(); p != 0 {
		return uint32(p)
	}
	if p, _, _ := ctlGetOEMCP.Call(); p != 0 {
		return uint32(p)
	}
	return 0
}

func codePageInput() uint32 {
	if p, _, _ := ctlGetConsoleCP.Call(); p != 0 {
		return uint32(p)
	}
	return codePageOutput()
}

func isConsoleFile(f *os.File) bool {
	if f == nil {
		return false
	}
	var mode uint32
	ok, _, _ := ctlGetConsoleMode.Call(f.Fd(), uintptr(unsafe.Pointer(&mode)))
	return ok != 0
}

func encodingForCP(cp uint32) encoding.Encoding {
	switch cp {
	case 936, 54936, 0:
		return simplifiedchinese.GBK
	case 1252:
		return charmap.Windows1252
	}
	return nil
}

// newConsoleWriter Windows 控制台不是 UTF-8 代码页时把输出编码转成当前代码页；
// 重定向到管道/文件时保持 UTF-8（调用方按文本工具读取）。
func newConsoleWriter(w io.Writer) io.Writer {
	f, ok := w.(*os.File)
	if !ok || !isConsoleFile(f) {
		return w
	}
	cp := codePageOutput()
	if cp == 0 || cp == 65001 {
		return w
	}
	enc := encodingForCP(cp)
	if enc == nil {
		return w
	}
	return &cpWriter{w: w, enc: enc.NewEncoder()}
}

type cpWriter struct {
	w   io.Writer
	enc *encoding.Encoder
}

func (c *cpWriter) Write(p []byte) (int, error) {
	raw, err := c.enc.Bytes(p)
	if err != nil {
		raw = nil
		for _, r := range string(p) {
			b, e := c.enc.Bytes([]byte(string(r)))
			if e != nil {
				raw = append(raw, '?')
				continue
			}
			raw = append(raw, b...)
		}
	}
	if _, err := c.w.Write(raw); err != nil {
		return 0, err
	}
	return len(p), nil
}

// decodeConsoleBytes 控制台输入按输入代码页解成 UTF-8；非控制台或 UTF-8 代码页原样返回。
func decodeConsoleBytes(b []byte, isConsole bool) string {
	if !isConsole {
		return string(b)
	}
	cp := codePageInput()
	if cp == 0 || cp == 65001 {
		return string(b)
	}
	enc := encodingForCP(cp)
	if enc == nil {
		return string(b)
	}
	out, err := enc.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(out)
}

func stdoutIsConsole(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && isConsoleFile(f)
}

func stdinIsConsole(r io.Reader) bool {
	f, ok := r.(*os.File)
	return ok && isConsoleFile(f)
}
