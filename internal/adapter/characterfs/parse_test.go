package characterfs

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// b64 JSON 的 base64（PNG tEXt 载荷）。
func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// pngWithText 拼一个带 tEXt 块的 PNG（CRC 置零——读取端不校验）。
func pngWithText(chunks ...[2]string) []byte {
	var b bytes.Buffer
	b.Write(pngMagic)
	for _, c := range chunks {
		data := append([]byte(c[0]), 0)
		data = append(data, c[1]...)
		var lb [4]byte
		binary.BigEndian.PutUint32(lb[:], uint32(len(data)))
		b.Write(lb[:])
		b.WriteString("tEXt")
		b.Write(data)
		b.Write([]byte{0, 0, 0, 0})
	}
	return b.Bytes()
}

// TestParseBookRetrievalFields 世界书检索字段（D294）：两代写法合并、`extensions.position`
// 数字优先于顶层字符串、缺键取缺省。
func TestParseBookRetrievalFields(t *testing.T) {
	raw := []byte(`{"spec":"chara_card_v3","spec_version":"3.0","data":{
		"name":"Aria",
		"character_book":{"entries":[
			{"keys":["a","a",""],"key":["b"],"secondary_keys":["c"],"keysecondary":["d"],
			 "insertion_order":50,"order":10,"position":"before_char",
			 "extensions":{"position":4,"depth":2,"role":1,"case_sensitive":true},
			 "content":"full"},
			{"key":["x"],"keysecondary":["y"],"order":7,"position":"after_an","content":"old"},
			{"position":1,"content":"numeric top-level"},
			{"position":"nonsense","content":"unknown"},
			{"content":"bare"}
		]}}}`)
	out, err := parseCard("card.json", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := out.Profile.BookEntries
	if len(got) != 5 {
		t.Fatalf("entries = %d, want 5", len(got))
	}
	want := []port.BookEntry{
		{Comment: "", Content: "full", Enabled: true,
			Keys: []string{"a", "b"}, SecondaryKeys: []string{"c", "d"},
			Order: 50, Position: port.BookAtDepth, Depth: 2, Role: port.BookRoleUser, CaseSensitive: true},
		{Comment: "", Content: "old", Enabled: true,
			Keys: []string{"x"}, SecondaryKeys: []string{"y"},
			Order: 7, Position: port.BookAfterAuthorNote, Depth: 4, Role: port.BookRoleSystem},
		{Comment: "", Content: "numeric top-level", Enabled: true,
			Position: port.BookAfterChar, Depth: 4, Role: port.BookRoleSystem},
		{Comment: "", Content: "unknown", Enabled: true,
			Position: port.BookAfterChar, Depth: 4, Role: port.BookRoleSystem},
		{Comment: "", Content: "bare", Enabled: true,
			Position: port.BookAfterChar, Depth: 4, Role: port.BookRoleSystem},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %+v\nwant %+v", got, want)
	}
}

// TestParseBookTitle 条目名：`comment` 优先，`name` 兜底，两者都空则空。
func TestParseBookTitle(t *testing.T) {
	raw := []byte(`{"spec":"chara_card_v3","spec_version":"3.0","data":{"name":"A",
		"character_book":{"entries":[
			{"comment":"C","name":"N","content":"1"},
			{"name":"N2","content":"2"},
			{"content":"3"}
		]}}}`)
	out, err := parseCard("card.json", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var titles []string
	for _, e := range out.Profile.BookEntries {
		titles = append(titles, e.Comment)
	}
	if want := []string{"C", "N2", ""}; !reflect.DeepEqual(titles, want) {
		t.Fatalf("titles = %q, want %q", titles, want)
	}
}

// TestParseJSONV2 纯 JSON V2 卡的字段归一：投影字段分列读入、元数据只留展示、
// 世界书条目带出 enabled / constant（缺 enabled 默认 true）。
func TestParseJSONV2(t *testing.T) {
	raw := []byte(`{"spec":"chara_card_v2","spec_version":"2.0","data":{
		"name":"Aria","nickname":"Ari","description":"desc","personality":"calm","scenario":"room",
		"first_mes":"hi {{user}}","mes_example":"ex","system_prompt":"sys","post_history_instructions":"tail",
		"alternate_greetings":["g1","g2"],"creator":"me","character_version":"1.2","tags":["a","b"],
		"character_book":{"entries":[
			{"comment":"Lore","content":"body","constant":true,"enabled":true},
			{"comment":"Off","content":"x","constant":true,"enabled":false},
			{"comment":"Def","content":"y","constant":false}
		]}}}`)
	out, err := parseCard("card.json", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Source != "json" || out.Info.Spec != "v2" {
		t.Fatalf("source/spec = %q/%q, want json/v2", out.Info.Source, out.Info.Spec)
	}
	if out.Info.Name != "Aria" || out.Info.Display != "Ari" {
		t.Fatalf("name/display = %q/%q", out.Info.Name, out.Info.Display)
	}
	if out.Info.Creator != "me" || out.Info.Version != "1.2" || len(out.Info.Tags) != 2 {
		t.Fatalf("metadata = %+v", out.Info)
	}
	if out.Info.Greetings != 2 || out.Info.BookEntries != 3 {
		t.Fatalf("counts = greetings %d, book %d", out.Info.Greetings, out.Info.BookEntries)
	}
	if out.Profile.Description != "desc" || out.Profile.Personality != "calm" ||
		out.Profile.Scenario != "room" || out.Profile.SystemPrompt != "sys" ||
		out.Profile.Examples != "ex" || out.Profile.FirstMes != "hi {{user}}" ||
		out.Profile.PostHistory != "tail" {
		t.Fatalf("profile = %+v", out.Profile)
	}
	if !bytes.Equal(out.RawJSON, raw) {
		t.Fatalf("RawJSON must be the card bytes verbatim")
	}
	want := []port.BookEntry{
		{Comment: "Lore", Content: "body", Constant: true, Enabled: true,
			Position: port.BookAfterChar, Depth: 4, Role: port.BookRoleSystem},
		{Comment: "Off", Content: "x", Constant: true, Enabled: false,
			Position: port.BookAfterChar, Depth: 4, Role: port.BookRoleSystem},
		{Comment: "Def", Content: "y", Constant: false, Enabled: true,
			Position: port.BookAfterChar, Depth: 4, Role: port.BookRoleSystem},
	}
	if !reflect.DeepEqual(out.Profile.BookEntries, want) {
		t.Fatalf("book = %+v, want %+v", out.Profile.BookEntries, want)
	}
}

// TestParseCardHasDataOnlyReadsData 有 data 对象时顶层镜像字段一律不看（实测两边不一致）。
func TestParseCardHasDataOnlyReadsData(t *testing.T) {
	raw := []byte(`{"spec_version":"2.0","name":"TOP","description":"TOP-DESC","data":{"name":"Inner","description":"INNER"}}`)
	out, err := parseCard("card.json", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Name != "Inner" || out.Profile.Description != "INNER" {
		t.Fatalf("must read data only, got name=%q desc=%q", out.Info.Name, out.Profile.Description)
	}
}

// TestParseCardV3Nickname V3 的 nickname 优先作 {{char}} 取值。
func TestParseCardV3Nickname(t *testing.T) {
	out, err := parseCard("card.json", []byte(`{"spec":"chara_card_v3","spec_version":"3.0","data":{"name":"N","nickname":"Nick"}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Spec != "v3" || out.Info.Display != "Nick" {
		t.Fatalf("spec/display = %q/%q, want v3/Nick", out.Info.Spec, out.Info.Display)
	}
}

// TestParseCardHigherVersionImported 高于 3.x 的版本仍导入并记 v3+ 警告（只读导入，拒收更糟）。
func TestParseCardHigherVersionImported(t *testing.T) {
	out, err := parseCard("card.json", []byte(`{"spec_version":"4.0","data":{"name":"N"}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Spec != "v3+" {
		t.Fatalf("spec = %q, want v3+", out.Info.Spec)
	}
	if !warnsContain(out.Info.Warnings, "4.0") {
		t.Fatalf("warnings = %v, want a note about 4.0", out.Info.Warnings)
	}
}

// TestParseCardPureV1Rejected 顶层六字段齐、没有 data 的纯 V1 卡报「本版不读」。
func TestParseCardPureV1Rejected(t *testing.T) {
	raw := []byte(`{"name":"N","description":"d","personality":"p","scenario":"s","first_mes":"f","mes_example":"e"}`)
	_, err := parseCard("card.json", raw)
	if err == nil || !strings.Contains(err.Error(), "V1") {
		t.Fatalf("pure V1 err = %v, want a V1 rejection", err)
	}
}

// TestParseCardNoDataBestEffort 没有 data 又不是纯 V1：按顶层字段尽力读并记警告。
func TestParseCardNoDataBestEffort(t *testing.T) {
	raw := []byte(`{"spec":"chara_card_v2","spec_version":"2.0","name":"N","description":"d"}`)
	out, err := parseCard("card.json", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Name != "N" || out.Profile.Description != "d" {
		t.Fatalf("best-effort read failed: %+v", out.Info)
	}
	if !warnsContain(out.Info.Warnings, "data") {
		t.Fatalf("warnings = %v, want a note about the missing data object", out.Info.Warnings)
	}
}

// TestParseCardNameRequired name 去掉空白后为空即拒绝。
func TestParseCardNameRequired(t *testing.T) {
	_, err := parseCard("card.json", []byte(`{"spec_version":"2.0","data":{"description":"d"}}`))
	if err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("err = %v, want a name-required error", err)
	}
}

// TestParseCardBOMStripped 带 BOM 的 JSON 也能读（json.Unmarshal 本身拒 BOM）。
func TestParseCardBOMStripped(t *testing.T) {
	raw := append(append([]byte{}, bom...), []byte(`{"spec_version":"2.0","data":{"name":"N"}}`)...)
	out, err := parseCard("card.json", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Name != "N" {
		t.Fatalf("name = %q", out.Info.Name)
	}
}

// TestParseCardBookEnabled 条目启用位：extensions.enabled 优先于 enabled，二者都缺 = true。
func TestParseCardBookEnabled(t *testing.T) {
	raw := []byte(`{"spec_version":"2.0","data":{"name":"N","character_book":{"entries":[
		{"comment":"a","content":"c","enabled":false,"extensions":{"enabled":true}},
		{"comment":"b","content":"c"},
		{"comment":"c","content":"c","enabled":false}
	]}}}`)
	out, err := parseCard("card.json", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := []bool{true, true, false}
	for i, e := range out.Profile.BookEntries {
		if e.Enabled != want[i] {
			t.Fatalf("entry %d enabled = %v, want %v", i, e.Enabled, want[i])
		}
	}
}

// TestParsePNGCharaOnly 只带 chara 块的 PNG 卡能读，头像来源 = 原图字节。
func TestParsePNGCharaOnly(t *testing.T) {
	js := `{"spec_version":"2.0","data":{"name":"FromChara"}}`
	data := pngWithText([2]string{"chara", b64(js)})
	out, err := parseCard("card.png", data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Name != "FromChara" || out.Info.Source != "png" {
		t.Fatalf("name/source = %q/%q", out.Info.Name, out.Info.Source)
	}
	if !bytes.Equal(out.RawJSON, []byte(js)) {
		t.Fatalf("RawJSON = %q, want decoded JSON", out.RawJSON)
	}
	if !bytes.Equal(out.Avatar, data) {
		t.Fatalf("avatar source must be the original PNG bytes")
	}
}

// TestParsePNGCCV3Wins ccv3 优先于 chara，关键字大小写不敏感。
func TestParsePNGCCV3Wins(t *testing.T) {
	chara := `{"spec_version":"2.0","data":{"name":"FromChara"}}`
	ccv3 := `{"spec_version":"3.0","data":{"name":"FromCCV3"}}`
	data := pngWithText([2]string{"chara", b64(chara)}, [2]string{"CCV3", b64(ccv3)})
	out, err := parseCard("card.png", data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Name != "FromCCV3" {
		t.Fatalf("name = %q, want ccv3 to win", out.Info.Name)
	}
}

// TestParsePNGNoCard PNG 里没有 tEXt 卡数据即报错。
func TestParsePNGNoCard(t *testing.T) {
	_, err := parseCard("card.png", append([]byte{}, pngMagic...))
	if err == nil || !strings.Contains(err.Error(), "tEXt") {
		t.Fatalf("err = %v, want a missing-tEXt error", err)
	}
}

// TestParseCardLimits 上限（§5.17）：投影字段 256 KiB、Tail 8000 字符、单卡文件 64 MiB，
// 超限一律报错、不截断。
func TestParseCardLimits(t *testing.T) {
	big := strings.Repeat("x", maxFieldBytes+1)
	if _, err := parseCard("card.json", cardJSONWith(map[string]any{"name": "N", "description": big})); err == nil || !strings.Contains(err.Error(), "description") {
		t.Fatalf("oversized field err = %v", err)
	}

	tail := strings.Repeat("y", maxTailRunes+1)
	if _, err := parseCard("card.json", cardJSONWith(map[string]any{"name": "N", "post_history_instructions": tail})); err == nil || !strings.Contains(err.Error(), "post_history") {
		t.Fatalf("oversized tail err = %v", err)
	}

	if _, err := parseCard("card.json", make([]byte, maxCardFileBytes+1)); err == nil || !strings.Contains(err.Error(), "64 MiB") {
		t.Fatalf("oversized file err = %v", err)
	}
}

// TestParseCardUnrecognized 认不出的容器明确报因，不瞎猜。
func TestParseCardUnrecognized(t *testing.T) {
	if _, err := parseCard("card.bin", []byte("hello")); err == nil || !strings.Contains(err.Error(), i18n.T("char.load.unknown_format")) {
		t.Fatalf("err = %v, want an unrecognized-container error", err)
	}
}

// TestParseCardUnsupportedMechanisms 导入回执第三类：卡里带了哪些本版不执行的机制（§5.17）。
// 扫顶层 / data / 顶层 extensions / data.extensions 四个 scope，四个键各报一次、按固定顺序；
// 空值（null / {} / [] / ""）不算「带了机制」。
func TestParseCardUnsupportedMechanisms(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"depth_in_data", `{"spec_version":"2.0","data":{"name":"N","depth_prompt":{"depth":4,"prompt":"x"}}}`, []string{"depth_prompt"}},
		{"regex_top", `{"spec_version":"2.0","regex_scripts":[{"find":"a"}],"data":{"name":"N"}}`, []string{"regex_scripts"}},
		{"helper_top_ext", `{"spec_version":"2.0","extensions":{"tavern_helper":{"x":1}},"data":{"name":"N"}}`, []string{"tavern_helper"}},
		{"weave_data_ext", `{"spec_version":"2.0","data":{"name":"N","extensions":{"tavernweave":{"y":1}}}}`, []string{"tavernweave"}},
		{"empty_null", `{"spec_version":"2.0","regex_scripts":null,"data":{"name":"N","depth_prompt":{}}}`, nil},
		{"empty_arr_str", `{"spec_version":"2.0","data":{"name":"N","regex_scripts":[],"depth_prompt":""}}`, nil},
		{"all_fixed_order", `{"spec_version":"2.0","regex_scripts":[1],"extensions":{"tavern_helper":{"x":1},"tavernweave":{"y":1}},"data":{"name":"N","depth_prompt":"d"}}`, []string{"regex_scripts", "tavern_helper", "tavernweave", "depth_prompt"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := parseCard("card.json", []byte(c.raw))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if strings.Join(out.Info.Unsupported, ",") != strings.Join(c.want, ",") {
				t.Fatalf("unsupported = %v, want %v", out.Info.Unsupported, c.want)
			}
		})
	}
}

// TestParseCardAssetsCount 资产数按生效 data.assets 计（图标之外的表情 / 背景 / 语音也计入，不内联）。
func TestParseCardAssetsCount(t *testing.T) {
	out, err := parseCard("card.json", []byte(`{"spec":"chara_card_v3","spec_version":"3.0","data":{"name":"N","assets":[
		{"type":"icon","name":"main","uri":"embeded://a.png"},
		{"type":"expression","name":"smile","uri":"embeded://b.png"}
	]}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Info.Assets != 2 {
		t.Fatalf("assets = %d, want 2", out.Info.Assets)
	}
}

// cardJSONWith 拼一张最小 V2 卡 JSON，data 用给定字段。
func cardJSONWith(data map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{"spec_version": "2.0", "data": data})
	return b
}

// warnsContain 警告列表里是否有含子串的一条。
func warnsContain(warnings []string, sub string) bool {
	for _, w := range warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}
