package servernode_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/servernode"
)

type savedIdentity struct {
	Version       int    `json:"version"`
	Mnemonic      string `json:"mnemonic"`
	NodeID        string `json:"node_id"`
	DeviceID      string `json:"device_id"`
	DeviceSeed    string `json:"device_seed"`
	MaskPrivate   string `json:"mask_private"`
	DeviceListSeq uint64 `json:"device_list_seq"`
}

func readIdentity(t *testing.T, dir string) savedIdentity {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "server-identity.json"))
	if err != nil {
		t.Fatal(err)
	}
	var id savedIdentity
	if err := json.Unmarshal(raw, &id); err != nil {
		t.Fatal(err)
	}
	return id
}

// issuedEarlier moves the number of the device list of the profile in dir back by d, as if the
// server had been set up that long ago.
func issuedEarlier(t *testing.T, dir string, d time.Duration) {
	t.Helper()
	seq := readIdentity(t, dir).DeviceListSeq - uint64(d/time.Second)
	path := filepath.Join(dir, "server-identity.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["device_list_seq"] = json.RawMessage(strconv.FormatUint(seq, 10))
	if raw, err = json.Marshal(fields); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// restoreArgs is `v2 restore` into dir with the configuration flags of `v2 init`.
func restoreArgs(t *testing.T, dir, phraseFile string) []string {
	t.Helper()
	return []string{"restore", "--data", dir, "--mnemonic-file", phraseFile,
		"--listen", fmt.Sprintf("noise3=127.0.0.1:%d", freeUDPPort(t)), "--advertise", "127.0.0.1", "--roles", "relay,mailbox"}
}

func phraseFile(t *testing.T, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "phrase.txt")
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// The phrase of a server, restored into an empty directory, is the same node, and that profile
// starts. The device is new, and its device list is newer than any the lost server published.
func TestRestoreByPhraseGivesTheSameNodeAndItStarts(t *testing.T) {
	first, _ := profile(t, false)
	issuedEarlier(t, first, time.Hour) // both are numbered by the clock: one second would tie them
	was := readIdentity(t, first)

	dir := filepath.Join(t.TempDir(), "restored")
	before := uint64(time.Now().Unix())
	code, out, errs := runCLI(nil, restoreArgs(t, dir, phraseFile(t, was.Mnemonic+"\n"))...)
	if code != 0 {
		t.Fatalf("restore: %d %s", code, errs)
	}
	got := readIdentity(t, dir)
	if got.NodeID != was.NodeID {
		t.Fatalf("node id %s, the server was %s", got.NodeID, was.NodeID)
	}
	if got.Version != was.Version || got.Mnemonic != was.Mnemonic {
		t.Fatalf("the identity file is not the one init writes: version %d", got.Version)
	}
	if got.DeviceID == was.DeviceID || got.DeviceSeed == was.DeviceSeed || got.MaskPrivate == was.MaskPrivate {
		t.Fatal("a restore is a new device: its keys must be new")
	}
	if got.DeviceListSeq < before || got.DeviceListSeq <= was.DeviceListSeq {
		t.Fatalf("device list seq %d would not replace the list of the lost server (%d)", got.DeviceListSeq, was.DeviceListSeq)
	}
	if !strings.Contains(out, was.NodeID) {
		t.Fatalf("the output names the restored node: %q", out)
	}
	if strings.Contains(out+errs, was.Mnemonic) {
		t.Fatal("restore must not print the phrase")
	}

	srv, logs := startServer(t, dir)
	if id := srv.Status().NodeID; id != was.NodeID {
		t.Fatalf("the running node is %s, want %s", id, was.NodeID)
	}
	if strings.Contains(logs.String(), was.Mnemonic) {
		t.Fatal("the journal must not hold the phrase")
	}
}

func TestRestoreReadsThePhraseFromStandardInput(t *testing.T) {
	first, _ := profile(t, false)
	was := readIdentity(t, first)
	dir := filepath.Join(t.TempDir(), "restored")
	typed := "  " + strings.ToUpper(strings.ReplaceAll(was.Mnemonic, " ", "\n")) + " \n"
	var out, errs bytes.Buffer
	code := servernode.MainIO(restoreArgs(t, dir, "-"), nil, strings.NewReader(typed), &out, &errs)
	if code != 0 {
		t.Fatalf("restore: %d %s", code, errs.String())
	}
	if got := readIdentity(t, dir); got.NodeID != was.NodeID || got.Mnemonic != was.Mnemonic {
		t.Fatalf("a typed phrase gives node %s", got.NodeID)
	}
}

func TestRestoreRefusals(t *testing.T) {
	first, _ := profile(t, false)
	was := readIdentity(t, first)
	good := phraseFile(t, was.Mnemonic)

	t.Run("a profile is never overwritten", func(t *testing.T) {
		code, _, errs := runCLI(nil, restoreArgs(t, first, good)...)
		if code != 1 || !strings.Contains(errs, "already holds a server profile") {
			t.Fatalf("%d %q", code, errs)
		}
		if got := readIdentity(t, first); got != was {
			t.Fatal("the profile changed")
		}
	})
	t.Run("a wrong phrase leaves nothing behind", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "node")
		code, _, errs := runCLI(nil, restoreArgs(t, dir, phraseFile(t, "zebra zebra zebra"))...)
		if code != 1 || !strings.Contains(errs, "recovery phrase") || strings.Contains(errs, "zebra") {
			t.Fatalf("%d %q", code, errs)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("the data directory was made: %v", err)
		}
	})
	t.Run("the phrase has to be given", func(t *testing.T) {
		code, _, errs := runCLI(nil, "restore", "--data", t.TempDir(), "--listen", "noise3=127.0.0.1:1", "--advertise", "127.0.0.1")
		if code != 2 || !strings.Contains(errs, "--mnemonic-file is required") {
			t.Fatalf("%d %q", code, errs)
		}
	})
	t.Run("there are no questions to answer", func(t *testing.T) {
		code, _, errs := runCLI(nil, "restore", "--data", t.TempDir(), "--mnemonic-file", good)
		if code != 2 || !strings.Contains(errs, "--preset or --listen") {
			t.Fatalf("%d %q", code, errs)
		}
	})
	t.Run("init takes no phrase", func(t *testing.T) {
		code, _, _ := runCLI(nil, "init", "--data", filepath.Join(t.TempDir(), "node"), "--mnemonic-file", good,
			"--listen", "noise3=127.0.0.1:1", "--advertise", "127.0.0.1")
		if code != 2 {
			t.Fatalf("%d", code)
		}
	})
}
