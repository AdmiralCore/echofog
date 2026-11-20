package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// SEC-WV-1: what a script in the window can reach. The window must not name a file on disk to send, must not pay while
// the wallet is hidden, and every payment is confirmed in a dialog Go draws.

func stubDialog(t *testing.T, answer string) *[]string {
	t.Helper()
	orig := dialogFunc
	t.Cleanup(func() { dialogFunc = orig })
	var msgs []string
	dialogFunc = func(ctx context.Context, o runtime.MessageDialogOptions) (string, error) {
		msgs = append(msgs, o.Message)
		return answer, nil
	}
	return &msgs
}

// --- files: a one-time number instead of a path ---

func TestNoBoundMethodTakesAPathToSend(t *testing.T) {
	typ := reflect.TypeOf(&App{})
	for _, name := range []string{"SendFile", "SendGroupFile"} {
		if _, ok := typ.MethodByName(name); ok {
			t.Errorf("App.%s is bound to the window and takes any path: a script could send any file on the disk", name)
		}
	}
}

func TestAFileTicketIsUsedOnce(t *testing.T) {
	tk := newFileTickets()
	path := filepath.Join(t.TempDir(), "a.txt")
	n := tk.issue("dm:pubA", path)
	if len(n) < 32 {
		t.Fatalf("ticket %q: want at least 128 random bits in hex", n)
	}
	got, err := tk.take("dm:pubA", n)
	if err != nil || got != path {
		t.Fatalf("take: %q, %v; want %q", got, err, path)
	}
	if _, err := tk.take("dm:pubA", n); !errors.Is(err, errFileTicket) {
		t.Errorf("second take: %v, want errFileTicket", err)
	}
	for _, bad := range []string{"", "deadbeef", path} {
		if _, err := tk.take("dm:pubA", bad); !errors.Is(err, errFileTicket) {
			t.Errorf("take(%q): %v, want errFileTicket", bad, err)
		}
	}
}

func TestAFileTicketExpires(t *testing.T) {
	now := time.Now()
	tk := newFileTickets()
	tk.now = func() time.Time { return now }
	n := tk.issue("dm:pubA", "x")
	now = now.Add(fileTicketTTL + time.Second)
	if _, err := tk.take("dm:pubA", n); !errors.Is(err, errFileTicket) {
		t.Errorf("an expired ticket: %v, want errFileTicket", err)
	}
}

func TestSendingByTicketRefusesAnUnknownOne(t *testing.T) {
	a := NewApp()
	if _, err := a.SendPickedFile("pub", "no-such-ticket"); !errors.Is(err, errFileTicket) {
		t.Errorf("SendPickedFile: %v, want errFileTicket", err)
	}
	if _, err := a.SendPickedGroupFile("g", "", "", "no-such-ticket"); !errors.Is(err, errFileTicket) {
		t.Errorf("SendPickedGroupFile: %v, want errFileTicket", err)
	}
	// a ticket is spent even when the send fails (here: no node)
	n := a.files.issue(dropTarget("dm", "pub"), filepath.Join(t.TempDir(), "a.txt"))
	if _, err := a.SendPickedFile("pub", n); err == nil {
		t.Fatal("no node: the send must fail")
	}
	if _, err := a.files.take(dropTarget("dm", "pub"), n); !errors.Is(err, errFileTicket) {
		t.Errorf("the ticket outlived its send: %v", err)
	}
}

// A drop reaches Go as paths the window passes on, and Wails lets a script post a "drop" message of its own, so a path
// from a drop gets a ticket only after a yes in a native dialog that shows the path.
func TestDroppedFilesNeedANativeYes(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	a := withEventsCtx()

	msgs := stubDialog(t, "No")
	got, err := a.OfferDroppedFiles("dm", "pubA", []string{f})
	if err == nil || len(got) != 0 {
		t.Fatalf("declined: %v, %v; want an error and no tickets", got, err)
	}
	if len(*msgs) != 1 || !strings.Contains((*msgs)[0], f) || !strings.Contains((*msgs)[0], "pubA") {
		t.Fatalf("the dialog must show the full path and the recipient: %q", *msgs)
	}

	stubDialog(t, "Yes")
	got, err = a.OfferDroppedFiles("dm", "pubA", []string{f, sub, filepath.Join(dir, "missing"), "relative.txt"})
	if err != nil || len(got) != 1 {
		t.Fatalf("approved: %+v, %v; want the one regular file", got, err)
	}
	if got[0].Name != "a.txt" || got[0].Size != 5 || got[0].Token == "" {
		t.Errorf("picked file %+v", got[0])
	}
	if p, err := a.files.take(dropTarget("dm", "pubA"), got[0].Token); err != nil || p != f {
		t.Errorf("the ticket leads to %q, %v", p, err)
	}

	many := make([]string, maxDroppedFiles+1)
	for i := range many {
		many[i] = f
	}
	prompts := stubDialog(t, "Yes")
	if _, err := a.OfferDroppedFiles("dm", "pubA", many); err == nil || len(*prompts) != 0 {
		t.Errorf("more than %d files: %v, %d prompts; want a refusal without a dialog", maxDroppedFiles, err, len(*prompts))
	}
}

// A yes is for one chat: a script must not take a ticket confirmed for one contact and send the file to another, and a
// drop names a chat the dialog can show.
func TestATicketGoesOnlyToTheChatItWasConfirmedFor(t *testing.T) {
	isolateConfig(t)
	f := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := withEventsCtx()
	stubDialog(t, "Yes")
	got, err := a.OfferDroppedFiles("dm", "pubA", []string{f})
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if _, err := a.SendPickedFile("pubB", got[0].Token); !errors.Is(err, errFileTicket) {
		t.Errorf("another contact: %v, want errFileTicket", err)
	}
	got, _ = a.OfferDroppedFiles("dm", "pubA", []string{f})
	if _, err := a.SendPickedGroupFile("pubA", "", "", got[0].Token); !errors.Is(err, errFileTicket) {
		t.Errorf("a group of the same ID: %v, want errFileTicket", err)
	}
	got, _ = a.OfferDroppedFiles("group", "g1", []string{f})
	if _, err := a.SendPickedGroupFile("g2", "", "", got[0].Token); !errors.Is(err, errFileTicket) {
		t.Errorf("another group: %v, want errFileTicket", err)
	}
	prompts := stubDialog(t, "Yes")
	for _, k := range [][2]string{{"", "pubA"}, {"dm", ""}, {"bcast", "x"}} {
		if _, err := a.OfferDroppedFiles(k[0], k[1], []string{f}); err == nil {
			t.Errorf("chat %q/%q: want a refusal", k[0], k[1])
		}
	}
	if len(*prompts) != 0 {
		t.Errorf("an unnamed chat asked %d times", len(*prompts))
	}
}

// --- payments ---

func TestPaymentsRefuseWhileTheWalletIsHidden(t *testing.T) {
	isolateConfig(t)
	msgs := stubDialog(t, "Yes")
	a := withEventsCtx()
	pays := map[string]func() error{
		"SendTon":              func() error { _, err := a.SendTon("addr", "0.01", ""); return err },
		"SendUsdt":             func() error { _, err := a.SendUsdt("addr", "0.01", ""); return err },
		"PayForTraffic":        func() error { _, err := a.PayForTraffic("TON", "addr", "0.01", "m"); return err },
		"VaultDeposit":         func() error { _, err := a.VaultDeposit("0.01"); return err },
		"VaultRequestWithdraw": func() error { _, err := a.VaultRequestWithdraw(); return err },
		"VaultCancelWithdraw":  func() error { _, err := a.VaultCancelWithdraw(); return err },
		"VaultExecuteWithdraw": func() error { _, err := a.VaultExecuteWithdraw(); return err },
		"PayExit":              func() error { _, err := a.PayExit("0.01"); return err },
		"SetAutoPay(on)":       func() error { return a.SetAutoPay(true, "1", "5") },
		"confirmPayment":       func() error { return a.confirmPayment("TON", "0.01", "addr") },
	}
	for name, pay := range pays {
		if err := pay(); !errors.Is(err, errFeatureOff) {
			t.Errorf("%s with the wallet hidden: %v, want errFeatureOff", name, err)
		}
	}
	if len(*msgs) != 0 {
		t.Errorf("a hidden wallet asked %d times", len(*msgs))
	}
	if err := a.SetAutoPay(false, "1", "5"); errors.Is(err, errFeatureOff) {
		t.Error("turning automatic payments off must stay possible")
	}
}

func TestEveryPaymentIsConfirmedNatively(t *testing.T) {
	isolateConfig(t)
	t.Setenv("ECHOFOG_FEATURES", "wallet")
	a := withEventsCtx()

	msgs := stubDialog(t, "No")
	if err := a.confirmPayment("TON", "0.01", "EQdest"); err == nil {
		t.Fatal("a declined 0.01 TON must be refused: there is no amount a script may send unasked")
	}
	for i := 0; i < 5; i++ {
		_ = a.confirmPayment("USDT", "0.1", "EQdest")
	}
	if len(*msgs) != 6 {
		t.Fatalf("want a dialog for each of 6 small payments, got %d", len(*msgs))
	}
	if !strings.Contains((*msgs)[0], "0.01") || !strings.Contains((*msgs)[0], "EQdest") {
		t.Errorf("the dialog must name the amount and the address: %q", (*msgs)[0])
	}
	stubDialog(t, "Yes")
	if err := a.confirmPayment("TON", "0.01", "EQdest"); err != nil {
		t.Errorf("approved: %v", err)
	}
}

// --- the window stays on the app's own origin ---

func TestAppOrigin(t *testing.T) {
	if got := appOrigin(context.Background()); got != "http://wails.localhost" {
		t.Errorf("default: %q", got)
	}
	if got := appOrigin(context.WithValue(context.Background(), "assetserverport", "34115")); got != "http://wails.localhost:34115" {
		t.Errorf("with a port: %q", got)
	}
	u, _ := url.Parse("http://localhost:34115/")
	if got := appOrigin(context.WithValue(context.Background(), "starturl", u)); got != "http://localhost:34115" {
		t.Errorf("dev server: %q", got)
	}
}

func TestTheWindowIsSentHomeAfterAForeignNavigation(t *testing.T) {
	orig := execJS
	t.Cleanup(func() { execJS = orig })
	var ran string
	execJS = func(_ context.Context, js string) { ran = js }
	NewApp().domReady(context.Background())
	if ran != navGuardJS("http://wails.localhost") {
		t.Fatalf("domReady ran %q", ran)
	}
	for _, want := range []string{`location.origin !== "http://wails.localhost"`, `location.replace("http://wails.localhost/")`} {
		if !strings.Contains(ran, want) {
			t.Errorf("guard %q lacks %q", ran, want)
		}
	}
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "OnDomReady: app.domReady") {
		t.Error("main.go does not run domReady after each navigation")
	}
}
