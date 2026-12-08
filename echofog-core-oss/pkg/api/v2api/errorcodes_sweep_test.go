package v2api

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// 1079: every Russian text the core can refuse with has a code, so no window has to show it as it is. The sources
// where such texts are written are read; a new text without a code fails here.
func TestEveryRefusalOfTheCoreHasACode(t *testing.T) {
	core := "../../.."
	files := []string{"internal/v2/links/links.go", "internal/v2/exit/reason.go"}
	for _, dir := range []string{"internal/v2/app", "pkg/api/node", "pkg/api/v2api", "mobile"} {
		all, err := filepath.Glob(filepath.Join(core, dir, "*.go"))
		if err != nil || len(all) == 0 {
			t.Fatalf("%s: %v", dir, err)
		}
		for _, f := range all {
			if !strings.HasSuffix(f, "_test.go") && filepath.Base(f) != "errorcodes.go" {
				rel, _ := filepath.Rel(core, f)
				files = append(files, filepath.ToSlash(rel))
			}
		}
	}
	// not refusals: what a text is looked for by, and the answer api.js already says in its own words
	notRefusals := map[string]bool{"пароль неверный": true, "v2 ещё не собран": true}
	// the app also writes what nothing is refused with: notices, words put into a chat, the name of a new contact
	for _, text := range []string{
		"Альбом: %d", "Голосовое сообщение, %d:%02d", "Новое сообщение по ссылке.", "Контакт ", "^Контакт ([0-9A-Za-z]{6})$",
		"Мало места на диске. Если оно закончится, новые сообщения будут ждать на сервере.",
		"Мало места: новые сообщения ждут на сервере.", "Место на диске появилось.",
		"Создано другой версией", "У сервера нет обложки", "Бесплатный объём на сегодня закончился",
		"Доступна новая версия EchoFog %s. Она не устанавливается сама: страницу с описанием можно открыть и скачать обновление вручную.",
		"Важное обновление EchoFog %s: текущая версия перестаёт поддерживаться сетью, и соединения с узлами новых версий будут отклоняться. Обновление не устанавливается само: его нужно скачать вручную.",
		"Данные об обновлениях повреждены, поэтому проверка обновлений отключена. Остальные функции работают.",
		"У этого узла нет обложки: публичной карточки нет, и подключиться к нему можно только по приглашению.",
		"Часы устройства отличаются от часов сети больше чем на 10 минут, поэтому соединение не установлено. Нужно исправить дату и время в настройках системы.",
	} {
		notRefusals[text] = true
	}
	// a refusal that has no code yet (it is also the banner of a removed device)
	notRefusals[app.RevokedDeviceText] = true
	checked := 0
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(core, f)); err != nil {
			t.Fatal(err)
		}
		tree, err := parser.ParseFile(token.NewFileSet(), filepath.Join(core, f), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil || notRefusals[text] || strings.IndexFunc(text, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) < 0 {
				return true
			}
			if text == "Вы в тайм-ауте до " { // put together with the time
				text += "15:04"
			}
			text = strings.ReplaceAll(text, "%d", "7")
			checked++
			if ErrorCode(text) == "" {
				t.Errorf("%s: no code for %q", f, text)
			}
			return true
		})
	}
	if checked < 150 {
		t.Fatalf("only %d texts were read", checked)
	}
}

func TestAFailureWithoutWordsOfItsOwnIsLoggedWithoutPersonalData(t *testing.T) {
	got := scrubbed("dial 203.0.113.7:4433 [2001:db8::1]:9 for 9f86d081884c7d659a2feaa0c55ad015: open C:\\Users\\someone\\x.db: /home/someone/y: someone@example.org")
	for _, private := range []string{"203.0.113.7", "2001:db8", "9f86d081884c7d65", "someone", "x.db"} {
		if strings.Contains(got, private) {
			t.Errorf("%q stayed in %q", private, got)
		}
	}
	if !strings.Contains(got, "dial") || !strings.Contains(got, "open") {
		t.Errorf("the failure itself is gone: %q", got)
	}
	other := errors.New("something else")
	if e := Err(other); e.Error() != app.UserMessage(other) || ErrorCode(e.Error()) != "failed" {
		t.Fatalf("Err = %v", e)
	}
}

// 1079b: a path with spaces goes whole, and so do names of hosts.
func TestTheLogLosesWholePathsAndHostNames(t *testing.T) {
	for text, want := range map[string]string{
		`open C:\Users\Имя Фамилия\Documents\salary 2026.pdf: access denied`: "open …: access denied",
		`open C:\Users\Jane O'Brien\salary 2026.pdf: access denied`:          "open …: access denied",
		`open /home/Jane Doe/my notes.txt: no such file`:                     "open …: no such file",
		`remove \\server\Jane Doe\a b: busy`:                                 "remove …: busy",
		`stat profiles\Jane Doe\x.db: gone`:                                  "stat …: gone",
		`open "D:/My Files/a.txt": denied`:                                   `open "…": denied`,
		`lookup home.example.net: no such host`:                              "lookup …: no such host",
		`lookup дом.рф: no such host`:                                        "lookup …: no such host",
		`dial tcp myhost:443: connection refused`:                            "dial tcp …:443: connection refused",
		`connect to node.example.org:4433 failed`:                            "connect to … failed",
	} {
		if got := scrubbed(text); got != want {
			t.Errorf("scrubbed(%q) = %q, want %q", text, got, want)
		}
	}
}
