package servernode_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/servernode"
)

// withMail writes mail as the "mail" key of the server.json in dir and returns the file as written.
func withMail(t *testing.T, dir, mail string) []byte {
	t.Helper()
	path := filepath.Join(dir, "server.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := servernode.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	clean, err := json.Marshal(cfg)
	if err == nil {
		err = json.Unmarshal(clean, &m)
	}
	if err != nil {
		t.Fatal(err)
	}
	if mail != "" {
		m["mail"] = json.RawMessage(mail)
	}
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

// server.json "mail": sizes as numbers of bytes or with a suffix; a wrong value stops the start and says which.
func TestTheMailLimitsAreReadFromServerJSON(t *testing.T) {
	dir, _ := profile(t, false)
	base := withMail(t, dir, "")
	with := func(mail string) []byte {
		return []byte(strings.TrimSuffix(strings.TrimSpace(string(base)), "}") + `,"mail":` + mail + "}")
	}
	c, err := servernode.ParseConfig(with(`{"quota_per_recipient":"64KB","quota_per_sender":"1 MiB","max_total":2048}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mail == nil || c.Mail.QuotaPerRecipient != 64<<10 || c.Mail.QuotaPerSender != 1<<20 || c.Mail.MaxTotal != 2048 {
		t.Fatalf("read %+v", c.Mail)
	}
	if c, err = servernode.ParseConfig(with(`{"max_total":"3g"}`)); err != nil || c.Mail.MaxTotal != 3<<30 {
		t.Fatalf("3g: %v, %+v", err, c)
	}
	for _, wrong := range []string{
		`{"max_total":"much"}`, `{"max_total":"-1MB"}`, `{"max_total":-1}`, `{"max_total":"0"}`, `{"max_total":"1.5GB"}`,
		`{"max_total":"9999999999GB"}`, `{"max_total":""}`, `{"max_total":true}`, `{"quota_per_sender":"10XB"}`,
		`{"quota_per_recipient":"10"," keep":1}`,
	} {
		_, err := servernode.ParseConfig(with(wrong))
		if !errors.Is(err, servernode.ErrConfig) {
			t.Errorf("%s: %v, want a configuration error", wrong, err)
		}
	}
	if _, err := servernode.ParseConfig(with(`{"max_total":"much"}`)); err == nil || !strings.Contains(err.Error(), "much") {
		t.Errorf("the error does not say which value: %v", err)
	}
}

// What the operator set is what the mailbox takes, and the node says all its limits at the start.
func TestTheMailLimitsReachTheMailbox(t *testing.T) {
	for _, c := range []struct{ name, mail, want string }{
		{"the defaults", "", "per_recipient=20971520 per_sender_a_day=536870912 max_total=2147483648 kept_for=336h0m0s"},
		{"set by the operator", `{"quota_per_recipient":"64KB","quota_per_sender":"1MB","max_total":"8MB"}`,
			"per_recipient=65536 per_sender_a_day=1048576 max_total=8388608 kept_for=336h0m0s"},
	} {
		dir, _ := profile(t, false)
		withMail(t, dir, c.mail)
		_, logs := startServer(t, dir)
		if !strings.Contains(logs.String(), c.want) {
			t.Errorf("%s: the log does not say %q", c.name, c.want)
		}
	}
}
