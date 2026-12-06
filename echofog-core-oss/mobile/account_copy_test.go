package mobile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ACCOUNT-EXPORT-PHONE-1: the host asks the core for a copy of the account and gives a chosen one back by the name of
// its copy in the outbox; the page names no path.
func TestTheHostGetsACopyOfTheAccountAndGivesOneBack(t *testing.T) {
	dir := startOne(t)
	args := func(pw string) string { b, _ := json.Marshal(map[string]string{"password": pw}); return string(b) }
	if _, err := Call("account_export", args("")); err == nil {
		t.Fatal("a copy without a password")
	}
	out, err := Call("account_export", args("длинный пароль"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Path, Name string }
	if err := json.Unmarshal([]byte(strings.NewReplacer(`"path"`, `"Path"`, `"name"`, `"Name"`).Replace(out)), &got); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got.Path) != filepath.Join(dir, "export") || !strings.HasPrefix(got.Name, "echofog-account-") || !strings.HasSuffix(got.Name, ".fogacc") {
		t.Fatalf("path %q name %q", got.Path, got.Name)
	}
	raw, err := os.ReadFile(got.Path)
	if err != nil || len(raw) == 0 || strings.Contains(string(raw), "длинный") {
		t.Fatalf("the file: %d bytes, %v", len(raw), err)
	}
	// the host copies a chosen file into the outbox and names the copy; the core opens that copy and no other path
	rel := "c1/" + got.Name
	writeIn(t, filepath.Join(dir, "outbox", "c1", got.Name), raw)
	if _, err := Call("AccountCopyOpen", `["../export/`+got.Name+`","длинный пароль"]`); err == nil {
		t.Fatal("a path outside the outbox")
	}
	if _, err := Call("AccountCopyOpen", `["`+rel+`","другой пароль"]`); err == nil {
		t.Fatal("a wrong password")
	}
	if _, err := os.Stat(filepath.Join(dir, "outbox", "c1", got.Name)); err != nil {
		t.Fatalf("a refused copy was kept or lost: %v", err) // a wrong password may be tried again
	}
	if _, err := Call("AccountCopyOpen", `["`+rel+`","длинный пароль"]`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "outbox", "c1", got.Name)); err == nil {
		t.Fatal("the copy stayed in the outbox after it was taken")
	}
}
