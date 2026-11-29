package yaeplug

// thirdparty_test.go 预注册第三方符号表的逐库实测：每个入表的库都要在解释器里
// import 成功、调用一次核心功能（dynamic-plugin-design.md §4 第 3 条的「逐库评估」
// 以此为验收）。新库进表时在这里补一段，实测不过的库不上。

import (
	"strings"
	"testing"

	"github.com/traefik/yaegi/interp"
)

// evalWithLibs 起一个带全量符号表的解释器，跑一段插件视角的代码。
func evalWithLibs(t *testing.T, src string) {
	t.Helper()
	i := interp.New(interp.Options{})
	if err := i.Use(symbols()); err != nil {
		t.Fatalf("Use: %v", err)
	}
	if _, err := i.Eval(src); err != nil {
		t.Fatalf("解释失败：%v", err)
	}
}

func TestThirdPartyYAML(t *testing.T) {
	evalWithLibs(t, `package main

import (
	"fmt"

	yaml "gopkg.in/yaml.v3"
)

func main() {
	type cfg struct {
		Name string `+"`yaml:\"name\"`"+`
		N    int    `+"`yaml:\"n\"`"+`
	}
	var c cfg
	if err := yaml.Unmarshal([]byte("name: aq\nn: 3"), &c); err != nil {
		panic(err)
	}
	if c.Name != "aq" || c.N != 3 {
		panic("yaml roundtrip wrong")
	}
	_ = fmt.Sprint(c.Name)
}`)
}

func TestThirdPartyTOML(t *testing.T) {
	evalWithLibs(t, `package main

import (
	toml "github.com/BurntSushi/toml"
)

func main() {
	var c struct {
		Name string
		N    int
	}
	if _, err := toml.Decode("Name = \"aq\"\nN = 7", &c); err != nil {
		panic(err)
	}
	if c.Name != "aq" || c.N != 7 {
		panic("toml decode wrong")
	}
}`)
}

func TestThirdPartyUUID(t *testing.T) {
	evalWithLibs(t, `package main

import (
	uuid "github.com/google/uuid"
)

func main() {
	id := uuid.New()
	if _, err := uuid.Parse(id.String()); err != nil {
		panic(err)
	}
	if uuid.NameSpaceDNS.String() != "6ba7b810-9dad-11d1-80b4-00c04fd430c8" {
		panic("namespace uuid wrong")
	}
}`)
}

func TestThirdPartyXNetHTML(t *testing.T) {
	evalWithLibs(t, `package main

import (
	"strings"

	html "golang.org/x/net/html"
)

func main() {
	doc, err := html.Parse(strings.NewReader("<html><body><p>hi</p></body></html>"))
	if err != nil {
		panic(err)
	}
	var text strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			text.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if text.String() != "hi" {
		panic("html text wrong: " + text.String())
	}
}`)
}

func TestThirdPartyXTextSimplifiedChinese(t *testing.T) {
	evalWithLibs(t, `package main

import (
	"bytes"
	"io"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

func main() {
	dec := simplifiedchinese.GBK.NewDecoder()
	out, err := io.ReadAll(transform.NewReader(bytes.NewReader([]byte{0xC4, 0xE3, 0xBA, 0xC3}), dec))
	if err != nil {
		panic(err)
	}
	if string(out) != "你好" {
		panic("gbk decode wrong: " + string(out))
	}
}`)
}

func TestThirdPartyXTextEncoding(t *testing.T) {
	evalWithLibs(t, `package main

import (
	encpkg "golang.org/x/text/encoding"
)

func main() {
	if encpkg.ASCIISub != 26 {
		panic("ascii subst rune wrong")
	}
	if encpkg.Replacement == nil {
		panic("replacement encoding missing")
	}
	enc := encpkg.Nop.NewEncoder()
	out, err := enc.Bytes([]byte("abc"))
	if err != nil || string(out) != "abc" {
		panic("nop encoding wrong")
	}
}`)
}

func TestThirdPartyXTextTransform(t *testing.T) {
	evalWithLibs(t, `package main

import (
	"strings"

	"golang.org/x/text/transform"
)

func main() {
	out, _, err := transform.String(transform.Nop, "plain")
	if err != nil || out != "plain" {
		panic("nop transform wrong")
	}
	r := transform.NewReader(strings.NewReader("abc"), transform.Nop)
	buf := make([]byte, 8)
	n, err := r.Read(buf)
	if err != nil || string(buf[:n]) != "abc" {
		panic("reader transform wrong")
	}
}`)
}

func TestThirdPartySSH(t *testing.T) {
	// ssh 库只验 import 与纯函数形状：解释器跑不了网络握手，也不该在单测里做。
	evalWithLibs(t, `package main

import (
	"fmt"

	ssh "golang.org/x/crypto/ssh"
)

func main() {
	known := ssh.ClientConfig{}
	_ = known
	ciphers := ssh.SupportedAlgorithms().Ciphers
	found := false
	for _, c := range ciphers {
		if c == "aes128-gcm@openssh.com" {
			found = true
		}
	}
	if !found {
		panic(fmt.Sprint("unexpected cipher list: ", ciphers))
	}
}`)
}

// TestThirdPartyUnknownImportRejects 表里没有的库 import 即报因（§4 第 3 条的反面）。
func TestThirdPartyUnknownImportRejects(t *testing.T) {
	i := interp.New(interp.Options{})
	if err := i.Use(symbols()); err != nil {
		t.Fatal(err)
	}
	_, err := i.Eval(`package main

import "github.com/someone/unsanctioned"

func main() { _ = unsanctioned.X }
`)
	if err == nil || !strings.Contains(err.Error(), "unsanctioned") {
		t.Fatalf("未入表库应报因：%v", err)
	}
}
