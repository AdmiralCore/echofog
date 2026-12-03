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
