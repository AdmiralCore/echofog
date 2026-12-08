package v2api

import (
	"regexp"
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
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
		of("link-wrong-digits", app.ErrLinkCode),
		of("unlock-profile", app.ErrLinkLocked),
		of("link-unavailable", app.ErrLinkOff),
		of("not-caught-up", node.ErrNotCaughtUp),
		of("lanes-exhausted", identity.ErrLanesExhausted),
		of("linked-copy", node.ErrLinkedCopy),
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
		said("slow-mode", "Медленный режим: писать в этом канале можно через %d с"),
		said("bad-profile", "Имя или картинка не подходят: имя до 64 знаков, картинка JPEG или WebP не больше 16 КБ"),
		said("no-permit", "Участник не разрешил добавлять себя из этого пространства или разрешение истекло"),
		said("own-link", "Это ссылка на этот же узел"),
		said("blocked-list-full", "Список заблокированных заполнен: разблокируйте ненужные записи и повторите"),
		said("contact-blocked", "Контакт заблокирован"),
		said("invite-too-long", "Приглашение не помещается в ссылку: название или описание группы слишком длинные"),
		said("key-not-enough", "По одному ключу добавить контакт пока нельзя: нужна ссылка EchoFog этого контакта"),
		said("bad-alias", "Имя должно быть непустым, не длиннее 64 символов и без служебных знаков"),
		said("no-contact", "Такого контакта нет"),
		said("too-many-contacts", "Слишком много контактов: удалите ненужные и повторите"),
		said("bad-access-mode", "Неизвестный режим доступа"),
		said("not-hidden", "Приглашения создаёт только скрытый узел"),
		said("bad-channel", "Название канала — от 1 до 64 байт (около 32 букв кириллицей), тема — до 256 байт, без переводов строк и служебных знаков."),
		said("bad-role", "Роль не сохранена: название — до 32 байт, цвет и права — в допустимых пределах"),
		said("bad-sound", "Звук не сохранён: файл или реакция не подходят, проверьте размер и формат"),
		said("voice-gone", "Голосового сообщения нет на этом устройстве"),
		said("voice-too-long", "Запись слишком длинная: голосовое сообщение — не дольше пяти минут"),
		said("voice-unreadable", "Эту запись не получилось обработать: попробуйте записать ещё раз"),
		said("look-file", "Файл оформления группы недоступен"),
		said("file-busy-state", "Действие с файлом сейчас недоступно: передача в другом состоянии, попробуйте позже"),
		said("photo-too-big", "Фото больше 48 КБ даже после сжатия, выберите меньше"),
		said("bad-request", "Неверные параметры: проверьте сроки и число входов"),
		said("too-many-invites", "В группе уже %d действующих приглашений: отзовите лишние"),
		said("no-pass", "Такого пропуска нет"),
		said("link-waiting", "Ссылка появится после подключения к входному узлу"),
		said("link-not-revocable", "Эту постоянную ссылку отозвать нельзя"),
		said("no-domestic-entry", "В вашей стране нет подходящего входного узла: подключение по этой сети невозможно"),
		said("network-unsupported", "Эта сеть пока не поддерживается без проверенного входного узла"),
		said("network-running", "Сеть уже запущена"),
		said("admission-expired", "Ответа нет. Ссылка могла устареть — попросите новую"),
		said("admission-pending", "Ждём, пока впустят: история появится после этого"),
		said("no-chat", "Такого чата нет"),
		said("doodle-base", "Исходный рисунок не найден: дорисовать можно только к нему"),
		said("doodle-bad", "Рисунок не подходит: слишком большой или повреждён"),
		said("not-available", "Эта возможность пока недоступна"),
		said("no-client", "Такого клиента нет в списке"),
		said("bad-client", "Идентификатор клиента или название указаны неверно"),
		said("clients-full", "Подтверждённых клиентов слишком много: ненужных можно удалить"),
		said("exit-off", "Сначала нужно включить выход"),
		said("exit-ttl", "Нужно указать срок открытого доступа"),
		said("whole-unbuilt", "Режим «весь компьютер» недоступен в этой сборке"),
		said("whole-unsupported", "Режим «весь компьютер» на этой системе пока не поддерживается"),
		said("needs-admin", "Нужны права администратора: подтвердите запрос системы и повторите"),
		said("whole-stop-failed", "Не удалось полностью отключить защиту: интернет остаётся заблокированным. Отключение можно повторить"),
		said("vpn-needed", "Сначала запустите VPN"),
		said("not-an-exit", "Это не ссылка выхода: узел не раздаёт соединение"),
		said("vpn-running", "VPN уже запущен: сначала остановите его"),
		said("proxy-not-local", "Прокси можно открыть только на локальном адресе"),
		said("no-exit", "Такого выхода нет в списке"),
		said("bad-message", "Сообщение не найдено или указано неверно"),
		said("empty-message", "Сообщение пустое"),
		said("message-too-long", "Сообщение слишком длинное"),
		said("cannot-forward", "Это сообщение нельзя переслать"),
		said("forward-not-local", "Чтобы переслать файл, нужно сначала получить его на это устройство"),
		said("forward-too-big", "Сообщение слишком большое для пересылки"),
		said("bad-notify-mode", "Неизвестный режим уведомлений"),
		said("not-a-game", "Это не игра, или игра в этом чате не засчитана"),
		said("game-bad-move", "Сообщение игры составлено неверно или не подходит под правила"),
		said("game-not-your-turn", "Сейчас ход другого участника, или этот ход уже сделан"),
		said("game-too-early", "Время хода ещё не вышло"),
		said("pixel-wait", "Следующий пиксель можно поставить чуть позже"),
		said("pixel-unconfirmed", "Пока что можно оставить не больше 16 пикселей, которые никто не подтвердил: подождите, пока в группе напишут другие"),
		said("pixel-needs-moderator", "В большом открытом пространстве стена пикселей включается, когда в нём появится модератор"),
		said("pixel-off", "Стена пикселей в этой группе выключена"),
		said("pixel-bad", "Пиксель или настройки стены указаны неверно"),
		said("bad-avatar", "Картинка не подходит: нужен PNG или WebP не больше 42 КБ и не больше 512 на 512 точек"),
		said("avatar-too-often", "Слишком много изменений позы: попробуйте позже"),
		said("group-closed", "Группа закрыта владельцем: её можно только читать"),
		said("saved-full", "Слишком много сохранённых сообщений: удалите ненужные"),
		said("bad-saved", "Сообщение нельзя сохранить: данные указаны неверно"),
		said("already-member", "Этот контакт уже в группе"),
		said("group-file-version", "Файл группы создан другой версией EchoFog и не может быть открыт"),
		said("group-file-wrong", "Это не файл группы, или пароль неверный"),
		said("dice-room-off", "Кубики в этой комнате выключены"),
		said("dice-too-many", "Слишком много людей для броска: не больше шестнадцати"),
		said("dice-under-way", "Бросок уже идёт"),
		said("dice-not-here", "Это устройство не участвует в бросках"),
		said("no-such-die", "Такого кубика нет"),
		said("dice-too-often", "Слишком часто: один бросок в десять секунд"),
		said("room-switch-off", "В этой комнате это отключено"),
		said("too-often", "Слишком часто: нужно немного подождать"),
		said("bad-group", "Название или вид группы указаны неверно"),
		said("timed-out", "Вы в тайм-ауте до %s"),
		said("removed-from-space", "Вас удалили из этого пространства. Если запрет уже снят, оно появится само, когда ответит пригласивший"),
		said("no-right", "Для этого действия не хватает прав"),
		said("transfer-later", "Передать владение пока нельзя: эта возможность появится в одной из следующих версий"),
		said("owner-stays", "Владелец не может выйти, пока в группе есть другие участники: закройте группу"),
		said("leave-first", "Сначала нужно выйти из группы"),
		said("no-member", "Такого участника нет"),
		said("no-transfer", "Такой передачи нет"),
		said("bad-file", "Файл не найден или не читается"),
		said("file-too-large", "Файл слишком большой"),
		said("album-count", "В альбоме от 2 до 10 фото или видео"),
		said("album-kind", "В альбом входят только фото и видео"),
		said("too-many-transfers", "Слишком много передач: дождитесь завершения текущих"),
		said("failed", "Не удалось выполнить действие"),
		said("ef-link-other-version", "Ссылка создана другой версией EchoFog"),
		said("ef-link-clock", "Время на устройстве отличается от времени узла — синхронизируйте часы и повторите"),
		said("ef-link-unreachable", "Узел не отвечает: проверьте, что он включён и UDP-порт открыт в файрволе"),
		said("ef-link-revoked", "Ссылка отозвана или больше не действует"),
		said("ef-link-not-a-link", "Это не ссылка EchoFog"),
		said("ef-link-card-unreachable", "Не удалось получить данные по короткой ссылке: узел, на котором они лежат, не отвечает. Можно попросить полную ссылку"),
		said("ef-link-damaged", "Ссылка повреждена: данные в ней не совпадают"),
		said("ef-link-expired", "Ссылка недействительна: истёк срок её действия"),
		said("ef-link-no-public", "У этого узла нет публичной ссылки"),
		said("ef-link-no-inviter", "Этот узел не создаёт приглашения"),
		said("ef-link-failed", "Не удалось использовать ссылку"),
		said("exit-unknown", "Причина отказа неизвестна."),
		said("exit-no-cover", "У сервера нет обложки: подключиться к нему не удалось."),
		said("exit-unreachable", "Узел назначения недоступен."),
		said("exit-busy", "Сервер занят: исчерпан лимит одновременных соединений."),
		said("exit-policy", "Сервер не разрешает такое соединение."),
		said("exit-rate-limited", "Слишком много запросов к серверу: нужно немного подождать."),
		said("exit-no-path", "Не удалось установить соединение с сервером."),
		said("screen-other-version", "Эта ссылка создана версией EchoFog, которую приложение не поддерживает. Нужно обновить приложение или получить новую ссылку."),
		said("screen-no-cover", "Сервер не маскирует свой трафик, поэтому подключиться к нему нельзя. Нужно выбрать другой сервер."),
		said("screen-quota", "Бесплатный трафик этого сервера на сегодня исчерпан и обновится завтра. Пока можно выбрать другой сервер."),
		said("next-version", "Будет в следующей версии"),
		said("own-relay-later", "Режим «через свой relay» будет в следующей версии"),
		said("bad-proxy", "Адрес прокси указан неверно"),
		said("tor-no-proxy", "Режим Tor включён, но прокси не задан: соединений не будет"),
		said("bad-anonymity", "Режим анонимности указан неверно"),
		said("bad-proxy-form", "Адрес прокси указан неверно: нужен вид хост:порт"),
		said("bad-call-route", "Маршрут звонков: auto, direct или relay"),
		said("proxy-silent", "Прокси не отвечает или не пропускает соединения"),
		said("tor-first", "Сначала нужно задать прокси Tor (Настройки → Tor и прокси)"),
		said("anonymity-values", "Режим анонимности: tor или выключено"),
		said("selftest-later", "Самопроверку можно повторить через %d мин: сервер не включён"),
		said("selftest-failed", "Самопроверка не пройдена: сервер не включён"),
		said("selftest-no-network", "Сеть не запущена: проверить сейчас нельзя"),
		said("volunteer-disk", "Диск: от %d до %d МБ"),
		said("volunteer-traffic", "Трафик в сутки: от %d до %d МБ"),
		said("whole-always-on", "В режиме «весь компьютер» защита всегда включена: чтобы выйти в обычную сеть, отключите защиту"),
		said("tunnel-lost", "Туннель потерян: интернет заблокирован, пока защита не отключена или туннель не восстановлен"),
		said("whole-failed", "Не удалось включить режим «весь компьютер»"),
		said("no-exit-open-link", "Нет выхода, к которому можно подключиться: откройте ссылку выхода"),
		said("entries-not-newer", "Список узлов входа не новее установленного: обновление не применено"),
		said("entries-bad-signature", "Подпись списка узлов входа не проверена: обновление не применено"),
		said("entries-expired", "Срок списка узлов входа истёк: обновление не применено"),
		said("entry-unreadable", "Не получилось прочитать узел входа: проверьте ссылку или строку списка"),
		said("restart-failed", "Не удалось перезапустить сеть в новом режиме доступа"),
		said("access-mode-v2", "Этот режим доступа недоступен в протоколе 2"),
		said("old-contact-link", "Это ссылка старой версии. Попросите у контакта новую ссылку: «Мой контакт» → «Скопировать ссылку»"),
		said("lan-v2-only", "Поиск друзей в локальной сети есть только в протоколе 2"),
		said("lan-values", "Режим поиска друзей: auto, on или off"),
		said("lan-unnamed-network", "Эту сеть не удаётся отличить от других, поэтому отметить её нельзя"),
		said("contact-link-v2", "постоянная ссылка контакта доступна только в протоколе 2"),
		said("sound-unreadable", "Не удалось прочитать звук"),
		said("picture-unreadable", "Не удалось прочитать картинку"),
		said("voice-v2", "Голосовые сообщения работают только с протоколом 2"),
		said("album-v2", "альбомы доступны только в протоколе 2"),
		said("exit-free", "В этой версии выход бесплатный: цену пока задать нельзя"),
		said("bad-country", "Страна указывается кодом из двух латинских букв или «не указывать»"),
		said("v2-no-own-proxy", "В протоколе 2 прокси и Tor пока не поддерживаются: сеть не запущена, чтобы не раскрыть адрес. Отключите прокси или выберите протокол 1"),
		said("network-class", "Класс сети: «проводная», «мобильная» или автоматически"),
		said("hidden-needs-address", "Скрытый режим требует адреса для приглашений в настройках сети"),
		said("mention-unknown", "Не удалось узнать, кто упомянут: уберите упоминание и повторите"),
		said("calls-off", "Звонки сейчас недоступны"),
		said("call-already", "Уже идёт звонок"),
		said("call-join-failed", "Не получилось войти в звонок"),
		said("call-action-failed", "Не получилось выполнить действие в звонке"),
		said("file-not-prepared", "Файл не удалось подготовить к отправке"),
		said("one-profile", "На телефоне один профиль"),
		said("alias-needed", "Введите имя контакта"),
		said("entry-check-added-only", "Проверить можно только добавленный узел входа"),
		said("privacy-value", "Не получилось сохранить: выберите одно из предложенных значений"),
	}
}

// ErrorCode is the code of a failure's text, or "".
func ErrorCode(text string) string {
	for _, e := range errorCodes() {
		if e.text == text || (strings.Contains(e.text, "%") && formatted(e.text).MatchString(text)) {
			return e.code
		}
	}
	return ""
}

// formatted matches a text made from a format of the table.
func formatted(format string) *regexp.Regexp {
	p := regexp.QuoteMeta(format)
	p = strings.ReplaceAll(strings.ReplaceAll(p, "%d", `\d+`), "%s", `[\d.: ]+`)
	return regexp.MustCompile("^" + p + "$")
}

// CodedMessage puts the code before a text that has one; any other text is returned as it is.
func CodedMessage(text string) string {
	if code := ErrorCode(text); code != "" && !strings.HasPrefix(text, codeMark) {
		return codeMark + code + "|" + text
	}
	return text
}
