// thirdparty.go 预注册第三方符号表（D357 / dynamic-plugin-design.md §4 第 3 条）：
// 动态插件不能自带依赖，宿主把精选第三方库的符号表编进二进制，插件即可 import 该库。
// 入表判据：纯 Go、yaegi 可解释（逐库实测，thirdparty_test.go 锁住）、许可入
// THIRD-PARTY-NOTICES.md、体积与安全面过审；**只增不改**——新库追加一个 var 与
// symbols() 里一行，既有键不删不改。
//
// 每个库一块 Symbols 形状的 var（yaegi extract 生成，键 = import 路径/包名）， symbols.go
// 把它们并进解释器符号表。下列各库的生成命令与 yaegiwrap.go 相同（Extractor.extract），
// 本文件各 var 的内容是生成物，手工合并进一个文件便于审阅与只增不改的维护。

package yaeplug

import (
	"crypto"
	"github.com/BurntSushi/toml"
	"github.com/google/uuid"
	"go/constant"
	"go/token"
	"golang.org/x/crypto/ssh"
	"golang.org/x/net/html"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
	"gopkg.in/yaml.v3"
	"io"
	"net"
	"reflect"
)

// t_gopkg_in_yaml_v3_Symbols：gopkg.in/yaml.v3

var t_gopkg_in_yaml_v3_Symbols = map[string]map[string]reflect.Value{
	"gopkg.in/yaml.v3/yaml": {
		// function, constant and variable definitions
		"AliasNode":         reflect.ValueOf(yaml.AliasNode),
		"DocumentNode":      reflect.ValueOf(yaml.DocumentNode),
		"DoubleQuotedStyle": reflect.ValueOf(yaml.DoubleQuotedStyle),
		"FlowStyle":         reflect.ValueOf(yaml.FlowStyle),
		"FoldedStyle":       reflect.ValueOf(yaml.FoldedStyle),
		"LiteralStyle":      reflect.ValueOf(yaml.LiteralStyle),
		"MappingNode":       reflect.ValueOf(yaml.MappingNode),
		"Marshal":           reflect.ValueOf(yaml.Marshal),
		"NewDecoder":        reflect.ValueOf(yaml.NewDecoder),
		"NewEncoder":        reflect.ValueOf(yaml.NewEncoder),
		"ScalarNode":        reflect.ValueOf(yaml.ScalarNode),
		"SequenceNode":      reflect.ValueOf(yaml.SequenceNode),
		"SingleQuotedStyle": reflect.ValueOf(yaml.SingleQuotedStyle),
		"TaggedStyle":       reflect.ValueOf(yaml.TaggedStyle),
		"Unmarshal":         reflect.ValueOf(yaml.Unmarshal),

		// type definitions
		"Decoder":     reflect.ValueOf((*yaml.Decoder)(nil)),
		"Encoder":     reflect.ValueOf((*yaml.Encoder)(nil)),
		"IsZeroer":    reflect.ValueOf((*yaml.IsZeroer)(nil)),
		"Kind":        reflect.ValueOf((*yaml.Kind)(nil)),
		"Marshaler":   reflect.ValueOf((*yaml.Marshaler)(nil)),
		"Node":        reflect.ValueOf((*yaml.Node)(nil)),
		"Style":       reflect.ValueOf((*yaml.Style)(nil)),
		"TypeError":   reflect.ValueOf((*yaml.TypeError)(nil)),
		"Unmarshaler": reflect.ValueOf((*yaml.Unmarshaler)(nil)),

		// interface wrapper definitions
		"_IsZeroer":    reflect.ValueOf((*_gopkg_in_yaml_v3_IsZeroer)(nil)),
		"_Marshaler":   reflect.ValueOf((*_gopkg_in_yaml_v3_Marshaler)(nil)),
		"_Unmarshaler": reflect.ValueOf((*_gopkg_in_yaml_v3_Unmarshaler)(nil)),
	},
}

// _gopkg_in_yaml_v3_IsZeroer is an interface wrapper for IsZeroer type
type _gopkg_in_yaml_v3_IsZeroer struct {
	IValue  interface{}
	WIsZero func() bool
}

func (W _gopkg_in_yaml_v3_IsZeroer) IsZero() bool { return W.WIsZero() }

// _gopkg_in_yaml_v3_Marshaler is an interface wrapper for Marshaler type
type _gopkg_in_yaml_v3_Marshaler struct {
	IValue       interface{}
	WMarshalYAML func() (interface{}, error)
}

func (W _gopkg_in_yaml_v3_Marshaler) MarshalYAML() (interface{}, error) { return W.WMarshalYAML() }

// _gopkg_in_yaml_v3_Unmarshaler is an interface wrapper for Unmarshaler type
type _gopkg_in_yaml_v3_Unmarshaler struct {
	IValue         interface{}
	WUnmarshalYAML func(value *yaml.Node) error
}

func (W _gopkg_in_yaml_v3_Unmarshaler) UnmarshalYAML(value *yaml.Node) error {
	return W.WUnmarshalYAML(value)
}

// t_github_com_BurntSushi_toml_Symbols：github.com/BurntSushi/toml

var t_github_com_BurntSushi_toml_Symbols = map[string]map[string]reflect.Value{
	"github.com/BurntSushi/toml/toml": {
		// function, constant and variable definitions
		"Decode":          reflect.ValueOf(toml.Decode),
		"DecodeFS":        reflect.ValueOf(toml.DecodeFS),
		"DecodeFile":      reflect.ValueOf(toml.DecodeFile),
		"DecodeReader":    reflect.ValueOf(toml.DecodeReader),
		"Marshal":         reflect.ValueOf(toml.Marshal),
		"NewDecoder":      reflect.ValueOf(toml.NewDecoder),
		"NewEncoder":      reflect.ValueOf(toml.NewEncoder),
		"PrimitiveDecode": reflect.ValueOf(toml.PrimitiveDecode),
		"Unmarshal":       reflect.ValueOf(toml.Unmarshal),

		// type definitions
		"Decoder":         reflect.ValueOf((*toml.Decoder)(nil)),
		"Encoder":         reflect.ValueOf((*toml.Encoder)(nil)),
		"Key":             reflect.ValueOf((*toml.Key)(nil)),
		"Marshaler":       reflect.ValueOf((*toml.Marshaler)(nil)),
		"MetaData":        reflect.ValueOf((*toml.MetaData)(nil)),
		"ParseError":      reflect.ValueOf((*toml.ParseError)(nil)),
		"Position":        reflect.ValueOf((*toml.Position)(nil)),
		"Primitive":       reflect.ValueOf((*toml.Primitive)(nil)),
		"TextMarshaler":   reflect.ValueOf((*toml.TextMarshaler)(nil)),
		"TextUnmarshaler": reflect.ValueOf((*toml.TextUnmarshaler)(nil)),
		"Unmarshaler":     reflect.ValueOf((*toml.Unmarshaler)(nil)),

		// interface wrapper definitions
		"_Marshaler":       reflect.ValueOf((*_github_com_BurntSushi_toml_Marshaler)(nil)),
		"_TextMarshaler":   reflect.ValueOf((*_github_com_BurntSushi_toml_TextMarshaler)(nil)),
		"_TextUnmarshaler": reflect.ValueOf((*_github_com_BurntSushi_toml_TextUnmarshaler)(nil)),
		"_Unmarshaler":     reflect.ValueOf((*_github_com_BurntSushi_toml_Unmarshaler)(nil)),
	},
}

// _github_com_BurntSushi_toml_Marshaler is an interface wrapper for Marshaler type
type _github_com_BurntSushi_toml_Marshaler struct {
	IValue       interface{}
	WMarshalTOML func() ([]byte, error)
}

func (W _github_com_BurntSushi_toml_Marshaler) MarshalTOML() ([]byte, error) { return W.WMarshalTOML() }

// _github_com_BurntSushi_toml_TextMarshaler is an interface wrapper for TextMarshaler type
type _github_com_BurntSushi_toml_TextMarshaler struct {
	IValue       interface{}
	WMarshalText func() (text []byte, err error)
}

func (W _github_com_BurntSushi_toml_TextMarshaler) MarshalText() (text []byte, err error) {
	return W.WMarshalText()
}

// _github_com_BurntSushi_toml_TextUnmarshaler is an interface wrapper for TextUnmarshaler type
type _github_com_BurntSushi_toml_TextUnmarshaler struct {
	IValue         interface{}
	WUnmarshalText func(text []byte) error
}

func (W _github_com_BurntSushi_toml_TextUnmarshaler) UnmarshalText(text []byte) error {
	return W.WUnmarshalText(text)
}

// _github_com_BurntSushi_toml_Unmarshaler is an interface wrapper for Unmarshaler type
type _github_com_BurntSushi_toml_Unmarshaler struct {
	IValue         interface{}
	WUnmarshalTOML func(a0 any) error
}

func (W _github_com_BurntSushi_toml_Unmarshaler) UnmarshalTOML(a0 any) error {
	return W.WUnmarshalTOML(a0)
}

// t_github_com_google_uuid_Symbols：github.com/google/uuid

var t_github_com_google_uuid_Symbols = map[string]map[string]reflect.Value{
	"github.com/google/uuid/uuid": {
		// function, constant and variable definitions
		"ClockSequence":        reflect.ValueOf(uuid.ClockSequence),
		"DisableRandPool":      reflect.ValueOf(uuid.DisableRandPool),
		"EnableRandPool":       reflect.ValueOf(uuid.EnableRandPool),
		"FromBytes":            reflect.ValueOf(uuid.FromBytes),
		"Future":               reflect.ValueOf(uuid.Future),
		"GetTime":              reflect.ValueOf(uuid.GetTime),
		"Group":                reflect.ValueOf(uuid.Group),
		"Invalid":              reflect.ValueOf(uuid.Invalid),
		"IsInvalidLengthError": reflect.ValueOf(uuid.IsInvalidLengthError),
		"Max":                  reflect.ValueOf(&uuid.Max).Elem(),
		"Microsoft":            reflect.ValueOf(uuid.Microsoft),
		"Must":                 reflect.ValueOf(uuid.Must),
		"MustParse":            reflect.ValueOf(uuid.MustParse),
		"NameSpaceDNS":         reflect.ValueOf(&uuid.NameSpaceDNS).Elem(),
		"NameSpaceOID":         reflect.ValueOf(&uuid.NameSpaceOID).Elem(),
		"NameSpaceURL":         reflect.ValueOf(&uuid.NameSpaceURL).Elem(),
		"NameSpaceX500":        reflect.ValueOf(&uuid.NameSpaceX500).Elem(),
		"New":                  reflect.ValueOf(uuid.New),
		"NewDCEGroup":          reflect.ValueOf(uuid.NewDCEGroup),
		"NewDCEPerson":         reflect.ValueOf(uuid.NewDCEPerson),
		"NewDCESecurity":       reflect.ValueOf(uuid.NewDCESecurity),
		"NewHash":              reflect.ValueOf(uuid.NewHash),
		"NewMD5":               reflect.ValueOf(uuid.NewMD5),
		"NewRandom":            reflect.ValueOf(uuid.NewRandom),
		"NewRandomFromReader":  reflect.ValueOf(uuid.NewRandomFromReader),
		"NewSHA1":              reflect.ValueOf(uuid.NewSHA1),
		"NewString":            reflect.ValueOf(uuid.NewString),
		"NewUUID":              reflect.ValueOf(uuid.NewUUID),
		"NewV6":                reflect.ValueOf(uuid.NewV6),
		"NewV7":                reflect.ValueOf(uuid.NewV7),
		"NewV7FromReader":      reflect.ValueOf(uuid.NewV7FromReader),
		"Nil":                  reflect.ValueOf(&uuid.Nil).Elem(),
		"NodeID":               reflect.ValueOf(uuid.NodeID),
		"NodeInterface":        reflect.ValueOf(uuid.NodeInterface),
		"Org":                  reflect.ValueOf(uuid.Org),
		"Parse":                reflect.ValueOf(uuid.Parse),
		"ParseBytes":           reflect.ValueOf(uuid.ParseBytes),
		"Person":               reflect.ValueOf(uuid.Person),
		"RFC4122":              reflect.ValueOf(uuid.RFC4122),
		"Reserved":             reflect.ValueOf(uuid.Reserved),
		"SetClockSequence":     reflect.ValueOf(uuid.SetClockSequence),
		"SetNodeID":            reflect.ValueOf(uuid.SetNodeID),
		"SetNodeInterface":     reflect.ValueOf(uuid.SetNodeInterface),
		"SetRand":              reflect.ValueOf(uuid.SetRand),
		"Validate":             reflect.ValueOf(uuid.Validate),

		// type definitions
		"Domain":   reflect.ValueOf((*uuid.Domain)(nil)),
		"NullUUID": reflect.ValueOf((*uuid.NullUUID)(nil)),
		"Time":     reflect.ValueOf((*uuid.Time)(nil)),
		"UUID":     reflect.ValueOf((*uuid.UUID)(nil)),
		"UUIDs":    reflect.ValueOf((*uuid.UUIDs)(nil)),
		"Variant":  reflect.ValueOf((*uuid.Variant)(nil)),
		"Version":  reflect.ValueOf((*uuid.Version)(nil)),
	},
}

// t_golang_org_x_net_html_Symbols：golang.org/x/net/html

var t_golang_org_x_net_html_Symbols = map[string]map[string]reflect.Value{
	"golang.org/x/net/html/html": {
		// function, constant and variable definitions
		"CommentNode":                reflect.ValueOf(html.CommentNode),
		"CommentToken":               reflect.ValueOf(html.CommentToken),
		"DoctypeNode":                reflect.ValueOf(html.DoctypeNode),
		"DoctypeToken":               reflect.ValueOf(html.DoctypeToken),
		"DocumentNode":               reflect.ValueOf(html.DocumentNode),
		"ElementNode":                reflect.ValueOf(html.ElementNode),
		"EndTagToken":                reflect.ValueOf(html.EndTagToken),
		"ErrBufferExceeded":          reflect.ValueOf(&html.ErrBufferExceeded).Elem(),
		"ErrorNode":                  reflect.ValueOf(html.ErrorNode),
		"ErrorToken":                 reflect.ValueOf(html.ErrorToken),
		"EscapeString":               reflect.ValueOf(html.EscapeString),
		"NewTokenizer":               reflect.ValueOf(html.NewTokenizer),
		"NewTokenizerFragment":       reflect.ValueOf(html.NewTokenizerFragment),
		"Parse":                      reflect.ValueOf(html.Parse),
		"ParseFragment":              reflect.ValueOf(html.ParseFragment),
		"ParseFragmentWithOptions":   reflect.ValueOf(html.ParseFragmentWithOptions),
		"ParseOptionEnableScripting": reflect.ValueOf(html.ParseOptionEnableScripting),
		"ParseWithOptions":           reflect.ValueOf(html.ParseWithOptions),
		"RawNode":                    reflect.ValueOf(html.RawNode),
		"Render":                     reflect.ValueOf(html.Render),
		"SelfClosingTagToken":        reflect.ValueOf(html.SelfClosingTagToken),
		"StartTagToken":              reflect.ValueOf(html.StartTagToken),
		"TextNode":                   reflect.ValueOf(html.TextNode),
		"TextToken":                  reflect.ValueOf(html.TextToken),
		"UnescapeString":             reflect.ValueOf(html.UnescapeString),

		// type definitions
		"Attribute":   reflect.ValueOf((*html.Attribute)(nil)),
		"Node":        reflect.ValueOf((*html.Node)(nil)),
		"NodeType":    reflect.ValueOf((*html.NodeType)(nil)),
		"ParseOption": reflect.ValueOf((*html.ParseOption)(nil)),
		"Token":       reflect.ValueOf((*html.Token)(nil)),
		"TokenType":   reflect.ValueOf((*html.TokenType)(nil)),
		"Tokenizer":   reflect.ValueOf((*html.Tokenizer)(nil)),
	},
}

// t_golang_org_x_text_encoding_simplifiedchinese_Symbols：golang.org/x/text/encoding/simplifiedchinese

var t_golang_org_x_text_encoding_simplifiedchinese_Symbols = map[string]map[string]reflect.Value{
	"golang.org/x/text/encoding/simplifiedchinese/simplifiedchinese": {
		// function, constant and variable definitions
		"All":      reflect.ValueOf(&simplifiedchinese.All).Elem(),
		"GB18030":  reflect.ValueOf(&simplifiedchinese.GB18030).Elem(),
		"GBK":      reflect.ValueOf(&simplifiedchinese.GBK).Elem(),
		"HZGB2312": reflect.ValueOf(&simplifiedchinese.HZGB2312).Elem(),
	},
}

// t_golang_org_x_text_encoding_Symbols：golang.org/x/text/encoding

var t_golang_org_x_text_encoding_Symbols = map[string]map[string]reflect.Value{
	"golang.org/x/text/encoding/encoding": {
		// function, constant and variable definitions
		"ASCIISub":              reflect.ValueOf(constant.MakeFromLiteral("26", token.INT, 0)),
		"ErrInvalidUTF8":        reflect.ValueOf(&encoding.ErrInvalidUTF8).Elem(),
		"HTMLEscapeUnsupported": reflect.ValueOf(encoding.HTMLEscapeUnsupported),
		"Nop":                   reflect.ValueOf(&encoding.Nop).Elem(),
		"ReplaceUnsupported":    reflect.ValueOf(encoding.ReplaceUnsupported),
		"Replacement":           reflect.ValueOf(&encoding.Replacement).Elem(),
		"UTF8Validator":         reflect.ValueOf(&encoding.UTF8Validator).Elem(),

		// type definitions
		"Decoder":  reflect.ValueOf((*encoding.Decoder)(nil)),
		"Encoder":  reflect.ValueOf((*encoding.Encoder)(nil)),
		"Encoding": reflect.ValueOf((*encoding.Encoding)(nil)),

		// interface wrapper definitions
		"_Encoding": reflect.ValueOf((*_golang_org_x_text_encoding_Encoding)(nil)),
	},
}

// _golang_org_x_text_encoding_Encoding is an interface wrapper for Encoding type
type _golang_org_x_text_encoding_Encoding struct {
	IValue      interface{}
	WNewDecoder func() *encoding.Decoder
	WNewEncoder func() *encoding.Encoder
}

func (W _golang_org_x_text_encoding_Encoding) NewDecoder() *encoding.Decoder { return W.WNewDecoder() }
func (W _golang_org_x_text_encoding_Encoding) NewEncoder() *encoding.Encoder { return W.WNewEncoder() }

// t_golang_org_x_text_transform_Symbols：golang.org/x/text/transform

var t_golang_org_x_text_transform_Symbols = map[string]map[string]reflect.Value{
	"golang.org/x/text/transform/transform": {
		// function, constant and variable definitions
		"Append":       reflect.ValueOf(transform.Append),
		"Bytes":        reflect.ValueOf(transform.Bytes),
		"Chain":        reflect.ValueOf(transform.Chain),
		"Discard":      reflect.ValueOf(&transform.Discard).Elem(),
		"ErrEndOfSpan": reflect.ValueOf(&transform.ErrEndOfSpan).Elem(),
		"ErrShortDst":  reflect.ValueOf(&transform.ErrShortDst).Elem(),
		"ErrShortSrc":  reflect.ValueOf(&transform.ErrShortSrc).Elem(),
		"NewReader":    reflect.ValueOf(transform.NewReader),
		"NewWriter":    reflect.ValueOf(transform.NewWriter),
		"Nop":          reflect.ValueOf(&transform.Nop).Elem(),
		"RemoveFunc":   reflect.ValueOf(transform.RemoveFunc),
		"String":       reflect.ValueOf(transform.String),

		// type definitions
		"NopResetter":         reflect.ValueOf((*transform.NopResetter)(nil)),
		"Reader":              reflect.ValueOf((*transform.Reader)(nil)),
		"SpanningTransformer": reflect.ValueOf((*transform.SpanningTransformer)(nil)),
		"Transformer":         reflect.ValueOf((*transform.Transformer)(nil)),
		"Writer":              reflect.ValueOf((*transform.Writer)(nil)),

		// interface wrapper definitions
		"_SpanningTransformer": reflect.ValueOf((*_golang_org_x_text_transform_SpanningTransformer)(nil)),
		"_Transformer":         reflect.ValueOf((*_golang_org_x_text_transform_Transformer)(nil)),
	},
}

// _golang_org_x_text_transform_SpanningTransformer is an interface wrapper for SpanningTransformer type
type _golang_org_x_text_transform_SpanningTransformer struct {
	IValue     interface{}
	WReset     func()
	WSpan      func(src []byte, atEOF bool) (n int, err error)
	WTransform func(dst []byte, src []byte, atEOF bool) (nDst int, nSrc int, err error)
}

func (W _golang_org_x_text_transform_SpanningTransformer) Reset() { W.WReset() }
func (W _golang_org_x_text_transform_SpanningTransformer) Span(src []byte, atEOF bool) (n int, err error) {
	return W.WSpan(src, atEOF)
}
func (W _golang_org_x_text_transform_SpanningTransformer) Transform(dst []byte, src []byte, atEOF bool) (nDst int, nSrc int, err error) {
	return W.WTransform(dst, src, atEOF)
}

// _golang_org_x_text_transform_Transformer is an interface wrapper for Transformer type
type _golang_org_x_text_transform_Transformer struct {
	IValue     interface{}
	WReset     func()
	WTransform func(dst []byte, src []byte, atEOF bool) (nDst int, nSrc int, err error)
}

func (W _golang_org_x_text_transform_Transformer) Reset() { W.WReset() }
func (W _golang_org_x_text_transform_Transformer) Transform(dst []byte, src []byte, atEOF bool) (nDst int, nSrc int, err error) {
	return W.WTransform(dst, src, atEOF)
}

// t_golang_org_x_crypto_ssh_Symbols：golang.org/x/crypto/ssh

var t_golang_org_x_crypto_ssh_Symbols = map[string]map[string]reflect.Value{
	"golang.org/x/crypto/ssh/ssh": {
		// function, constant and variable definitions
		"BannerDisplayStderr":              reflect.ValueOf(ssh.BannerDisplayStderr),
		"CS7":                              reflect.ValueOf(constant.MakeFromLiteral("90", token.INT, 0)),
		"CS8":                              reflect.ValueOf(constant.MakeFromLiteral("91", token.INT, 0)),
		"CertAlgoDSAv01":                   reflect.ValueOf(constant.MakeFromLiteral("\"ssh-dss-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoECDSA256v01":              reflect.ValueOf(constant.MakeFromLiteral("\"ecdsa-sha2-nistp256-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoECDSA384v01":              reflect.ValueOf(constant.MakeFromLiteral("\"ecdsa-sha2-nistp384-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoECDSA521v01":              reflect.ValueOf(constant.MakeFromLiteral("\"ecdsa-sha2-nistp521-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoED25519v01":               reflect.ValueOf(constant.MakeFromLiteral("\"ssh-ed25519-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoMLDSA44v01Go":             reflect.ValueOf(constant.MakeFromLiteral("\"ssh-mldsa-44-cert-v01@golang.org\"", token.STRING, 0)),
		"CertAlgoMLDSA65v01Go":             reflect.ValueOf(constant.MakeFromLiteral("\"ssh-mldsa-65-cert-v01@golang.org\"", token.STRING, 0)),
		"CertAlgoMLDSA87v01Go":             reflect.ValueOf(constant.MakeFromLiteral("\"ssh-mldsa-87-cert-v01@golang.org\"", token.STRING, 0)),
		"CertAlgoRSASHA256v01":             reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-256-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoRSASHA512v01":             reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-512-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoRSAv01":                   reflect.ValueOf(constant.MakeFromLiteral("\"ssh-rsa-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoSKECDSA256v01":            reflect.ValueOf(constant.MakeFromLiteral("\"sk-ecdsa-sha2-nistp256-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertAlgoSKED25519v01":             reflect.ValueOf(constant.MakeFromLiteral("\"sk-ssh-ed25519-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertSigAlgoRSASHA2256v01":         reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-256-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertSigAlgoRSASHA2512v01":         reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-512-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertSigAlgoRSAv01":                reflect.ValueOf(constant.MakeFromLiteral("\"ssh-rsa-cert-v01@openssh.com\"", token.STRING, 0)),
		"CertTimeInfinity":                 reflect.ValueOf(constant.MakeFromLiteral("18446744073709551615", token.INT, 0)),
		"CipherAES128CTR":                  reflect.ValueOf(constant.MakeFromLiteral("\"aes128-ctr\"", token.STRING, 0)),
		"CipherAES128GCM":                  reflect.ValueOf(constant.MakeFromLiteral("\"aes128-gcm@openssh.com\"", token.STRING, 0)),
		"CipherAES192CTR":                  reflect.ValueOf(constant.MakeFromLiteral("\"aes192-ctr\"", token.STRING, 0)),
		"CipherAES256CTR":                  reflect.ValueOf(constant.MakeFromLiteral("\"aes256-ctr\"", token.STRING, 0)),
		"CipherAES256GCM":                  reflect.ValueOf(constant.MakeFromLiteral("\"aes256-gcm@openssh.com\"", token.STRING, 0)),
		"CipherChaCha20Poly1305":           reflect.ValueOf(constant.MakeFromLiteral("\"chacha20-poly1305@openssh.com\"", token.STRING, 0)),
		"ConnectionFailed":                 reflect.ValueOf(ssh.ConnectionFailed),
		"Dial":                             reflect.ValueOf(ssh.Dial),
		"DiscardRequests":                  reflect.ValueOf(ssh.DiscardRequests),
		"ECHO":                             reflect.ValueOf(constant.MakeFromLiteral("53", token.INT, 0)),
		"ECHOCTL":                          reflect.ValueOf(constant.MakeFromLiteral("60", token.INT, 0)),
		"ECHOE":                            reflect.ValueOf(constant.MakeFromLiteral("54", token.INT, 0)),
		"ECHOK":                            reflect.ValueOf(constant.MakeFromLiteral("55", token.INT, 0)),
		"ECHOKE":                           reflect.ValueOf(constant.MakeFromLiteral("61", token.INT, 0)),
		"ECHONL":                           reflect.ValueOf(constant.MakeFromLiteral("56", token.INT, 0)),
		"ErrNoAuth":                        reflect.ValueOf(&ssh.ErrNoAuth).Elem(),
		"FingerprintLegacyMD5":             reflect.ValueOf(ssh.FingerprintLegacyMD5),
		"FingerprintSHA256":                reflect.ValueOf(ssh.FingerprintSHA256),
		"FixedHostKey":                     reflect.ValueOf(ssh.FixedHostKey),
		"GSSAPIWithMICAuthMethod":          reflect.ValueOf(ssh.GSSAPIWithMICAuthMethod),
		"HMACSHA1":                         reflect.ValueOf(constant.MakeFromLiteral("\"hmac-sha1\"", token.STRING, 0)),
		"HMACSHA256":                       reflect.ValueOf(constant.MakeFromLiteral("\"hmac-sha2-256\"", token.STRING, 0)),
		"HMACSHA256ETM":                    reflect.ValueOf(constant.MakeFromLiteral("\"hmac-sha2-256-etm@openssh.com\"", token.STRING, 0)),
		"HMACSHA512":                       reflect.ValueOf(constant.MakeFromLiteral("\"hmac-sha2-512\"", token.STRING, 0)),
		"HMACSHA512ETM":                    reflect.ValueOf(constant.MakeFromLiteral("\"hmac-sha2-512-etm@openssh.com\"", token.STRING, 0)),
		"HostCert":                         reflect.ValueOf(constant.MakeFromLiteral("2", token.INT, 0)),
		"ICANON":                           reflect.ValueOf(constant.MakeFromLiteral("51", token.INT, 0)),
		"ICRNL":                            reflect.ValueOf(constant.MakeFromLiteral("36", token.INT, 0)),
		"IEXTEN":                           reflect.ValueOf(constant.MakeFromLiteral("59", token.INT, 0)),
		"IGNCR":                            reflect.ValueOf(constant.MakeFromLiteral("35", token.INT, 0)),
		"IGNPAR":                           reflect.ValueOf(constant.MakeFromLiteral("30", token.INT, 0)),
		"IMAXBEL":                          reflect.ValueOf(constant.MakeFromLiteral("41", token.INT, 0)),
		"INLCR":                            reflect.ValueOf(constant.MakeFromLiteral("34", token.INT, 0)),
		"INPCK":                            reflect.ValueOf(constant.MakeFromLiteral("32", token.INT, 0)),
		"ISIG":                             reflect.ValueOf(constant.MakeFromLiteral("50", token.INT, 0)),
		"ISTRIP":                           reflect.ValueOf(constant.MakeFromLiteral("33", token.INT, 0)),
		"IUCLC":                            reflect.ValueOf(constant.MakeFromLiteral("37", token.INT, 0)),
		"IUTF8":                            reflect.ValueOf(constant.MakeFromLiteral("42", token.INT, 0)),
		"IXANY":                            reflect.ValueOf(constant.MakeFromLiteral("39", token.INT, 0)),
		"IXOFF":                            reflect.ValueOf(constant.MakeFromLiteral("40", token.INT, 0)),
		"IXON":                             reflect.ValueOf(constant.MakeFromLiteral("38", token.INT, 0)),
		"InsecureAlgorithms":               reflect.ValueOf(ssh.InsecureAlgorithms),
		"InsecureCertAlgoDSAv01":           reflect.ValueOf(constant.MakeFromLiteral("\"ssh-dss-cert-v01@openssh.com\"", token.STRING, 0)),
		"InsecureCipherAES128CBC":          reflect.ValueOf(constant.MakeFromLiteral("\"aes128-cbc\"", token.STRING, 0)),
		"InsecureCipherRC4":                reflect.ValueOf(constant.MakeFromLiteral("\"arcfour\"", token.STRING, 0)),
		"InsecureCipherRC4128":             reflect.ValueOf(constant.MakeFromLiteral("\"arcfour128\"", token.STRING, 0)),
		"InsecureCipherRC4256":             reflect.ValueOf(constant.MakeFromLiteral("\"arcfour256\"", token.STRING, 0)),
		"InsecureCipherTripleDESCBC":       reflect.ValueOf(constant.MakeFromLiteral("\"3des-cbc\"", token.STRING, 0)),
		"InsecureHMACSHA196":               reflect.ValueOf(constant.MakeFromLiteral("\"hmac-sha1-96\"", token.STRING, 0)),
		"InsecureIgnoreHostKey":            reflect.ValueOf(ssh.InsecureIgnoreHostKey),
		"InsecureKeyAlgoDSA":               reflect.ValueOf(constant.MakeFromLiteral("\"ssh-dss\"", token.STRING, 0)),
		"InsecureKeyExchangeDH14SHA1":      reflect.ValueOf(constant.MakeFromLiteral("\"diffie-hellman-group14-sha1\"", token.STRING, 0)),
		"InsecureKeyExchangeDH1SHA1":       reflect.ValueOf(constant.MakeFromLiteral("\"diffie-hellman-group1-sha1\"", token.STRING, 0)),
		"InsecureKeyExchangeDHGEXSHA1":     reflect.ValueOf(constant.MakeFromLiteral("\"diffie-hellman-group-exchange-sha1\"", token.STRING, 0)),
		"KeyAlgoDSA":                       reflect.ValueOf(constant.MakeFromLiteral("\"ssh-dss\"", token.STRING, 0)),
		"KeyAlgoECDSA256":                  reflect.ValueOf(constant.MakeFromLiteral("\"ecdsa-sha2-nistp256\"", token.STRING, 0)),
		"KeyAlgoECDSA384":                  reflect.ValueOf(constant.MakeFromLiteral("\"ecdsa-sha2-nistp384\"", token.STRING, 0)),
		"KeyAlgoECDSA521":                  reflect.ValueOf(constant.MakeFromLiteral("\"ecdsa-sha2-nistp521\"", token.STRING, 0)),
		"KeyAlgoED25519":                   reflect.ValueOf(constant.MakeFromLiteral("\"ssh-ed25519\"", token.STRING, 0)),
		"KeyAlgoMLDSA44":                   reflect.ValueOf(constant.MakeFromLiteral("\"ssh-mldsa-44\"", token.STRING, 0)),
		"KeyAlgoMLDSA65":                   reflect.ValueOf(constant.MakeFromLiteral("\"ssh-mldsa-65\"", token.STRING, 0)),
		"KeyAlgoMLDSA87":                   reflect.ValueOf(constant.MakeFromLiteral("\"ssh-mldsa-87\"", token.STRING, 0)),
		"KeyAlgoRSA":                       reflect.ValueOf(constant.MakeFromLiteral("\"ssh-rsa\"", token.STRING, 0)),
		"KeyAlgoRSASHA256":                 reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-256\"", token.STRING, 0)),
		"KeyAlgoRSASHA512":                 reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-512\"", token.STRING, 0)),
		"KeyAlgoSKECDSA256":                reflect.ValueOf(constant.MakeFromLiteral("\"sk-ecdsa-sha2-nistp256@openssh.com\"", token.STRING, 0)),
		"KeyAlgoSKED25519":                 reflect.ValueOf(constant.MakeFromLiteral("\"sk-ssh-ed25519@openssh.com\"", token.STRING, 0)),
		"KeyExchangeCurve25519":            reflect.ValueOf(constant.MakeFromLiteral("\"curve25519-sha256\"", token.STRING, 0)),
		"KeyExchangeDH14SHA256":            reflect.ValueOf(constant.MakeFromLiteral("\"diffie-hellman-group14-sha256\"", token.STRING, 0)),
		"KeyExchangeDH16SHA512":            reflect.ValueOf(constant.MakeFromLiteral("\"diffie-hellman-group16-sha512\"", token.STRING, 0)),
		"KeyExchangeDHGEXSHA256":           reflect.ValueOf(constant.MakeFromLiteral("\"diffie-hellman-group-exchange-sha256\"", token.STRING, 0)),
		"KeyExchangeECDHP256":              reflect.ValueOf(constant.MakeFromLiteral("\"ecdh-sha2-nistp256\"", token.STRING, 0)),
		"KeyExchangeECDHP384":              reflect.ValueOf(constant.MakeFromLiteral("\"ecdh-sha2-nistp384\"", token.STRING, 0)),
		"KeyExchangeECDHP521":              reflect.ValueOf(constant.MakeFromLiteral("\"ecdh-sha2-nistp521\"", token.STRING, 0)),
		"KeyExchangeMLKEM768X25519":        reflect.ValueOf(constant.MakeFromLiteral("\"mlkem768x25519-sha256\"", token.STRING, 0)),
		"KeyboardInteractive":              reflect.ValueOf(ssh.KeyboardInteractive),
		"Marshal":                          reflect.ValueOf(ssh.Marshal),
		"MarshalAuthorizedKey":             reflect.ValueOf(ssh.MarshalAuthorizedKey),
		"MarshalPrivateKey":                reflect.ValueOf(ssh.MarshalPrivateKey),
		"MarshalPrivateKeyWithPassphrase":  reflect.ValueOf(ssh.MarshalPrivateKeyWithPassphrase),
		"NOFLSH":                           reflect.ValueOf(constant.MakeFromLiteral("57", token.INT, 0)),
		"NewCertSigner":                    reflect.ValueOf(ssh.NewCertSigner),
		"NewClient":                        reflect.ValueOf(ssh.NewClient),
		"NewClientConn":                    reflect.ValueOf(ssh.NewClientConn),
		"NewControlClientConn":             reflect.ValueOf(ssh.NewControlClientConn),
		"NewPublicKey":                     reflect.ValueOf(ssh.NewPublicKey),
		"NewServerConn":                    reflect.ValueOf(ssh.NewServerConn),
		"NewSignerFromKey":                 reflect.ValueOf(ssh.NewSignerFromKey),
		"NewSignerFromSigner":              reflect.ValueOf(ssh.NewSignerFromSigner),
		"NewSignerWithAlgorithms":          reflect.ValueOf(ssh.NewSignerWithAlgorithms),
		"OCRNL":                            reflect.ValueOf(constant.MakeFromLiteral("73", token.INT, 0)),
		"OLCUC":                            reflect.ValueOf(constant.MakeFromLiteral("71", token.INT, 0)),
		"ONLCR":                            reflect.ValueOf(constant.MakeFromLiteral("72", token.INT, 0)),
		"ONLRET":                           reflect.ValueOf(constant.MakeFromLiteral("75", token.INT, 0)),
		"ONOCR":                            reflect.ValueOf(constant.MakeFromLiteral("74", token.INT, 0)),
		"OPOST":                            reflect.ValueOf(constant.MakeFromLiteral("70", token.INT, 0)),
		"PARENB":                           reflect.ValueOf(constant.MakeFromLiteral("92", token.INT, 0)),
		"PARMRK":                           reflect.ValueOf(constant.MakeFromLiteral("31", token.INT, 0)),
		"PARODD":                           reflect.ValueOf(constant.MakeFromLiteral("93", token.INT, 0)),
		"PENDIN":                           reflect.ValueOf(constant.MakeFromLiteral("62", token.INT, 0)),
		"ParseAuthorizedKey":               reflect.ValueOf(ssh.ParseAuthorizedKey),
		"ParseDSAPrivateKey":               reflect.ValueOf(ssh.ParseDSAPrivateKey),
		"ParseKnownHosts":                  reflect.ValueOf(ssh.ParseKnownHosts),
		"ParsePrivateKey":                  reflect.ValueOf(ssh.ParsePrivateKey),
		"ParsePrivateKeyWithPassphrase":    reflect.ValueOf(ssh.ParsePrivateKeyWithPassphrase),
		"ParsePublicKey":                   reflect.ValueOf(ssh.ParsePublicKey),
		"ParseRawPrivateKey":               reflect.ValueOf(ssh.ParseRawPrivateKey),
		"ParseRawPrivateKeyWithPassphrase": reflect.ValueOf(ssh.ParseRawPrivateKeyWithPassphrase),
		"Password":                         reflect.ValueOf(ssh.Password),
		"PasswordCallback":                 reflect.ValueOf(ssh.PasswordCallback),
		"Prohibited":                       reflect.ValueOf(ssh.Prohibited),
		"PublicKeys":                       reflect.ValueOf(ssh.PublicKeys),
		"PublicKeysCallback":               reflect.ValueOf(ssh.PublicKeysCallback),
		"ResourceShortage":                 reflect.ValueOf(ssh.ResourceShortage),
		"RetryableAuthMethod":              reflect.ValueOf(ssh.RetryableAuthMethod),
		"SIGABRT":                          reflect.ValueOf(ssh.SIGABRT),
		"SIGALRM":                          reflect.ValueOf(ssh.SIGALRM),
		"SIGFPE":                           reflect.ValueOf(ssh.SIGFPE),
		"SIGHUP":                           reflect.ValueOf(ssh.SIGHUP),
		"SIGILL":                           reflect.ValueOf(ssh.SIGILL),
		"SIGINT":                           reflect.ValueOf(ssh.SIGINT),
		"SIGKILL":                          reflect.ValueOf(ssh.SIGKILL),
		"SIGPIPE":                          reflect.ValueOf(ssh.SIGPIPE),
		"SIGQUIT":                          reflect.ValueOf(ssh.SIGQUIT),
		"SIGSEGV":                          reflect.ValueOf(ssh.SIGSEGV),
		"SIGTERM":                          reflect.ValueOf(ssh.SIGTERM),
		"SIGUSR1":                          reflect.ValueOf(ssh.SIGUSR1),
		"SIGUSR2":                          reflect.ValueOf(ssh.SIGUSR2),
		"SigAlgoRSA":                       reflect.ValueOf(constant.MakeFromLiteral("\"ssh-rsa\"", token.STRING, 0)),
		"SigAlgoRSASHA2256":                reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-256\"", token.STRING, 0)),
		"SigAlgoRSASHA2512":                reflect.ValueOf(constant.MakeFromLiteral("\"rsa-sha2-512\"", token.STRING, 0)),
		"SupportedAlgorithms":              reflect.ValueOf(ssh.SupportedAlgorithms),
		"TOSTOP":                           reflect.ValueOf(constant.MakeFromLiteral("58", token.INT, 0)),
		"TTY_OP_ISPEED":                    reflect.ValueOf(constant.MakeFromLiteral("128", token.INT, 0)),
		"TTY_OP_OSPEED":                    reflect.ValueOf(constant.MakeFromLiteral("129", token.INT, 0)),
		"UnknownChannelType":               reflect.ValueOf(ssh.UnknownChannelType),
		"Unmarshal":                        reflect.ValueOf(ssh.Unmarshal),
		"UserCert":                         reflect.ValueOf(constant.MakeFromLiteral("1", token.INT, 0)),
		"VDISCARD":                         reflect.ValueOf(constant.MakeFromLiteral("18", token.INT, 0)),
		"VDSUSP":                           reflect.ValueOf(constant.MakeFromLiteral("11", token.INT, 0)),
		"VEOF":                             reflect.ValueOf(constant.MakeFromLiteral("5", token.INT, 0)),
		"VEOL":                             reflect.ValueOf(constant.MakeFromLiteral("6", token.INT, 0)),
		"VEOL2":                            reflect.ValueOf(constant.MakeFromLiteral("7", token.INT, 0)),
		"VERASE":                           reflect.ValueOf(constant.MakeFromLiteral("3", token.INT, 0)),
		"VFLUSH":                           reflect.ValueOf(constant.MakeFromLiteral("15", token.INT, 0)),
		"VINTR":                            reflect.ValueOf(constant.MakeFromLiteral("1", token.INT, 0)),
		"VKILL":                            reflect.ValueOf(constant.MakeFromLiteral("4", token.INT, 0)),
		"VLNEXT":                           reflect.ValueOf(constant.MakeFromLiteral("14", token.INT, 0)),
		"VQUIT":                            reflect.ValueOf(constant.MakeFromLiteral("2", token.INT, 0)),
		"VREPRINT":                         reflect.ValueOf(constant.MakeFromLiteral("12", token.INT, 0)),
		"VSTART":                           reflect.ValueOf(constant.MakeFromLiteral("8", token.INT, 0)),
		"VSTATUS":                          reflect.ValueOf(constant.MakeFromLiteral("17", token.INT, 0)),
		"VSTOP":                            reflect.ValueOf(constant.MakeFromLiteral("9", token.INT, 0)),
		"VSUSP":                            reflect.ValueOf(constant.MakeFromLiteral("10", token.INT, 0)),
		"VSWTCH":                           reflect.ValueOf(constant.MakeFromLiteral("16", token.INT, 0)),
		"VWERASE":                          reflect.ValueOf(constant.MakeFromLiteral("13", token.INT, 0)),
		"XCASE":                            reflect.ValueOf(constant.MakeFromLiteral("52", token.INT, 0)),

		// type definitions
		"AlgorithmNegotiationError":    reflect.ValueOf((*ssh.AlgorithmNegotiationError)(nil)),
		"AlgorithmSigner":              reflect.ValueOf((*ssh.AlgorithmSigner)(nil)),
		"Algorithms":                   reflect.ValueOf((*ssh.Algorithms)(nil)),
		"AlgorithmsConnMetadata":       reflect.ValueOf((*ssh.AlgorithmsConnMetadata)(nil)),
		"AuthMethod":                   reflect.ValueOf((*ssh.AuthMethod)(nil)),
		"BannerCallback":               reflect.ValueOf((*ssh.BannerCallback)(nil)),
		"BannerError":                  reflect.ValueOf((*ssh.BannerError)(nil)),
		"CertChecker":                  reflect.ValueOf((*ssh.CertChecker)(nil)),
		"Certificate":                  reflect.ValueOf((*ssh.Certificate)(nil)),
		"Channel":                      reflect.ValueOf((*ssh.Channel)(nil)),
		"Client":                       reflect.ValueOf((*ssh.Client)(nil)),
		"ClientAuthCallback":           reflect.ValueOf((*ssh.ClientAuthCallback)(nil)),
		"ClientAuthContext":            reflect.ValueOf((*ssh.ClientAuthContext)(nil)),
		"ClientConfig":                 reflect.ValueOf((*ssh.ClientConfig)(nil)),
		"Config":                       reflect.ValueOf((*ssh.Config)(nil)),
		"Conn":                         reflect.ValueOf((*ssh.Conn)(nil)),
		"ConnMetadata":                 reflect.ValueOf((*ssh.ConnMetadata)(nil)),
		"CryptoPublicKey":              reflect.ValueOf((*ssh.CryptoPublicKey)(nil)),
		"DirectionAlgorithms":          reflect.ValueOf((*ssh.DirectionAlgorithms)(nil)),
		"ExitError":                    reflect.ValueOf((*ssh.ExitError)(nil)),
		"ExitMissingError":             reflect.ValueOf((*ssh.ExitMissingError)(nil)),
		"GSSAPIClient":                 reflect.ValueOf((*ssh.GSSAPIClient)(nil)),
		"GSSAPIServer":                 reflect.ValueOf((*ssh.GSSAPIServer)(nil)),
		"GSSAPIWithMICConfig":          reflect.ValueOf((*ssh.GSSAPIWithMICConfig)(nil)),
		"HostKeyCallback":              reflect.ValueOf((*ssh.HostKeyCallback)(nil)),
		"KeyboardInteractiveChallenge": reflect.ValueOf((*ssh.KeyboardInteractiveChallenge)(nil)),
		"MultiAlgorithmSigner":         reflect.ValueOf((*ssh.MultiAlgorithmSigner)(nil)),
		"NegotiatedAlgorithms":         reflect.ValueOf((*ssh.NegotiatedAlgorithms)(nil)),
		"NewChannel":                   reflect.ValueOf((*ssh.NewChannel)(nil)),
		"OpenChannelError":             reflect.ValueOf((*ssh.OpenChannelError)(nil)),
		"PartialSuccessError":          reflect.ValueOf((*ssh.PartialSuccessError)(nil)),
		"PassphraseMissingError":       reflect.ValueOf((*ssh.PassphraseMissingError)(nil)),
		"Permissions":                  reflect.ValueOf((*ssh.Permissions)(nil)),
		"PublicKey":                    reflect.ValueOf((*ssh.PublicKey)(nil)),
		"RejectionReason":              reflect.ValueOf((*ssh.RejectionReason)(nil)),
		"Request":                      reflect.ValueOf((*ssh.Request)(nil)),
		"ServerAuthCallbacks":          reflect.ValueOf((*ssh.ServerAuthCallbacks)(nil)),
		"ServerAuthError":              reflect.ValueOf((*ssh.ServerAuthError)(nil)),
		"ServerConfig":                 reflect.ValueOf((*ssh.ServerConfig)(nil)),
		"ServerConn":                   reflect.ValueOf((*ssh.ServerConn)(nil)),
		"ServerPreAuthConn":            reflect.ValueOf((*ssh.ServerPreAuthConn)(nil)),
		"Session":                      reflect.ValueOf((*ssh.Session)(nil)),
		"Signal":                       reflect.ValueOf((*ssh.Signal)(nil)),
		"Signature":                    reflect.ValueOf((*ssh.Signature)(nil)),
		"Signer":                       reflect.ValueOf((*ssh.Signer)(nil)),
		"TerminalModes":                reflect.ValueOf((*ssh.TerminalModes)(nil)),
		"Waitmsg":                      reflect.ValueOf((*ssh.Waitmsg)(nil)),

		// interface wrapper definitions
		"_AlgorithmSigner":        reflect.ValueOf((*_golang_org_x_crypto_ssh_AlgorithmSigner)(nil)),
		"_AlgorithmsConnMetadata": reflect.ValueOf((*_golang_org_x_crypto_ssh_AlgorithmsConnMetadata)(nil)),
		"_AuthMethod":             reflect.ValueOf((*_golang_org_x_crypto_ssh_AuthMethod)(nil)),
		"_Channel":                reflect.ValueOf((*_golang_org_x_crypto_ssh_Channel)(nil)),
		"_Conn":                   reflect.ValueOf((*_golang_org_x_crypto_ssh_Conn)(nil)),
		"_ConnMetadata":           reflect.ValueOf((*_golang_org_x_crypto_ssh_ConnMetadata)(nil)),
		"_CryptoPublicKey":        reflect.ValueOf((*_golang_org_x_crypto_ssh_CryptoPublicKey)(nil)),
		"_GSSAPIClient":           reflect.ValueOf((*_golang_org_x_crypto_ssh_GSSAPIClient)(nil)),
		"_GSSAPIServer":           reflect.ValueOf((*_golang_org_x_crypto_ssh_GSSAPIServer)(nil)),
		"_MultiAlgorithmSigner":   reflect.ValueOf((*_golang_org_x_crypto_ssh_MultiAlgorithmSigner)(nil)),
		"_NewChannel":             reflect.ValueOf((*_golang_org_x_crypto_ssh_NewChannel)(nil)),
		"_PublicKey":              reflect.ValueOf((*_golang_org_x_crypto_ssh_PublicKey)(nil)),
		"_ServerPreAuthConn":      reflect.ValueOf((*_golang_org_x_crypto_ssh_ServerPreAuthConn)(nil)),
		"_Signer":                 reflect.ValueOf((*_golang_org_x_crypto_ssh_Signer)(nil)),
	},
}

// _golang_org_x_crypto_ssh_AlgorithmSigner is an interface wrapper for AlgorithmSigner type
type _golang_org_x_crypto_ssh_AlgorithmSigner struct {
	IValue             interface{}
	WPublicKey         func() ssh.PublicKey
	WSign              func(rand io.Reader, data []byte) (*ssh.Signature, error)
	WSignWithAlgorithm func(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error)
}

func (W _golang_org_x_crypto_ssh_AlgorithmSigner) PublicKey() ssh.PublicKey { return W.WPublicKey() }
func (W _golang_org_x_crypto_ssh_AlgorithmSigner) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	return W.WSign(rand, data)
}
func (W _golang_org_x_crypto_ssh_AlgorithmSigner) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	return W.WSignWithAlgorithm(rand, data, algorithm)
}

// _golang_org_x_crypto_ssh_AlgorithmsConnMetadata is an interface wrapper for AlgorithmsConnMetadata type
type _golang_org_x_crypto_ssh_AlgorithmsConnMetadata struct {
	IValue         interface{}
	WAlgorithms    func() ssh.NegotiatedAlgorithms
	WClientVersion func() []byte
	WLocalAddr     func() net.Addr
	WRemoteAddr    func() net.Addr
	WServerVersion func() []byte
	WSessionID     func() []byte
	WUser          func() string
}

func (W _golang_org_x_crypto_ssh_AlgorithmsConnMetadata) Algorithms() ssh.NegotiatedAlgorithms {
	return W.WAlgorithms()
}
func (W _golang_org_x_crypto_ssh_AlgorithmsConnMetadata) ClientVersion() []byte {
	return W.WClientVersion()
}
func (W _golang_org_x_crypto_ssh_AlgorithmsConnMetadata) LocalAddr() net.Addr { return W.WLocalAddr() }
func (W _golang_org_x_crypto_ssh_AlgorithmsConnMetadata) RemoteAddr() net.Addr {
	return W.WRemoteAddr()
}
func (W _golang_org_x_crypto_ssh_AlgorithmsConnMetadata) ServerVersion() []byte {
	return W.WServerVersion()
}
func (W _golang_org_x_crypto_ssh_AlgorithmsConnMetadata) SessionID() []byte { return W.WSessionID() }
func (W _golang_org_x_crypto_ssh_AlgorithmsConnMetadata) User() string      { return W.WUser() }

// _golang_org_x_crypto_ssh_AuthMethod is an interface wrapper for AuthMethod type
type _golang_org_x_crypto_ssh_AuthMethod struct {
	IValue interface{}
}

// _golang_org_x_crypto_ssh_Channel is an interface wrapper for Channel type
type _golang_org_x_crypto_ssh_Channel struct {
	IValue       interface{}
	WClose       func() error
	WCloseWrite  func() error
	WRead        func(data []byte) (int, error)
	WSendRequest func(name string, wantReply bool, payload []byte) (bool, error)
	WStderr      func() io.ReadWriter
	WWrite       func(data []byte) (int, error)
}

func (W _golang_org_x_crypto_ssh_Channel) Close() error                  { return W.WClose() }
func (W _golang_org_x_crypto_ssh_Channel) CloseWrite() error             { return W.WCloseWrite() }
func (W _golang_org_x_crypto_ssh_Channel) Read(data []byte) (int, error) { return W.WRead(data) }
func (W _golang_org_x_crypto_ssh_Channel) SendRequest(name string, wantReply bool, payload []byte) (bool, error) {
	return W.WSendRequest(name, wantReply, payload)
}
func (W _golang_org_x_crypto_ssh_Channel) Stderr() io.ReadWriter          { return W.WStderr() }
func (W _golang_org_x_crypto_ssh_Channel) Write(data []byte) (int, error) { return W.WWrite(data) }

// _golang_org_x_crypto_ssh_Conn is an interface wrapper for Conn type
type _golang_org_x_crypto_ssh_Conn struct {
	IValue         interface{}
	WClientVersion func() []byte
	WClose         func() error
	WLocalAddr     func() net.Addr
	WOpenChannel   func(name string, data []byte) (ssh.Channel, <-chan *ssh.Request, error)
	WRemoteAddr    func() net.Addr
	WSendRequest   func(name string, wantReply bool, payload []byte) (bool, []byte, error)
	WServerVersion func() []byte
	WSessionID     func() []byte
	WUser          func() string
	WWait          func() error
}

func (W _golang_org_x_crypto_ssh_Conn) ClientVersion() []byte { return W.WClientVersion() }
func (W _golang_org_x_crypto_ssh_Conn) Close() error          { return W.WClose() }
func (W _golang_org_x_crypto_ssh_Conn) LocalAddr() net.Addr   { return W.WLocalAddr() }
func (W _golang_org_x_crypto_ssh_Conn) OpenChannel(name string, data []byte) (ssh.Channel, <-chan *ssh.Request, error) {
	return W.WOpenChannel(name, data)
}
func (W _golang_org_x_crypto_ssh_Conn) RemoteAddr() net.Addr { return W.WRemoteAddr() }
func (W _golang_org_x_crypto_ssh_Conn) SendRequest(name string, wantReply bool, payload []byte) (bool, []byte, error) {
	return W.WSendRequest(name, wantReply, payload)
}
func (W _golang_org_x_crypto_ssh_Conn) ServerVersion() []byte { return W.WServerVersion() }
func (W _golang_org_x_crypto_ssh_Conn) SessionID() []byte     { return W.WSessionID() }
func (W _golang_org_x_crypto_ssh_Conn) User() string          { return W.WUser() }
func (W _golang_org_x_crypto_ssh_Conn) Wait() error           { return W.WWait() }

// _golang_org_x_crypto_ssh_ConnMetadata is an interface wrapper for ConnMetadata type
type _golang_org_x_crypto_ssh_ConnMetadata struct {
	IValue         interface{}
	WClientVersion func() []byte
	WLocalAddr     func() net.Addr
	WRemoteAddr    func() net.Addr
	WServerVersion func() []byte
	WSessionID     func() []byte
	WUser          func() string
}

func (W _golang_org_x_crypto_ssh_ConnMetadata) ClientVersion() []byte { return W.WClientVersion() }
func (W _golang_org_x_crypto_ssh_ConnMetadata) LocalAddr() net.Addr   { return W.WLocalAddr() }
func (W _golang_org_x_crypto_ssh_ConnMetadata) RemoteAddr() net.Addr  { return W.WRemoteAddr() }
func (W _golang_org_x_crypto_ssh_ConnMetadata) ServerVersion() []byte { return W.WServerVersion() }
func (W _golang_org_x_crypto_ssh_ConnMetadata) SessionID() []byte     { return W.WSessionID() }
func (W _golang_org_x_crypto_ssh_ConnMetadata) User() string          { return W.WUser() }

// _golang_org_x_crypto_ssh_CryptoPublicKey is an interface wrapper for CryptoPublicKey type
type _golang_org_x_crypto_ssh_CryptoPublicKey struct {
	IValue           interface{}
	WCryptoPublicKey func() crypto.PublicKey
}

func (W _golang_org_x_crypto_ssh_CryptoPublicKey) CryptoPublicKey() crypto.PublicKey {
	return W.WCryptoPublicKey()
}

// _golang_org_x_crypto_ssh_GSSAPIClient is an interface wrapper for GSSAPIClient type
type _golang_org_x_crypto_ssh_GSSAPIClient struct {
	IValue            interface{}
	WDeleteSecContext func() error
	WGetMIC           func(micFiled []byte) ([]byte, error)
	WInitSecContext   func(target string, token []byte, isGSSDelegCreds bool) (outputToken []byte, needContinue bool, err error)
}

func (W _golang_org_x_crypto_ssh_GSSAPIClient) DeleteSecContext() error { return W.WDeleteSecContext() }
func (W _golang_org_x_crypto_ssh_GSSAPIClient) GetMIC(micFiled []byte) ([]byte, error) {
	return W.WGetMIC(micFiled)
}
func (W _golang_org_x_crypto_ssh_GSSAPIClient) InitSecContext(target string, token []byte, isGSSDelegCreds bool) (outputToken []byte, needContinue bool, err error) {
	return W.WInitSecContext(target, token, isGSSDelegCreds)
}

// _golang_org_x_crypto_ssh_GSSAPIServer is an interface wrapper for GSSAPIServer type
type _golang_org_x_crypto_ssh_GSSAPIServer struct {
	IValue            interface{}
	WAcceptSecContext func(token []byte) (outputToken []byte, srcName string, needContinue bool, err error)
	WDeleteSecContext func() error
	WVerifyMIC        func(micField []byte, micToken []byte) error
}

func (W _golang_org_x_crypto_ssh_GSSAPIServer) AcceptSecContext(token []byte) (outputToken []byte, srcName string, needContinue bool, err error) {
	return W.WAcceptSecContext(token)
}
func (W _golang_org_x_crypto_ssh_GSSAPIServer) DeleteSecContext() error { return W.WDeleteSecContext() }
func (W _golang_org_x_crypto_ssh_GSSAPIServer) VerifyMIC(micField []byte, micToken []byte) error {
	return W.WVerifyMIC(micField, micToken)
}

// _golang_org_x_crypto_ssh_MultiAlgorithmSigner is an interface wrapper for MultiAlgorithmSigner type
type _golang_org_x_crypto_ssh_MultiAlgorithmSigner struct {
	IValue             interface{}
	WAlgorithms        func() []string
	WPublicKey         func() ssh.PublicKey
	WSign              func(rand io.Reader, data []byte) (*ssh.Signature, error)
	WSignWithAlgorithm func(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error)
}

func (W _golang_org_x_crypto_ssh_MultiAlgorithmSigner) Algorithms() []string { return W.WAlgorithms() }
func (W _golang_org_x_crypto_ssh_MultiAlgorithmSigner) PublicKey() ssh.PublicKey {
	return W.WPublicKey()
}
func (W _golang_org_x_crypto_ssh_MultiAlgorithmSigner) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	return W.WSign(rand, data)
}
func (W _golang_org_x_crypto_ssh_MultiAlgorithmSigner) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	return W.WSignWithAlgorithm(rand, data, algorithm)
}

// _golang_org_x_crypto_ssh_NewChannel is an interface wrapper for NewChannel type
type _golang_org_x_crypto_ssh_NewChannel struct {
	IValue       interface{}
	WAccept      func() (ssh.Channel, <-chan *ssh.Request, error)
	WChannelType func() string
	WExtraData   func() []byte
	WReject      func(reason ssh.RejectionReason, message string) error
}

func (W _golang_org_x_crypto_ssh_NewChannel) Accept() (ssh.Channel, <-chan *ssh.Request, error) {
	return W.WAccept()
}
func (W _golang_org_x_crypto_ssh_NewChannel) ChannelType() string { return W.WChannelType() }
func (W _golang_org_x_crypto_ssh_NewChannel) ExtraData() []byte   { return W.WExtraData() }
func (W _golang_org_x_crypto_ssh_NewChannel) Reject(reason ssh.RejectionReason, message string) error {
	return W.WReject(reason, message)
}

// _golang_org_x_crypto_ssh_PublicKey is an interface wrapper for PublicKey type
type _golang_org_x_crypto_ssh_PublicKey struct {
	IValue   interface{}
	WMarshal func() []byte
	WType    func() string
	WVerify  func(data []byte, sig *ssh.Signature) error
}

func (W _golang_org_x_crypto_ssh_PublicKey) Marshal() []byte { return W.WMarshal() }
func (W _golang_org_x_crypto_ssh_PublicKey) Type() string    { return W.WType() }
func (W _golang_org_x_crypto_ssh_PublicKey) Verify(data []byte, sig *ssh.Signature) error {
	return W.WVerify(data, sig)
}

// _golang_org_x_crypto_ssh_ServerPreAuthConn is an interface wrapper for ServerPreAuthConn type
type _golang_org_x_crypto_ssh_ServerPreAuthConn struct {
	IValue          interface{}
	WClientVersion  func() []byte
	WLocalAddr      func() net.Addr
	WRemoteAddr     func() net.Addr
	WSendAuthBanner func(a0 string) error
	WServerVersion  func() []byte
	WSessionID      func() []byte
	WUser           func() string
}

func (W _golang_org_x_crypto_ssh_ServerPreAuthConn) ClientVersion() []byte { return W.WClientVersion() }
func (W _golang_org_x_crypto_ssh_ServerPreAuthConn) LocalAddr() net.Addr   { return W.WLocalAddr() }
func (W _golang_org_x_crypto_ssh_ServerPreAuthConn) RemoteAddr() net.Addr  { return W.WRemoteAddr() }
func (W _golang_org_x_crypto_ssh_ServerPreAuthConn) SendAuthBanner(a0 string) error {
	return W.WSendAuthBanner(a0)
}
func (W _golang_org_x_crypto_ssh_ServerPreAuthConn) ServerVersion() []byte { return W.WServerVersion() }
func (W _golang_org_x_crypto_ssh_ServerPreAuthConn) SessionID() []byte     { return W.WSessionID() }
func (W _golang_org_x_crypto_ssh_ServerPreAuthConn) User() string          { return W.WUser() }

// _golang_org_x_crypto_ssh_Signer is an interface wrapper for Signer type
type _golang_org_x_crypto_ssh_Signer struct {
	IValue     interface{}
	WPublicKey func() ssh.PublicKey
	WSign      func(rand io.Reader, data []byte) (*ssh.Signature, error)
}

func (W _golang_org_x_crypto_ssh_Signer) PublicKey() ssh.PublicKey { return W.WPublicKey() }
func (W _golang_org_x_crypto_ssh_Signer) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	return W.WSign(rand, data)
}
