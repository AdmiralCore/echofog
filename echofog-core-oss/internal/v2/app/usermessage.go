package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/exit"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/tun"
	"github.com/echofog/echofog-core/internal/v2/voice"
)

// userText is one text and the failures it is said for.
type userText struct {
	text string
	errs []error
}

// userTexts is read from the top: a failure that wraps another has to stand above it. The codes the window knows
// some of these texts by are in pkg/api/v2api/errorcodes.go.
func userTexts() []userText {
	return []userText{
		{"Срок приглашения истёк: покажите новое приглашение на устройстве, которое привязывается", []error{devlink.ErrExpired}},
		{"Это приглашение уже использовано: покажите новое приглашение на устройстве, которое привязывается", []error{devlink.ErrReplay}},
		{"Это не приглашение для привязки устройства", []error{devlink.ErrInvite}},
		{"Привязывать устройства можно только с основного устройства", []error{ErrNotPrimaryDevice}},
		{"Нужно подтвердить, что это вы", []error{ErrLinkOwner}},
		{"Неверный пароль приложения", []error{ErrLinkPassword}},
		{"Цифры не совпадают — проверьте код на другом устройстве", []error{ErrLinkCode}},
		{"Разблокируйте профиль", []error{ErrLinkLocked}},
		{"Привязка устройств здесь недоступна", []error{ErrLinkOff}},
		{links.ErrEntryNeedsConsent.Error(), []error{links.ErrEntryNeedsConsent}}, // a code: the window asks its question for it
		{"Роль основного передаёт само основное устройство", []error{node.ErrNotCaughtUp}},
		{RevokedDeviceText, []error{node.ErrRevoked}},
		{"Привязанная копия не может забрать аккаунт", []error{node.ErrLinkedCopy}},
		{"Лимит привязок исчерпан", []error{identity.ErrLanesExhausted}},
		{ReadOnlyDeviceText, []error{convlog.ErrReadOnlyDevice}},
		{"Имя или картинка не подходят: имя до 64 знаков, картинка JPEG или WebP не больше 16 КБ", []error{ErrBadProfile}},
		{"Участник не разрешил добавлять себя из этого пространства или разрешение истекло", []error{ErrNoPermit}},
		{"Это ссылка на этот же узел", []error{ErrSelf}},
		{"Список заблокированных заполнен: разблокируйте ненужные записи и повторите", []error{ErrTooManyBlocked}},
		{"Контакт заблокирован", []error{ErrBlocked}},
		{"Приглашение не помещается в ссылку: название или описание группы слишком длинные", []error{ErrInviteTooLong}},
		{"По одному ключу добавить контакт пока нельзя: нужна ссылка EchoFog этого контакта", []error{ErrNoWay}},
		{"Имя должно быть непустым, не длиннее 64 символов и без служебных знаков", []error{ErrAlias}},
		{"Такого контакта нет", []error{ErrNoContact}},
		{"Слишком много контактов: удалите ненужные и повторите", []error{ErrTooManyContacts}},
		{"Неизвестный режим доступа", []error{ErrMode}},
		{"Приглашения создаёт только скрытый узел", []error{ErrNotHidden}},
		{"Название канала — от 1 до 64 байт (около 32 букв кириллицей), тема — до 256 байт, без переводов строк и служебных знаков.", []error{ErrChannelRequest}},
		{"Роль не сохранена: название — до 32 байт, цвет и права — в допустимых пределах", []error{ErrRoleRequest}},
		{"Звук не сохранён: файл или реакция не подходят, проверьте размер и формат", []error{ErrSoundRequest}},
		{"Голосового сообщения нет на этом устройстве", []error{ErrVoiceGone}},
		{"Запись слишком длинная: голосовое сообщение — не дольше пяти минут", []error{voice.ErrTooLong, voice.ErrTooLarge}},
		{"Эту запись не получилось обработать: попробуйте записать ещё раз", []error{voice.ErrOgg, voice.ErrEmpty}},
		{"Файл оформления группы недоступен", []error{ErrLookFile}},
		{"Действие с файлом сейчас недоступно: передача в другом состоянии, попробуйте позже", []error{ErrBadState}},
		{"Фото больше 48 КБ даже после сжатия, выберите меньше", []error{ErrPhotoTooBig}}, // before ErrRequest, which it wraps
		{"Неверные параметры: проверьте сроки и число входов", []error{ErrRequest}},
		{fmt.Sprintf("В группе уже %d действующих приглашений: отзовите лишние", MaxActiveInvites), []error{ErrTooManyInvites}},
		{"Такого пропуска нет", []error{ErrNoPass}},
		{"Ссылка появится после подключения к входному узлу", []error{node.ErrLinkNotRegistered}},
		{"Эту постоянную ссылку отозвать нельзя", []error{ErrLinkNotRevocable}},
		{"В вашей стране нет подходящего входного узла: подключение по этой сети невозможно", []error{node.ErrNoDomesticEntry}},
		{"Эта сеть пока не поддерживается без проверенного входного узла", []error{node.ErrRouteUnsupported}},
		{"Сеть уже запущена", []error{ErrRunning}},
		{"Ответа нет. Ссылка могла устареть — попросите новую", []error{ErrAdmissionExpired}},
		{"Ждём, пока впустят: история появится после этого", []error{ErrPendingAdmission}},
		{"Такого чата нет", []error{ErrNoChat, ErrNoGroup, convlog.ErrNotParticipant}}, // a chat that is not there and one the user is not in read alike
		{"Исходный рисунок не найден: дорисовать можно только к нему", []error{chatpb.ErrDoodleBase}},
		{"Рисунок не подходит: слишком большой или повреждён", []error{chatpb.ErrDoodle}},
		{"Эта возможность пока недоступна", []error{ErrChatOff, ErrGroupOff, ErrNoVoice, ErrFilesOff, ErrVPNOff, ErrExitOff}},
		{"Такого клиента нет в списке", []error{ErrExitNoEntry}},
		{"Идентификатор клиента или название указаны неверно", []error{ErrExitBadEntry}},
		{"Подтверждённых клиентов слишком много: ненужных можно удалить", []error{ErrExitFull}},
		{"Сначала нужно включить выход", []error{ErrExitNotOn}},
		{"Нужно указать срок открытого доступа", []error{ErrExitBadTTL}},
		{"Режим «весь компьютер» недоступен в этой сборке", []error{ErrWholeOff}},
		{"Режим «весь компьютер» на этой системе пока не поддерживается", []error{tun.ErrUnsupported}},
		{"Нужны права администратора: подтвердите запрос системы и повторите", []error{tun.ErrNoPrivilege}},
		{"Не удалось полностью отключить защиту: интернет остаётся заблокированным. Отключение можно повторить", []error{ErrWholeStop}},
		{"Сначала запустите VPN", []error{ErrNeedVPN}},
		{"Это не ссылка выхода: узел не раздаёт соединение", []error{ErrNotExit}},
		{"VPN уже запущен: сначала остановите его", []error{ErrVPNRunning}},
		{"Прокси можно открыть только на локальном адресе", []error{ErrVPNListen}},
		{"Такого выхода нет в списке", []error{ErrNoExit}},
		{"Сообщение не найдено или указано неверно", []error{ErrBadMessage}},
		{"Сообщение пустое", []error{ErrEmptyMessage}},
		{"Сообщение слишком длинное", []error{ErrMessageTooLong}},
		{"Это сообщение нельзя переслать", []error{ErrCannotForward}},
		{"Чтобы переслать файл, нужно сначала получить его на это устройство", []error{ErrForwardNotLocal}},
		{"Сообщение слишком большое для пересылки", []error{ErrForwardTooBig}},
		{"Неизвестный режим уведомлений", []error{ErrBadMode}},
		{"Ссылка повреждена или скопирована не целиком: скопируйте её ещё раз", []error{ErrInviteBroken}},
		{"Ссылка из старой версии EchoFog: пусть пригласивший обновит приложение", []error{ErrInviteOld}},
		{"Срок действия ссылки вышел: попросите новую", []error{ErrInviteExpired}},
		{"Время на этом устройстве сильно расходится со временем пригласившего: проверьте дату и время и повторите", []error{ErrInviteClock}},
		{"Не удалось принять адрес пригласившего из ссылки: попросите новую ссылку", []error{ErrInviteWay}},
		{"Ссылка-приглашение не подходит", []error{ErrInvite}}, // a refusal that is none of the above
		{"Это не игра, или игра в этом чате не засчитана", []error{ErrNotAGame}},
		{"Сообщение игры составлено неверно или не подходит под правила", []error{ErrPhoneBad}},
		{"Сейчас ход другого участника, или этот ход уже сделан", []error{ErrPhoneTurn}},
		{"Время хода ещё не вышло", []error{ErrPhoneEarly}},
		{"Следующий пиксель можно поставить чуть позже", []error{ErrPixelWait}},
		{"Пока что можно оставить не больше 16 пикселей, которые никто не подтвердил: подождите, пока в группе напишут другие", []error{ErrPixelUnconfirmed}},
		{"В большом открытом пространстве стена пикселей включается, когда в нём появится модератор", []error{ErrPixelNeedsModerator}},
		{"Стена пикселей в этой группе выключена", []error{ErrPixelOff}},
		{"Пиксель или настройки стены указаны неверно", []error{ErrPixelBad}},
		{"Картинка не подходит: нужен PNG или WebP не больше 42 КБ и не больше 512 на 512 точек", []error{ErrAvatarBad}},
		{"Слишком много изменений позы: попробуйте позже", []error{ErrAvatarFull}},
		{"Группа закрыта владельцем: её можно только читать", []error{ErrGroupClosed}},
		{"Слишком много сохранённых сообщений: удалите ненужные", []error{ErrSavedFull}},
		{"Сообщение нельзя сохранить: данные указаны неверно", []error{ErrBadSaved}},
		{"Этот контакт уже в группе", []error{ErrAlreadyMember}},
		{"Файл группы создан другой версией EchoFog и не может быть открыт", []error{ErrSnapshotVersion}},
		{"Это не копия аккаунта, или пароль неверный", []error{ErrAccountFile}},
		{"Копия сделана для другого аккаунта: войдите с той же фразой восстановления", []error{ErrAccountOther}},
		{"Для копии аккаунта нужен пароль", []error{ErrAccountPassword}},
		{"Это не файл группы, или пароль неверный", []error{ErrSnapshotFile}},
		{"Кубики в этой комнате выключены", []error{ErrDiceSwitchOff}},
		{"Слишком много людей для броска: не больше шестнадцати", []error{ErrDiceTooMany}},
		{"Бросок уже идёт", []error{ErrDiceUnderWay}},
		{"Это устройство не участвует в бросках", []error{ErrDiceOff}},
		{"Такого кубика нет", []error{ErrDiceSides}},
		{"Слишком часто: один бросок в десять секунд", []error{ErrDiceTooFast}},
		{"В этой комнате это отключено", []error{ErrThrowsOff, ErrScrawlsOff, ErrCommentsOff, ErrEventOff}},
		{"Слишком часто: нужно немного подождать", []error{ErrThrowTooFast, ErrEventTooFast}},
		{"Название или вид группы указаны неверно", []error{ErrBadGroup}},
		{"Вас удалили из этого пространства. Если запрет уже снят, оно появится само, когда ответит пригласивший", []error{ErrRemovedHere}},
		{"Для этого действия не хватает прав", []error{ErrNoRight, convlog.ErrForbidden}},
		{"Передать владение пока нельзя: эта возможность появится в одной из следующих версий", []error{ErrNotSupported}},
		{"Владелец не может выйти, пока в группе есть другие участники: закройте группу", []error{ErrOwnerStays}},
		{"Сначала нужно выйти из группы", []error{ErrStillIn}},
		{"Такого участника нет", []error{ErrNoMember}},
		{"Такой передачи нет", []error{ErrNoTransfer}},
		{"Файл не найден или не читается", []error{ErrBadFile}},
		{"Файл слишком большой", []error{ErrFileTooLarge}},
		{"В альбоме от 2 до 10 фото или видео", []error{ErrAlbumSize}},
		{"В альбом входят только фото и видео", []error{ErrAlbumKind}},
		{"Слишком много передач: дождитесь завершения текущих", []error{ErrTooManyTransfers}},
	}
}

// UserMessage is the Russian text of an error for the UI, in a neutral form. It never repeats the
// internal error text.
func UserMessage(err error) string {
	if se, ok := slowModeOf(err); ok {
		return fmt.Sprintf("Медленный режим: писать в этом канале можно через %d с", se.Secs)
	}
	var timeout *convlog.TimeoutError
	if errors.As(err, &timeout) { // before the table: a timeout is also convlog.ErrForbidden
		return "Вы в тайм-ауте до " + timeoutEnd(timeout.Until)
	}
	for _, row := range userTexts() {
		if isAny(err, row.errs) {
			return row.text
		}
	}
	if isAny(err, []error{links.ErrNotLink, links.ErrOtherVersion, links.ErrMismatch, links.ErrExpired, links.ErrRevoked, links.ErrUnreachable, links.ErrClock, links.ErrNoContactLink, links.ErrNoInviter, links.ErrNoCardReach}) {
		return links.UserMessage(err)
	}
	if sc, ok := Screen(err); ok {
		return sc.Text
	}
	if r := exit.ReasonOf(err); r != exit.ReasonUnknown {
		return r.Message() // the exit's own refusal, in its fixed words: no target, no address
	}
	return "Не удалось выполнить действие"
}

func isAny(err error, targets []error) bool {
	for _, target := range targets {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// timeoutEnd is the local time a timeout ends at; a day other than today is named too.
func timeoutEnd(until int64) string {
	end := time.Unix(until, 0)
	if y, m, d := time.Now().Date(); y == end.Year() && m == end.Month() && d == end.Day() {
		return end.Format("15:04")
	}
	return end.Format("02.01 15:04")
}
