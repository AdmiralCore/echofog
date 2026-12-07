package v2api

import (
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// A failure shown to a person crosses to the window as "ef:<code>|<Russian text>": the window has its own words under
// the code, in its language, and shows the text behind it when it does not know the code.
const codeMark = "ef:"

type codedText struct{ code, text string }

// errorCodes lists the failures that have a code. A code never changes: the windows' words are kept under it.
func errorCodes() []codedText {
	of := func(code string, err error) codedText { return codedText{code, app.UserMessage(err)} }
	// said is for the failures a host states itself, with no error of the app behind them
	said := func(code, text string) codedText { return codedText{code, text} }
	return []codedText{
		of("link-invite-expired", devlink.ErrExpired),
		of("link-invite-used", devlink.ErrReplay),
		of("link-invite-wrong", devlink.ErrInvite),
		of("link-not-primary", app.ErrNotPrimaryDevice),
		of("link-confirm-owner", app.ErrLinkOwner),
		of("wrong-app-password", app.ErrLinkPassword),
		said("link-wrong-digits", "Цифры не совпадают — проверьте код на другом устройстве"), // the app's ErrLinkCode (1065b) says these words
		of("unlock-profile", app.ErrLinkLocked),
		of("link-unavailable", app.ErrLinkOff),
		of("not-caught-up", node.ErrNotCaughtUp),
		of("read-only-device", convlog.ErrReadOnlyDevice),
		of("link-broken", app.ErrInviteBroken),
		of("link-old-version", app.ErrInviteOld),
		of("link-expired", app.ErrInviteExpired),
		of("link-clock", app.ErrInviteClock),
		of("link-address", app.ErrInviteWay),
		of("link-bad", app.ErrInvite),
		of("account-copy-wrong", app.ErrAccountFile),
		of("account-copy-other", app.ErrAccountOther),
		of("account-copy-password", app.ErrAccountPassword),
		said("camera-only", "С телефона можно показать только камеру"),
		said("album-size", "Альбом: от 2 до 10 файлов"),
		said("no-such-file", "Файла нет на устройстве"),
		said("phone-settings", "Эти настройки относятся к компьютеру и на телефоне не меняются"),
		said("nothing-to-export", "Нечего сохранить"),
	}
}

// ErrorCode is the code of a failure's text, or "".
func ErrorCode(text string) string {
	for _, e := range errorCodes() {
		if e.text == text {
			return e.code
		}
	}
	return ""
}

// CodedMessage puts the code before a text that has one; any other text is returned as it is.
func CodedMessage(text string) string {
	if code := ErrorCode(text); code != "" && !strings.HasPrefix(text, codeMark) {
		return codeMark + code + "|" + text
	}
	return text
}
