package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/echofog/echofog-core/internal/services/convlog"
	dialplan "github.com/echofog/echofog-core/internal/v2/carrier"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/exit"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/tun"
	"github.com/echofog/echofog-core/internal/v2/voice"
)

const (
	maxLinkText = 48 << 10 // objects.maxLink: a longer link is never valid
	webMarker   = "/join/#join"
	trimTail    = ".,;:!?)]}>\"'»…"
)

// ExtractLink finds the first EchoFog link in pasted text (a chat message, a web page): the
// echofog:// form or the https join page. It returns the link without surrounding punctuation.
// Work is bounded by the text length: a white-space separated token longer than a link is skipped
// without being searched.
func ExtractLink(text string) (string, bool) {
	i := 0
	for i < len(text) {
		r, n := utf8.DecodeRuneInString(text[i:])
		if unicode.IsSpace(r) {
			i += n
			continue
		}
		j := i
		for j < len(text) {
			r, n := utf8.DecodeRuneInString(text[j:])
			if unicode.IsSpace(r) {
				break
			}
			j += n
		}
		if j-i <= maxLinkText+64 {
			if l, ok := linkInToken(text[i:j]); ok {
				return l, true
			}
		}
		i = j
	}
	return "", false
}

func linkInToken(tok string) (string, bool) {
	for off := 0; off < len(tok); off++ {
		rest := tok[off:]
		switch {
		case strings.HasPrefix(rest, "echofog://"):
		case strings.HasPrefix(rest, "https://") && strings.Contains(rest, webMarker):
		default:
			continue
		}
		rest = strings.TrimRight(rest, trimTail)
		if len(rest) > maxLinkText || rest == "echofog:" || rest == "echofog:/" || rest == "echofog://" {
			return "", false
		}
		return rest, true
	}
	return "", false
}

// LinkInfo is what a link shows before joining. It never carries the access secret.
type LinkInfo struct {
	Kind    string // "contact" | "invitation"
	Node    string
	Expires time.Time
	// Server says the card is of a server (a relay or exit), not of a person.
	Server bool
}

func (a *App) open(text string) (info LinkInfo, link string, node, device [32]byte, err error) {
	link, ok := ExtractLink(text)
	if !ok {
		return info, "", node, device, links.ErrNotLink
	}
	pv, err := a.cfg.Links.Open(link)
	if err != nil {
		// A link copied from a terminal can be wrapped across lines: the first token is then only
		// its beginning, and links.Open is the place that joins it back, touching a text only when
		// it begins with a join link. That second pass over the whole pasted text is the one that
		// reads a wrapped link, so its refusal (expired, damaged, another version, revoked) is the
		// answer; a text that merely has a link inside it keeps the refusal of the first token.
		if raw := strings.TrimSpace(text); raw != link {
			pv2, err2 := a.cfg.Links.Open(raw)
			switch {
			case err2 == nil:
				pv, link, err = pv2, raw, nil
			case links.IsJoinForm(raw):
				err = err2
			}
		}
	}
	if err != nil {
		return info, "", node, device, err
	}
	info = LinkInfo{Kind: pv.Kind.String(), Node: hex.EncodeToString(pv.Node[:]), Expires: pv.NotAfter,
		Server: pv.Card != nil && pv.Card.Role() == objects.RoleServer}
	return info, link, pv.Node, pv.Device, nil
}

// expand is text with a short link in it fetched to its full form (objects.md §10.4); any other
// text comes back as it is.
func (a *App) expand(ctx context.Context, text string) (string, error) {
	s, ok := a.cfg.Links.(linkShortener)
	link, found := ExtractLink(text)
	if !ok || !found {
		return text, nil
	}
	if _, short := links.PreviewShort(link); !short {
		return text, nil
	}
	return s.Expand(ctx, link)
}

// ExpandLink is text with a short link in it fetched to its full form; any other text comes back as it is.
func (a *App) ExpandLink(ctx context.Context, text string) (string, error) {
	return a.expand(ctx, text)
}

// Preview reads a link offline: nothing is dialed. A short link says only whose it is.
func (a *App) Preview(text string) (LinkInfo, error) {
	if link, ok := ExtractLink(text); ok {
		if pv, short := links.PreviewShort(link); short {
			return LinkInfo{Kind: pv.Kind.String(), Node: hex.EncodeToString(pv.Node[:])}, nil
		}
	}
	info, _, _, _, err := a.open(text)
	return info, err
}

// linkIntroducer is the optional part of Links that takes the intro of a link (objects.md §10.1).
type linkIntroducer interface{ Introduce(link string) error }

// AddByLink joins by a link and saves the contact. A link to this node, to a blocked contact or a
// link that does not open is refused before anything is dialed; the session that comes back must
// be with the node and the device of the link.
func (a *App) AddByLink(ctx context.Context, text string) (Contact, error) {
	text, err := a.expand(ctx, text)
	if err != nil {
		return Contact{}, err
	}
	info, link, node, device, err := a.open(text)
	if err != nil {
		return Contact{}, err
	}
	if node == a.cfg.Self {
		return Contact{}, ErrSelf
	}
	a.cmu.Lock()
	old, oerr := a.loadContact(info.Node)
	a.cmu.Unlock()
	if errors.Is(oerr, ErrBlocked) || oerr == nil && old.Blocked {
		return Contact{}, ErrBlocked
	}
	if oerr != nil {
		// a new contact needs room; asked before anything is dialed
		a.cmu.Lock()
		full, ferr := a.full()
		a.cmu.Unlock()
		if ferr != nil {
			return Contact{}, ferr
		}
		if full {
			return Contact{}, ErrTooManyContacts
		}
	}
	introduced := false
	if i, ok := a.cfg.Links.(linkIntroducer); ok {
		introduced = i.Introduce(link) == nil
	}
	peer, err := a.cfg.Links.Redeem(ctx, link)
	switch {
	case err != nil && introduced && (errors.Is(err, links.ErrUnreachable) || errors.Is(err, dialplan.ErrNeedRelay)):
		// the node is away, or only a relay could reach it just now: the contact is saved and written to
		// over the queue of its link
	case err != nil:
		return Contact{}, err
	case [32]byte(peer.Node) != node || [32]byte(peer.Device) != device:
		return Contact{}, errors.New("app: the session is not with the node of the link")
	}
	added := false
	defer func() { // runs once cmu is free
		if added {
			a.addedByHand(info.Node)
		}
	}()
	a.cmu.Lock()
	defer a.cmu.Unlock()
	rec, err := a.loadContact(info.Node)
	switch {
	case errors.Is(err, ErrNoContact):
		if full, ferr := a.full(); ferr != nil { // the list may have filled while we dialed
			return Contact{}, ferr
		} else if full {
			return Contact{}, ErrTooManyContacts
		}
		rec = contactRec{Alias: defaultAlias(info.Node), Added: a.cfg.Clock.Now().Unix()}
	case err != nil:
		return Contact{}, err
	case rec.Blocked:
		return Contact{}, ErrBlocked
	}
	rec.Device = hex.EncodeToString(device[:])
	if err := a.saveContact(info.Node, rec); err != nil {
		return Contact{}, err
	}
	added = true
	return rec.contact(info.Node), nil
}

// timeoutEnd is the local time a timeout ends at; a day other than today is named too.
func timeoutEnd(until int64) string {
	end := time.Unix(until, 0)
	if y, m, d := time.Now().Date(); y == end.Year() && m == end.Month() && d == end.Day() {
		return end.Format("15:04")
	}
	return end.Format("02.01 15:04")
}

// ReadOnlyDeviceText is the banner of a device that only reads while the account is open on another one (MULTIDEVICE-1).
const ReadOnlyDeviceText = "Этот аккаунт уже открыт на другом устройстве: здесь пока только чтение"

// UserMessage is the Russian text of an error for the UI, in a neutral form. It never repeats the
// internal error text.
func UserMessage(err error) string {
	if se, ok := slowModeOf(err); ok {
		return fmt.Sprintf("Медленный режим: писать в этом канале можно через %d с", se.Secs)
	}
	var timeout *convlog.TimeoutError
	switch {
	case errors.Is(err, devlink.ErrExpired):
		return "Срок приглашения истёк: покажите новое приглашение на устройстве, которое привязывается"
	case errors.Is(err, devlink.ErrReplay):
		return "Это приглашение уже использовано: покажите новое приглашение на устройстве, которое привязывается"
	case errors.Is(err, devlink.ErrInvite):
		return "Это не приглашение для привязки устройства"
	case errors.Is(err, ErrNotPrimaryDevice):
		return "Привязывать устройства можно только с основного устройства"
	case errors.Is(err, ErrLinkOwner):
		return "Нужно подтвердить, что это вы"
	case errors.Is(err, ErrLinkPassword):
		return "Неверный пароль приложения"
	case errors.Is(err, ErrLinkCode):
		return "Цифры не совпадают — проверьте код на другом устройстве"
	case errors.Is(err, ErrLinkLocked):
		return "Разблокируйте профиль"
	case errors.Is(err, ErrLinkOff):
		return "Привязка устройств здесь недоступна"
	case errors.Is(err, links.ErrEntryNeedsConsent):
		return links.ErrEntryNeedsConsent.Error() // a code: the window asks its question for it
	case errors.Is(err, node.ErrNotCaughtUp):
		return "Роль основного передаёт само основное устройство"
	case errors.Is(err, node.ErrRevoked):
		return RevokedDeviceText
	case errors.Is(err, node.ErrLinkedCopy):
		return "Привязанная копия не может забрать аккаунт"
	case errors.Is(err, identity.ErrLanesExhausted):
		return "Лимит привязок исчерпан"
	case errors.Is(err, convlog.ErrReadOnlyDevice):
		return ReadOnlyDeviceText
	case errors.Is(err, ErrBadProfile):
		return "Имя или картинка не подходят: имя до 64 знаков, картинка JPEG или WebP не больше 16 КБ"
	case errors.Is(err, ErrNoPermit):
		return "Участник не разрешил добавлять себя из этого пространства или разрешение истекло"
	case errors.Is(err, ErrSelf):
		return "Это ссылка на этот же узел"
	case errors.Is(err, ErrTooManyBlocked):
		return "Список заблокированных заполнен: разблокируйте ненужные записи и повторите"
	case errors.Is(err, ErrBlocked):
		return "Контакт заблокирован"
	case errors.Is(err, ErrInviteTooLong):
		return "Приглашение не помещается в ссылку: название или описание группы слишком длинные"
	case errors.Is(err, ErrNoWay):
		return "По одному ключу добавить контакт пока нельзя: нужна ссылка EchoFog этого контакта"
	case errors.Is(err, ErrAlias):
		return "Имя должно быть непустым, не длиннее 64 символов и без служебных знаков"
	case errors.Is(err, ErrNoContact):
		return "Такого контакта нет"
	case errors.Is(err, ErrTooManyContacts):
		return "Слишком много контактов: удалите ненужные и повторите"
	case errors.Is(err, ErrMode):
		return "Неизвестный режим доступа"
	case errors.Is(err, ErrNotHidden):
		return "Приглашения создаёт только скрытый узел"
	case errors.Is(err, ErrChannelRequest):
		return "Название канала — от 1 до 64 байт (около 32 букв кириллицей), тема — до 256 байт, без переводов строк и служебных знаков."
	case errors.Is(err, ErrRoleRequest):
		return "Роль не сохранена: название — до 32 байт, цвет и права — в допустимых пределах"
	case errors.Is(err, ErrSoundRequest):
		return "Звук не сохранён: файл или реакция не подходят, проверьте размер и формат"
	case errors.Is(err, ErrVoiceGone):
		return "Голосового сообщения нет на этом устройстве"
	case errors.Is(err, voice.ErrTooLong), errors.Is(err, voice.ErrTooLarge):
		return "Запись слишком длинная: голосовое сообщение — не дольше пяти минут"
	case errors.Is(err, voice.ErrOgg), errors.Is(err, voice.ErrEmpty):
		return "Эту запись не получилось обработать: попробуйте записать ещё раз"
	case errors.Is(err, ErrLookFile):
		return "Файл оформления группы недоступен"
	case errors.Is(err, ErrBadState):
		return "Действие с файлом сейчас недоступно: передача в другом состоянии, попробуйте позже"
	case errors.Is(err, ErrPhotoTooBig): // before ErrRequest, which it wraps
		return "Фото больше 48 КБ даже после сжатия, выберите меньше"
	case errors.Is(err, ErrRequest):
		return "Неверные параметры: проверьте сроки и число входов"
	case errors.Is(err, ErrTooManyInvites):
		return fmt.Sprintf("В группе уже %d действующих приглашений: отзовите лишние", MaxActiveInvites)
	case errors.Is(err, ErrNoPass):
		return "Такого пропуска нет"
	case errors.Is(err, node.ErrLinkNotRegistered):
		return "Ссылка появится после подключения к входному узлу"
	case errors.Is(err, ErrLinkNotRevocable):
		return "Эту постоянную ссылку отозвать нельзя"
	case errors.Is(err, node.ErrNoDomesticEntry):
		return "В вашей стране нет подходящего входного узла: подключение по этой сети невозможно"
	case errors.Is(err, node.ErrRouteUnsupported):
		return "Эта сеть пока не поддерживается без проверенного входного узла"
	case errors.Is(err, ErrRunning):
		return "Сеть уже запущена"
	case errors.Is(err, ErrAdmissionExpired):
		return "Ответа нет. Ссылка могла устареть — попросите новую"
	case errors.Is(err, ErrPendingAdmission):
		return "Ждём, пока впустят: история появится после этого"
	case errors.Is(err, ErrNoChat), errors.Is(err, ErrNoGroup), errors.Is(err, convlog.ErrNotParticipant):
		return "Такого чата нет" // a chat that is not there and one the user is not in read alike
	case errors.Is(err, chatpb.ErrDoodleBase):
		return "Исходный рисунок не найден: дорисовать можно только к нему"
	case errors.Is(err, chatpb.ErrDoodle):
		return "Рисунок не подходит: слишком большой или повреждён"
	case errors.Is(err, ErrChatOff), errors.Is(err, ErrGroupOff), errors.Is(err, ErrNoVoice), errors.Is(err, ErrFilesOff), errors.Is(err, ErrVPNOff), errors.Is(err, ErrExitOff):
		return "Эта возможность пока недоступна"
	case errors.Is(err, ErrExitNoEntry):
		return "Такого клиента нет в списке"
	case errors.Is(err, ErrExitBadEntry):
		return "Идентификатор клиента или название указаны неверно"
	case errors.Is(err, ErrExitFull):
		return "Подтверждённых клиентов слишком много: ненужных можно удалить"
	case errors.Is(err, ErrExitNotOn):
		return "Сначала нужно включить выход"
	case errors.Is(err, ErrExitBadTTL):
		return "Нужно указать срок открытого доступа"
	case errors.Is(err, ErrWholeOff):
		return "Режим «весь компьютер» недоступен в этой сборке"
	case errors.Is(err, tun.ErrUnsupported):
		return "Режим «весь компьютер» на этой системе пока не поддерживается"
	case errors.Is(err, tun.ErrNoPrivilege):
		return "Нужны права администратора: подтвердите запрос системы и повторите"
	case errors.Is(err, ErrWholeStop):
		return "Не удалось полностью отключить защиту: интернет остаётся заблокированным. Отключение можно повторить"
	case errors.Is(err, ErrNeedVPN):
		return "Сначала запустите VPN"
	case errors.Is(err, ErrNotExit):
		return "Это не ссылка выхода: узел не раздаёт соединение"
	case errors.Is(err, ErrVPNRunning):
		return "VPN уже запущен: сначала остановите его"
	case errors.Is(err, ErrVPNListen):
		return "Прокси можно открыть только на локальном адресе"
	case errors.Is(err, ErrNoExit):
		return "Такого выхода нет в списке"
	case errors.Is(err, ErrBadMessage):
		return "Сообщение не найдено или указано неверно"
	case errors.Is(err, ErrEmptyMessage):
		return "Сообщение пустое"
	case errors.Is(err, ErrMessageTooLong):
		return "Сообщение слишком длинное"
	case errors.Is(err, ErrCannotForward):
		return "Это сообщение нельзя переслать"
	case errors.Is(err, ErrForwardNotLocal):
		return "Чтобы переслать файл, нужно сначала получить его на это устройство"
	case errors.Is(err, ErrForwardTooBig):
		return "Сообщение слишком большое для пересылки"
	case errors.Is(err, ErrBadMode):
		return "Неизвестный режим уведомлений"
	case errors.Is(err, ErrInviteBroken):
		return "Ссылка повреждена или скопирована не целиком: скопируйте её ещё раз"
	case errors.Is(err, ErrInviteOld):
		return "Ссылка из старой версии EchoFog: пусть пригласивший обновит приложение"
	case errors.Is(err, ErrInviteExpired):
		return "Срок действия ссылки вышел: попросите новую"
	case errors.Is(err, ErrInviteClock):
		return "Время на этом устройстве сильно расходится со временем пригласившего: проверьте дату и время и повторите"
	case errors.Is(err, ErrInviteWay):
		return "Не удалось принять адрес пригласившего из ссылки: попросите новую ссылку"
	case errors.Is(err, ErrInvite):
		return "Ссылка-приглашение не подходит" // a refusal that is none of the above
	case errors.Is(err, ErrNotAGame):
		return "Это не игра, или игра в этом чате не засчитана"
	case errors.Is(err, ErrPhoneBad):
		return "Сообщение игры составлено неверно или не подходит под правила"
	case errors.Is(err, ErrPhoneTurn):
		return "Сейчас ход другого участника, или этот ход уже сделан"
	case errors.Is(err, ErrPhoneEarly):
		return "Время хода ещё не вышло"
	case errors.Is(err, ErrPixelWait):
		return "Следующий пиксель можно поставить чуть позже"
	case errors.Is(err, ErrPixelUnconfirmed):
		return "Пока что можно оставить не больше 16 пикселей, которые никто не подтвердил: подождите, пока в группе напишут другие"
	case errors.Is(err, ErrPixelNeedsModerator):
		return "В большом открытом пространстве стена пикселей включается, когда в нём появится модератор"
	case errors.Is(err, ErrPixelOff):
		return "Стена пикселей в этой группе выключена"
	case errors.Is(err, ErrPixelBad):
		return "Пиксель или настройки стены указаны неверно"
	case errors.Is(err, ErrAvatarBad):
		return "Картинка не подходит: нужен PNG или WebP не больше 42 КБ и не больше 512 на 512 точек"
	case errors.Is(err, ErrAvatarFull):
		return "Слишком много изменений позы: попробуйте позже"
	case errors.Is(err, ErrGroupClosed):
		return "Группа закрыта владельцем: её можно только читать"
	case errors.Is(err, ErrSavedFull):
		return "Слишком много сохранённых сообщений: удалите ненужные"
	case errors.Is(err, ErrBadSaved):
		return "Сообщение нельзя сохранить: данные указаны неверно"
	case errors.Is(err, ErrAlreadyMember):
		return "Этот контакт уже в группе"
	case errors.Is(err, ErrSnapshotVersion):
		return "Файл группы создан другой версией EchoFog и не может быть открыт"
	case errors.Is(err, ErrAccountFile):
		return "Это не копия аккаунта, или пароль неверный"
	case errors.Is(err, ErrAccountOther):
		return "Копия сделана для другого аккаунта: войдите с той же фразой восстановления"
	case errors.Is(err, ErrAccountPassword):
		return "Для копии аккаунта нужен пароль"
	case errors.Is(err, ErrSnapshotFile):
		return "Это не файл группы, или пароль неверный"
	case errors.Is(err, ErrDiceSwitchOff):
		return "Кубики в этой комнате выключены"
	case errors.Is(err, ErrDiceTooMany):
		return "Слишком много людей для броска: не больше шестнадцати"
	case errors.Is(err, ErrDiceUnderWay):
		return "Бросок уже идёт"
	case errors.Is(err, ErrDiceOff):
		return "Это устройство не участвует в бросках"
	case errors.Is(err, ErrDiceSides):
		return "Такого кубика нет"
	case errors.Is(err, ErrDiceTooFast):
		return "Слишком часто: один бросок в десять секунд"
	case errors.Is(err, ErrThrowsOff), errors.Is(err, ErrScrawlsOff), errors.Is(err, ErrCommentsOff), errors.Is(err, ErrEventOff):
		return "В этой комнате это отключено"
	case errors.Is(err, ErrThrowTooFast), errors.Is(err, ErrEventTooFast):
		return "Слишком часто: нужно немного подождать"
	case errors.Is(err, ErrBadGroup):
		return "Название или вид группы указаны неверно"
	case errors.As(err, &timeout):
		return "Вы в тайм-ауте до " + timeoutEnd(timeout.Until)
	case errors.Is(err, ErrRemovedHere):
		return "Вас удалили из этого пространства. Если запрет уже снят, оно появится само, когда ответит пригласивший"
	case errors.Is(err, ErrNoRight), errors.Is(err, convlog.ErrForbidden):
		return "Для этого действия не хватает прав"
	case errors.Is(err, ErrNotSupported):
		return "Передать владение пока нельзя: эта возможность появится в одной из следующих версий"
	case errors.Is(err, ErrOwnerStays):
		return "Владелец не может выйти, пока в группе есть другие участники: закройте группу"
	case errors.Is(err, ErrStillIn):
		return "Сначала нужно выйти из группы"
	case errors.Is(err, ErrNoMember):
		return "Такого участника нет"
	case errors.Is(err, ErrNoTransfer):
		return "Такой передачи нет"
	case errors.Is(err, ErrBadFile):
		return "Файл не найден или не читается"
	case errors.Is(err, ErrFileTooLarge):
		return "Файл слишком большой"
	case errors.Is(err, ErrAlbumSize):
		return "В альбоме от 2 до 10 фото или видео"
	case errors.Is(err, ErrAlbumKind):
		return "В альбом входят только фото и видео"
	case errors.Is(err, ErrTooManyTransfers):
		return "Слишком много передач: дождитесь завершения текущих"
	case errors.Is(err, links.ErrNotLink), errors.Is(err, links.ErrOtherVersion), errors.Is(err, links.ErrMismatch),
		errors.Is(err, links.ErrExpired), errors.Is(err, links.ErrRevoked), errors.Is(err, links.ErrUnreachable),
		errors.Is(err, links.ErrClock), errors.Is(err, links.ErrNoContactLink), errors.Is(err, links.ErrNoInviter),
		errors.Is(err, links.ErrNoCardReach):
		return links.UserMessage(err)
	default:
		if sc, ok := Screen(err); ok {
			return sc.Text
		}
		if r := exit.ReasonOf(err); r != exit.ReasonUnknown {
			return r.Message() // the exit's own refusal, in its fixed words: no target, no address
		}
		return "Не удалось выполнить действие"
	}
}
