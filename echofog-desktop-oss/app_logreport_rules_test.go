package main

import (
	"strings"
	"testing"
)

// One case per rule of scrubReport. Each line is written so that no other rule would take its secret away: dropping a
// rule must turn its case red. Every name here is made up.
func TestDevReportScrubRules(t *testing.T) {
	cases := []struct {
		rule    string
		in      string
		secrets []string
	}{
		{"invitation link", "open echofog://join?x=Zz1q now", []string{"Zz1q"}},
		{"parameters", "msg=a token=q1w2 b invite=zz9y secret=k3j4 card=c4v5", []string{"q1w2", "zz9y", "k3j4", "c4v5"}},
		{"page fragment", "see https://echofog.xyz/join#Fr4g", []string{"Fr4g"}},
		{"host in a URL", "see https://home.example.net/path", []string{"home.example.net"}},
		{"host and port", "peer relay2.example.net:8443 gone", []string{"relay2.example.net"}},
		{"lookup", "lookup nas.example.net: no such host", []string{"nas.example.net"}},
		{"user folder", `path=C:\Users\zed\x`, []string{`\zed\`}},
		{"profile folder", `dir=D:\data\profiles\work\db`, []string{`\work\`}},
		{"long base64", "blob AbCdEfGhIjKlMnOpQrStUvWxYz0123456789AbCdEfGh end", []string{"QrStUvWx"}},
		{"e-mail", "to=jane.roe@example.org", []string{"jane.roe", "@example.org"}},
		{"e-mail link", "click mailto:jane.roe@example.org", []string{"jane.roe"}},
		{"e-mail in a sentence", "auth failed for jane.roe@mail.example.net", []string{"jane.roe", "mail.example.net"}},
		{"host value", "dial host=home.jane-roe.example.net", []string{"jane-roe"}},
		{"quoted host value", `sni="home.jane-roe.example.net"`, []string{"jane-roe"}},
		{"dns4 address", "/dns4/home.jane-roe.example.net/tcp/443", []string{"jane-roe"}},
		{"dns6 address", "/dns6/six.example.net/udp/1", []string{"six.example.net"}},
		{"dnsaddr", "/dnsaddr/boot.example.org", []string{"boot.example.org"}},
		{"name in an address", "addr=box.example.net up", []string{"box.example.net"}},
		{"name after dial", "dial udp4 cam.example.net: refused", []string{"cam.example.net"}},
		{"password in JSON", `{"password":"hunter2x"}`, []string{"hunter2x"}},
		{"password in a sentence", "password: hunter3x", []string{"hunter3x"}},
		{"passphrase", `passphrase="two words"`, []string{"two words"}},
		{"quoted mnemonic", `mnemonic="alpha beta gamma"`, []string{"alpha", "gamma"}},
		{"bare mnemonic", "mnemonic: delta epsilon zeta", []string{"delta", "zeta"}},
	}
	for _, c := range cases {
		got := scrubReport(c.in + "\n")
		for _, s := range c.secrets {
			if strings.Contains(got, s) {
				t.Errorf("%s: %q still in %q", c.rule, s, got)
			}
		}
	}
}

func TestDevReportScrubSaysWhatWasHidden(t *testing.T) {
	if got := scrubReport("password: hunter3x"); got != "password: <скрыто>" {
		t.Errorf("%q", got)
	}
}

// The project's own public names, places in the code and module versions are what a developer needs.
func TestDevReportScrubKeepsWhatIsPublic(t *testing.T) {
	for _, s := range []string{
		"see https://echofog.xyz/docs",
		"peer boot.echofog.xyz:443 gone",
		"host=api.echofog.xyz",
		"/dns4/seed.echofog.xyz/tcp/443",
		"github.com/wailsapp/wails/v2@v2.11.0/internal/app.go:12",
		"golang.org/toolchain@v0.0.1-go1.27.3.windows-amd64/src/runtime/panic.go:859",
		"echofog-core/internal/v2/node/dial.go:239 session=1",
		"addr=main.go up",
	} {
		if got := scrubReport(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

// The leaks the second acceptance of the report listed. Every secret is made up.
func TestDevReportScrubRulesUnusualWriting(t *testing.T) {
	// 64 bytes of standard base64: the slashes leave no piece long enough for the rule of long blobs.
	long := strings.Repeat("Ab3/dEf6hIj9lMn2pQr5tUv8xYz1/", 3)[:86]
	cases := []struct {
		rule    string
		in      string
		secrets []string
	}{
		{"ws URL", "open ws://sock.example.net/path", []string{"sock.example.net"}},
		{"wss URL", "open wss://secure.example.org/path", []string{"secure.example.org"}},
		{"wss fragment", "open wss://echofog.xyz/j#WsFr4g", []string{"WsFr4g"}},
		{"host in JSON", `{"host":"json.example.net"}`, []string{"json.example.net"}},
		{"sni in spaced JSON", `{"sni": "sni.example.org"}`, []string{"sni.example.org"}},
		{"host in escaped JSON", `msg="{\"host\":\"esc.example.net\"}"`, []string{"esc.example.net"}},
		{"address in JSON", `{"addr":"ja.example.net"}`, []string{"ja.example.net"}},
		{"look-alike of the project name", "host=notechofog.xyz", []string{"notechofog"}},
		{"escaped mnemonic", `msg="bad mnemonic=\"alpha beta gamma\" here"`, []string{"alpha", "beta", "gamma"}},
		{"mnemonic in escaped JSON", `msg="{\"mnemonic\":\"delta epsilon\"}"`, []string{"delta", "epsilon"}},
		{"unterminated escaped mnemonic", `msg="mnemonic=\"zeta theta`, []string{"zeta", "theta"}},
		{"escaped password", `msg="password=\"two words\""`, []string{"two", "words"}},
		{"prefixed password", "user_password=hunter4x", []string{"hunter4x"}},
		{"camel case password", "adminPassword: hunter5x", []string{"hunter5x"}},
		{"profile in a sentence", "using profile=jane-roe now", []string{"jane-roe"}},
		{"quoted profile", `profile="jane roe"`, []string{"jane", "roe"}},
		{"profile in JSON", `{"profile":"janeroe2"}`, []string{"janeroe2"}},
		{"padded base64 with slashes", "key " + long + "== end", []string{"dEf6hIj9"}},
		{"padded base64 of little variety", "key " + strings.Repeat("abcdefghij/", 4) + "== end", []string{"cdefgh"}},
		{"bare base64 with slashes", "key " + long + " end", []string{"dEf6hIj9"}},
		{"IPv4 after an underscore", "file peer_198.51.100.9 saved", []string{"198.51.100.9"}},
		{"IPv4 before an underscore", "file 192.0.2.55_log saved", []string{"192.0.2.55"}},
		{"IPv4 between underscores", "file ip_203.0.113.7_x saved", []string{"203.0.113.7"}},
	}
	for _, c := range cases {
		got := scrubReport(c.in + "\n")
		for _, s := range c.secrets {
			if strings.Contains(got, s) {
				t.Errorf("%s: %q still in %q", c.rule, s, got)
			}
		}
	}
}

func TestDevReportScrubKeepsPathsAndWords(t *testing.T) {
	for _, s := range []string{
		"open wss://signal.echofog.xyz/ws",
		`{"host":"api.echofog.xyz"}`,
		"server: starting",
		"profile: not found",
		"read /Library/Application/SupportFiles/EchoFogDesktop/Version2/RuntimeData/CacheStorage/ShaderCache9",
		"at /usr/local/go/src/runtime/internal/atomic/types/and/some/more/folders/below/it/all",
	} {
		if got := scrubReport(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}
