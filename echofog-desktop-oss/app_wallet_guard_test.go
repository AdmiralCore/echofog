package main

import (
	"context"
	"errors"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// withEventsCtx returns an App whose context looks like a live Wails frontend, so confirmNative
// reaches the (stubbed) dialog instead of taking the headless no-op path.
func withEventsCtx() *App {
	app := NewApp()
	app.ctx = context.WithValue(context.Background(), "events", struct{}{})
	return app
}

// Every payment asks (no threshold since SEC-WV-1, see app_secwv_test.go); a no and a dialog
// error both refuse it.
func TestConfirmPaymentFailsClosed(t *testing.T) {
	isolateConfig(t)
	t.Setenv("ECHOFOG_FEATURES", "wallet")
	orig := dialogFunc
	defer func() { dialogFunc = orig }()
	app := withEventsCtx()

	dialogFunc = func(ctx context.Context, o runtime.MessageDialogOptions) (string, error) { return "No", nil }
	if err := app.confirmPayment("TON", "5", "addr"); err == nil {
		t.Error("a declined send must be refused")
	}
	dialogFunc = func(ctx context.Context, o runtime.MessageDialogOptions) (string, error) { return "Yes", nil }
	if err := app.confirmPayment("TON", "5", "addr"); err != nil {
		t.Errorf("an approved send should pass: %v", err)
	}
	// A dialog error is treated as not-confirmed (fail closed).
	dialogFunc = func(ctx context.Context, o runtime.MessageDialogOptions) (string, error) {
		return "", errors.New("no display")
	}
	if err := app.confirmPayment("TON", "5", "addr"); err == nil {
		t.Error("a dialog error must refuse the send")
	}
}

// Headless (no live frontend context) must not block sends: there is no WebView to attack there.
func TestConfirmNative_HeadlessAllows(t *testing.T) {
	orig := dialogFunc
	defer func() { dialogFunc = orig }()
	dialogFunc = func(ctx context.Context, o runtime.MessageDialogOptions) (string, error) {
		t.Fatal("dialog must not be shown in headless mode")
		return "", nil
	}
	app := NewApp() // ctx is nil
	if err := app.confirmNative("t", "m"); err != nil {
		t.Errorf("headless confirm should allow: %v", err)
	}
}
