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

// userText is one text and the failures it is said for; of is for a text made from the failure itself.
type userText struct {
	text string
	errs []error
	of   func(error) (string, bool)
}

func (row userText) saidFor(err error) (string, bool) {
	if row.of != nil {
		return row.of(err)
	}
	return row.text, isAny(err, row.errs)
}

// timeoutText has to stand above the refusals: a timeout is also convlog.ErrForbidden.
func timeoutText(err error) (string, bool) {
	var timeout *convlog.TimeoutError
	if !errors.As(err, &timeout) {
		return "", false
	}
	return "Вы в тайм-ауте до " + timeoutEnd(timeout.Until), true
}

// userTexts is read from the top: a failure that wraps another has to stand above it. The codes the window knows
// some of these texts by are in pkg/api/v2api/errorcodes.go.
func userTexts() []userText {
	return []userText{
		{text: "Срок приглашения истёк: покажите новое приглашение на устройстве, которое привязывается", errs: []error{devlink.ErrExpired}},
		{text: "Это приглашение уже использовано: покажите новое приглашение на устройстве, которое привязывается", errs: []error{devlink.ErrReplay}},
		{text: "Это не приглашение для привязки устройства", errs: []error{devlink.ErrInvite}},
		{text: "Привязывать устройства можно только с основного устройства", errs: []error{ErrNotPrimaryDevice}},
		{text: "Нужно подтвердить, что это вы", errs: []error{ErrLinkOwner}},
		{text: "Неверный пароль приложения", errs: []error{ErrLinkPassword}},
		{text: "Цифры не совпадают — проверьте код на другом устройстве", errs: []error{ErrLinkCode}},
		{text: "Разблокируйте профиль", errs: []error{ErrLinkLocked}},
		{text: "Привязка устройств здесь недоступна", errs: []error{ErrLinkOff}},
		{text: links.ErrEntryNeedsConsent.Error(), errs: []error{links.ErrEntryNeedsConsent}}, // a code: the window asks its question for it
		{text: "Роль основного передаёт само основное устройство", errs: []error{node.ErrNotCaughtUp}},
		{text: RevokedDeviceText, errs: []error{node.ErrRevoked}},
		{text: "Привязанная копия не может забрать аккаунт", errs: []error{node.ErrLinkedCopy}},
		{text: "Лимит привязок исчерпан", errs: []error{identity.ErrLanesExhausted}},
		{text: ReadOnlyDeviceText, errs: []error{convlog.ErrReadOnlyDevice}},
		{text: "Имя или картинка не подходят: имя до 64 знаков, картинка JPEG или WebP не больше 16 КБ", errs: []error{ErrBadProfile}},
		{text: "Участник не разрешил добавлять себя из этого пространства или разрешение истекло", errs: []error{ErrNoPermit}},
		{text: "Это ссылка на этот же узел", errs: []error{ErrSelf}},
		{text: "Список заблокированных заполнен: разблокируйте ненужные записи и повторите", errs: []error{ErrTooManyBlocked}},
		{text: "Контакт заблокирован", errs: []error{ErrBlocked}},
		{text: "Приглашение не помещается в ссылку: название или описание группы слишком длинные", errs: []error{ErrInviteTooLong}},
		{text: "По одному ключу добавить контакт пока нельзя: нужна ссылка EchoFog этого контакта", errs: []error{ErrNoWay}},
		{text: "Имя должно быть непустым, не длиннее 64 символов и без служебных знаков", errs: []error{ErrAlias}},
		{text: "Такого контакта нет", errs: []error{ErrNoContact}},
		{text: "Слишком много контактов: удалите ненужные и повторите", errs: []error{ErrTooManyContacts}},
		{text: "Неизвестный режим доступа", errs: []error{ErrMode}},
		{text: "Приглашения создаёт только скрытый узел", errs: []error{ErrNotHidden}},
		{text: "Название канала — от 1 до 64 байт (около 32 букв кириллицей), тема — до 256 байт, без переводов строк и служебных знаков.", errs: []error{ErrChannelRequest}},
		{text: "Роль не сохранена: название — до 32 байт, цвет и права — в допустимых пределах", errs: []error{ErrRoleRequest}},
		{text: "Звук не сохранён: файл или реакция не подходят, проверьте размер и формат", errs: []error{ErrSoundRequest}},
		{text: "Голосового сообщения нет на этом устройстве", errs: []error{ErrVoiceGone}},
		{text: "Запись слишком длинная: голосовое сообщение — не дольше пяти минут", errs: []error{voice.ErrTooLong, voice.ErrTooLarge}},
		{text: "Эту запись не получилось обработать: попробуйте записать ещё раз", errs: []error{voice.ErrOgg, voice.ErrEmpty}},
		{text: "Файл оформления группы недоступен", errs: []error{ErrLookFile}},
		{text: "Действие с файлом сейчас недоступно: передача в другом состоянии, попробуйте позже", errs: []error{ErrBadState}},
		{text: "Фото больше 48 КБ даже после сжатия, выберите меньше", errs: []error{ErrPhotoTooBig}}, // before ErrRequest, which it wraps
		{text: "Неверные параметры: проверьте сроки и число входов", errs: []error{ErrRequest}},
		{text: fmt.Sprintf("В группе уже %d действующих приглашений: отзовите лишние", MaxActiveInvites), errs: []error{ErrTooManyInvites}},
		{text: "Такого пропуска нет", errs: []error{ErrNoPass}},
		{text: "Ссылка появится после подключения к входному узлу", errs: []error{node.ErrLinkNotRegistered}},
		{text: "Эту постоянную ссылку отозвать нельзя", errs: []error{ErrLinkNotRevocable}},
		{text: "В вашей стране нет подходящего входного узла: подключение по этой сети невозможно", errs: []error{node.ErrNoDomesticEntry}},
		{text: "Эта сеть пока не поддерживается без проверенного входного узла", errs: []error{node.ErrRouteUnsupported}},
		{text: "Сеть уже запущена", errs: []error{ErrRunning}},
		{text: "Ответа нет. Ссылка могла устареть — попросите новую", errs: []error{ErrAdmissionExpired}},
		{text: "Ждём, пока впустят: история появится после этого", errs: []error{ErrPendingAdmission}},
		{text: "Такого чата нет", errs: []error{ErrNoChat, ErrNoGroup, convlog.ErrNotParticipant}}, // a chat that is not there and one the user is not in read alike
		{text: "Исходный рисунок не найден: дорисовать можно только к нему", errs: []error{chatpb.ErrDoodleBase}},
		{text: "Рисунок не подходит: слишком большой или повреждён", errs: []error{chatpb.ErrDoodle}},
		{text: "Эта возможность пока недоступна", errs: []error{ErrChatOff, ErrGroupOff, ErrNoVoice, ErrFilesOff, ErrVPNOff, ErrExitOff}},
		{text: "Такого клиента нет в списке", errs: []error{ErrExitNoEntry}},
		{text: "Идентификатор клиента или название указаны неверно", errs: []error{ErrExitBadEntry}},
		{text: "Подтверждённых клиентов слишком много: ненужных можно удалить", errs: []error{ErrExitFull}},
		{text: "Сначала нужно включить выход", errs: []error{ErrExitNotOn}},
		{text: "Нужно указать срок открытого доступа", errs: []error{ErrExitBadTTL}},
		{text: "Режим «весь компьютер» недоступен в этой сборке", errs: []error{ErrWholeOff}},
		{text: "Режим «весь компьютер» на этой системе пока не поддерживается", errs: []error{tun.ErrUnsupported}},
		{text: "Нужны права администратора: подтвердите запрос системы и повторите", errs: []error{tun.ErrNoPrivilege}},
		{text: "Не удалось полностью отключить защиту: интернет остаётся заблокированным. Отключение можно повторить", errs: []error{ErrWholeStop}},
		{text: "Сначала запустите VPN", errs: []error{ErrNeedVPN}},
		{text: "Это не ссылка выхода: узел не раздаёт соединение", errs: []error{ErrNotExit}},
		{text: "VPN уже запущен: сначала остановите его", errs: []error{ErrVPNRunning}},
		{text: "Прокси можно открыть только на локальном адресе", errs: []error{ErrVPNListen}},
		{text: "Такого выхода нет в списке", errs: []error{ErrNoExit}},
		{text: "Сообщение не найдено или указано неверно", errs: []error{ErrBadMessage}},
		{text: "Сообщение пустое", errs: []error{ErrEmptyMessage}},
		{text: "Сообщение слишком длинное", errs: []error{ErrMessageTooLong}},
		{text: "Это сообщение нельзя переслать", errs: []error{ErrCannotForward}},
		{text: "Чтобы переслать файл, нужно сначала получить его на это устройство", errs: []error{ErrForwardNotLocal}},
		{text: "Сообщение слишком большое для пересылки", errs: []error{ErrForwardTooBig}},
		{text: "Неизвестный режим уведомлений", errs: []error{ErrBadMode}},
		{text: "Ссылка повреждена или скопирована не целиком: скопируйте её ещё раз", errs: []error{ErrInviteBroken}},
		{text: "Ссылка из старой версии EchoFog: пусть пригласивший обновит приложение", errs: []error{ErrInviteOld}},
		{text: "Срок действия ссылки вышел: попросите новую", errs: []error{ErrInviteExpired}},
		{text: "Время на этом устройстве сильно расходится со временем пригласившего: проверьте дату и время и повторите", errs: []error{ErrInviteClock}},
		{text: "Не удалось принять адрес пригласившего из ссылки: попросите новую ссылку", errs: []error{ErrInviteWay}},
		{text: "Ссылка-приглашение не подходит", errs: []error{ErrInvite}}, // a refusal that is none of the above
		{text: "Это не игра, или игра в этом чате не засчитана", errs: []error{ErrNotAGame}},
		{text: "Сообщение игры составлено неверно или не подходит под правила", errs: []error{ErrPhoneBad}},
		{text: "Сейчас ход другого участника, или этот ход уже сделан", errs: []error{ErrPhoneTurn}},
		{text: "Время хода ещё не вышло", errs: []error{ErrPhoneEarly}},
		{text: "Следующий пиксель можно поставить чуть позже", errs: []error{ErrPixelWait}},
		{text: "Пока что можно оставить не больше 16 пикселей, которые никто не подтвердил: подождите, пока в группе напишут другие", errs: []error{ErrPixelUnconfirmed}},
		{text: "В большом открытом пространстве стена пикселей включается, когда в нём появится модератор", errs: []error{ErrPixelNeedsModerator}},
		{text: "Стена пикселей в этой группе выключена", errs: []error{ErrPixelOff}},
		{text: "Пиксель или настройки стены указаны неверно", errs: []error{ErrPixelBad}},
		{text: "Картинка не подходит: нужен PNG или WebP не больше 42 КБ и не больше 512 на 512 точек", errs: []error{ErrAvatarBad}},
		{text: "Слишком много изменений позы: попробуйте позже", errs: []error{ErrAvatarFull}},
		{text: "Группа закрыта владельцем: её можно только читать", errs: []error{ErrGroupClosed}},
		{text: "Слишком много сохранённых сообщений: удалите ненужные", errs: []error{ErrSavedFull}},
		{text: "Сообщение нельзя сохранить: данные указаны неверно", errs: []error{ErrBadSaved}},
		{text: "Этот контакт уже в группе", errs: []error{ErrAlreadyMember}},
		{text: "Файл группы создан другой версией EchoFog и не может быть открыт", errs: []error{ErrSnapshotVersion}},
		{text: "Это не копия аккаунта, или пароль неверный", errs: []error{ErrAccountFile}},
		{text: "Копия сделана для другого аккаунта: войдите с той же фразой восстановления", errs: []error{ErrAccountOther}},
		{text: "Для копии аккаунта нужен пароль", errs: []error{ErrAccountPassword}},
		{text: "Это не файл группы, или пароль неверный", errs: []error{ErrSnapshotFile}},
		{text: "Кубики в этой комнате выключены", errs: []error{ErrDiceSwitchOff}},
		{text: "Слишком много людей для броска: не больше шестнадцати", errs: []error{ErrDiceTooMany}},
		{text: "Бросок уже идёт", errs: []error{ErrDiceUnderWay}},
		{text: "Это устройство не участвует в бросках", errs: []error{ErrDiceOff}},
		{text: "Такого кубика нет", errs: []error{ErrDiceSides}},
		{text: "Слишком часто: один бросок в десять секунд", errs: []error{ErrDiceTooFast}},
		{text: "В этой комнате это отключено", errs: []error{ErrThrowsOff, ErrScrawlsOff, ErrCommentsOff, ErrEventOff}},
		{text: "Слишком часто: нужно немного подождать", errs: []error{ErrThrowTooFast, ErrEventTooFast}},
		{text: "Название или вид группы указаны неверно", errs: []error{ErrBadGroup}},
		{of: timeoutText},
		{text: "Вас удалили из этого пространства. Если запрет уже снят, оно появится само, когда ответит пригласивший", errs: []error{ErrRemovedHere}},
		{text: "Для этого действия не хватает прав", errs: []error{ErrNoRight, convlog.ErrForbidden}},
		{text: "Передать владение пока нельзя: эта возможность появится в одной из следующих версий", errs: []error{ErrNotSupported}},
		{text: "Владелец не может выйти, пока в группе есть другие участники: закройте группу", errs: []error{ErrOwnerStays}},
		{text: "Сначала нужно выйти из группы", errs: []error{ErrStillIn}},
		{text: "Такого участника нет", errs: []error{ErrNoMember}},
		{text: "Такой передачи нет", errs: []error{ErrNoTransfer}},
		{text: "Файл не найден или не читается", errs: []error{ErrBadFile}},
		{text: "Файл слишком большой", errs: []error{ErrFileTooLarge}},
		{text: "В альбоме от 2 до 10 фото или видео", errs: []error{ErrAlbumSize}},
		{text: "В альбом входят только фото и видео", errs: []error{ErrAlbumKind}},
		{text: "Слишком много передач: дождитесь завершения текущих", errs: []error{ErrTooManyTransfers}},
	}
}

// UserMessage is the Russian text of an error for the UI, in a neutral form. It never repeats the
// internal error text.
func UserMessage(err error) string {
	if se, ok := slowModeOf(err); ok {
		return fmt.Sprintf("Медленный режим: писать в этом канале можно через %d с", se.Secs)
	}
	for _, row := range userTexts() {
		if text, ok := row.saidFor(err); ok {
			return text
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
