package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Wallet send methods are bound to the WebView, so a script in the window could call them directly and move funds.
// SEC-WV-1: every payment is confirmed in a native OS dialog, which the web layer cannot script, suppress or fake;
// there is no amount that goes through unasked (the old "below 1 TON/USDT without a prompt" let a page drain the wallet
// a little at a time). While the wallet is hidden (UI-HIDE-1, features.go) the payment methods refuse outright, before
// they look at the node: no dialog, no request to the TON network. The window can switch the wallet back on
// (SetFeatures), but a payment still needs the native yes.

// dialogFunc is the native dialog; a package variable so tests can stand in for it.
var dialogFunc = runtime.MessageDialog

// walletOn refuses while the wallet is hidden.
func (a *App) walletOn() error {
	if !a.GetFeatures().Wallet {
		return errFeatureOff
	}
	return nil
}

// confirmNative shows a native yes/no dialog and returns nil only if the user approves. In headless
// mode (no Wails frontend, so no WebView to attack) there is nothing to confirm against and it
// allows the action.
func (a *App) confirmNative(title, message string) error {
	a.mu.RLock()
	ctx := a.ctx
	a.mu.RUnlock()
	if ctx == nil || ctx.Value("events") == nil {
		return nil
	}
	res, err := dialogFunc(ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         title,
		Message:       message,
		Buttons:       []string{"Yes", "No"},
		DefaultButton: "No",
		CancelButton:  "No",
	})
	if err != nil {
		return fmt.Errorf("could not confirm the action: %w", err)
	}
	// Windows returns the native button label ("Yes"/"No"); other platforms return the custom label.
	if !strings.EqualFold(res, "yes") {
		return errors.New("cancelled")
	}
	return nil
}

// confirmPayment is the gate of every payment the window asks for: the wallet must be shown, a session that asks the
// password before payments asks it (app_unlock.go), and the user approves this amount to this address natively.
func (a *App) confirmPayment(asset, amount, to string) error {
	if err := a.walletOn(); err != nil {
		return err
	}
	if err := a.checkPaymentPassword(); err != nil {
		return err
	}
	key := strings.ToUpper(strings.TrimSpace(asset))
	return a.confirmNative("Confirm transfer", fmt.Sprintf("Send %s %s to\n%s?", strings.TrimSpace(amount), key, to))
}
