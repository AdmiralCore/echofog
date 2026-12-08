package mobile

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/mobile/internal/bridge"
)

func (a *appCallbacks) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.events)
}

// The names of the desktop's App the screens of login, contacts and direct chats call (E19-2d), with the
// number of arguments each takes. A new name is a reviewed change, so the list is written here too.
var screenNames = map[string]int{
	// login
	"AutoUnlock": 0, "GetProfiles": 0, "SelectProfile": 1, "IsRegistered": 0, "StartNode": 0, "GetMyID": 0,
	"GetMyPubKey": 0, "GetProtocol": 0,
	// the network
	"GetNetworkStatus": 0, "GetAccessStatus": 0, "GetDeviceState": 0, "GetDevices": 0, "LinkDeviceScan": 1, "LinkDeviceConfirm": 3, "MakeDevicePrimary": 0, "TakeOverAccount": 1, "RevokeDevice": 1, "WipeRevokedDevice": 0, "ParseInvite": 1, "JoinInvite": 1,
	// contacts
	"GetContacts": 0, "GetContactLink": 0, "AddContactByKey": 2, "DeleteContact": 1, "SetContactProfile": 3, "BlockPeer": 1,
	"UnblockPeer": 1, "GetBlockedPeers": 0, "AcceptMessageRequest": 2, "DismissMessageRequest": 1, "ContactSafety": 1,
	"SetContactVerified": 2,
	// chats
	"ChatList": 0, "ChatHistory": 3, "ChatMessage": 2, "ChatSend": 2, "ChatMarkRead": 2, "ChatEdit": 3,
	"ChatDelete": 2, "ChatReact": 4, "ChatPin": 3, "ChatPins": 1, "ChatSearch": 4,
	"ChatPollSend": 2, "ChatPollVote": 3, "ChatPollClose": 2,
	// voice messages (985): the page records, the host gives it the microphone on a press
	"ChatSendVoice": 2, "ChatVoiceClip": 2, "SetVoiceAutoDownload": 1,
	// read receipts, the window's setting
	"GetReadReceipts": 0, "SetReadReceipts": 1,
	// the way into the network
	"GetCountry": 0, "SetCountry": 1, "GetBootstrapNodes": 0, "AddBootstrapNode": 1, "RemoveBootstrapNode": 1,
	"CheckBootstrapNode": 1, "ForgetRemembered": 1,
	// spaces (E19-2f)
	"ListGroups": 0, "CreateGroup": 3, "InspectGroupInvite": 1, "JoinGroup": 1, "RetryPendingJoins": 0, "LeaveGroup": 1,
	"ForgetGroup": 1, "ListGroupMembers": 1, "AddGroupMember": 2, "SetGroupRole": 3, "TransferGroupOwnership": 2,
	"RemoveGroupMember": 3, "UnbanGroupMember": 2, "GroupBans": 1, "GroupTimeout": 3, "GroupRoles": 1,
	"GroupRoleSave": 2, "GroupRoleRemove": 2, "GroupModerationLog": 1, "GroupInvites": 1, "GroupInviteCreate": 2,
	"GroupInviteRevoke": 2, "GroupInviteContacts": 3, "GetGroupInvite": 1, "GroupJoinRequests": 1,
	"GroupJoinDecide": 3, "SaveSpaceMeta": 3, "GroupLook": 1, "SetGroupLook": 3, "GetGroupLookFile": 2,
	"ChatChannels": 1, "ChatChannelSave": 2, "ChatChannelRemove": 2, "ChatChannelMove": 3, "ChatChannelPlace": 3,
	"ChatCategoriesSetup": 3, "ChatMainChannel": 1, "ChatMainChannelSave": 2, "ChatGroupPhoto": 2,
	// what a chat tells the user about (PHONE-NOTIFY-2)
	"AccountCopyOpen": 2, "AccountInvites": 0, "AccountInvitesRevoke": 0,
	"NoticeShowText": 0, "SetNoticeShowText": 1,
	"ChatNotify": 1, "SetChatNotify": 2, "ChatLocalNotices": 1, "ChatMutedUntil": 1, "SetChatMutedUntil": 2,
	// settings, storage, logs and the connection report (PHONE-SETTINGS-1)
	"GetSettings": 0, "SetSettings": 1, "GetStorageUsage": 0, "ClearMediaCache": 0, "SetAutoDownload": 1,
	"SetMediaLimit": 1, "ConnectionReport": 0, "GetLogs": 1, "GetLogsText": 0, "LogUI": 4,
	"ChatThreads": 1, "ChatThread": 4, "ChatThreadTitle": 3, "ChatFollow": 3, "ChatFollowing": 1,
	"ChatAttachments": 1, "RevokeContactLink": 0,
	// nearby contacts (ANDROID-LAN-A)
	"GetLANDiscovery": 0, "SetLANDiscovery": 1, "SetLANNetwork": 1,
	// files (E19-PHONE-FILES-1a); choosing, opening and saving are the host's, not the page's
	"AcceptFile": 1, "DeclineFile": 1, "CancelFile": 1, "ListFileTransfers": 1, "IsRiskyFile": 1,
	// saved messages (PHONE-SAVED-ALBUM-1)
	"ListSavedMessages": 0, "SaveMessage": 1, "UnsaveMessage": 1,
	// user names (names.md): stubs until the core has them
	"NamesState": 0, "NamesClaim": 2, "NamesSetFindable": 1, "NamesRelease": 0, "NamesSearch": 1, "NamesAdd": 3,
	"NamesOfContact": 1, "NamesCheckContact": 1, "NamesSetWeekly": 1,
	// forwarding, drafts, who may write (E19-PHONE-E29-1)
	"ChatForward": 3, "ChatDraftPut": 1, "ChatDrafts": 0, "GetPrivacy": 0, "SetPrivacy": 1,
	// calls of two (E19-CALL-CORE-1)
	"InviteToCall": 1, "DeclineCall": 1, "CallTag": 1, "JoinRoom": 2, "SubmitCallAnswer": 1, "LeaveRoom": 0, "GetCallSlots": 0, "GetCallRoster": 0,
	"RequestCallKeyframe": 1, "RestartCallBridge": 0, "RebuildCallBridge": 0,
	// calls of groups and voice rooms (PHONE-GROUP-CALL-1)
	"StartGroupCall": 1, "StartRoomCall": 2, "ActiveGroupCall": 1, "KeepGroupCallAlive": 3, "KeepRoomCallAlive": 4,
	"EndGroupCall": 2, "EndRoomCall": 3, "LeaveRoomCall": 3, "ChatVoiceRoster": 2,
	// the camera of a call of two (PHONE-VIDEO-CALL-1)
	"GetStreamQualities": 0, "StartStream": 3, "StopScreenShare": 1, "WatchStream": 1, "UnwatchStream": 1,
	// the own profile in the spaces and who may add this account from them
	"SetOwnProfile": 2, "AllowContactFromSpaces": 0, "SetAllowContactFromSpaces": 1, "AddContactFromSpace": 2,
}

func TestTheAllowListIsTheDesktopNames(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	var want []string
	for n := range screenNames {
		want = append(want, n)
	}
	slices.Sort(want)
	if got := cur.methods.Names(); !slices.Equal(got, want) {
		t.Fatalf("the allow list = %v, want %v", got, want)
	}
	// what takes or gives a phrase, a key or a password is not there, and neither is the short screen
	for _, n := range []string{"Register", "Recover", "Login", "Logout", "Lock", "DeleteProfile", "CreateAccount",
		"NewMnemonic", "DeleteGroup", "PickAndSendGroupFile", "GroupFileSave", "PutGroupLookFile", "StartWhisper", "PhoneSelf", "PhoneContacts", "PhoneAddContact", "PhoneContactLink", "PhoneHistory", "PhoneSend"} {
		if _, err := Call(n, `[]`); !errors.Is(err, bridge.ErrNotAllowed) {
			t.Errorf("Call(%s) = %v, want ErrNotAllowed", n, err)
		}
	}
}

// Every name refuses arguments that do not fit before anything runs.
func TestEveryNameRefusesWrongArguments(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	for name, n := range screenNames {
		if _, err := Call(name, `[1,2,3,4,5,6,7]`); !errors.Is(err, bridge.ErrArguments) {
			t.Errorf("%s with too many arguments: %v", name, err)
		}
		if n == 0 {
			continue
		}
		args := "[" + strings.TrimSuffix(strings.Repeat("[1],", n), ",") + "]"
		if _, err := Call(name, args); !errors.Is(err, bridge.ErrArguments) {
			t.Errorf("%s with arguments of a wrong kind: %v", name, err)
		}
	}
}

// What cannot be done answers a text for a person, without the value that was given.
func TestTheNamesAnswerWithATextAPersonCanRead(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	ref := map[string]string{"kind": "dm", "id": strings.Repeat("ab", 32)}
	cases := []struct {
		name string
		args []any
	}{
		{"SelectProfile", []any{"somebody"}},
		{"ParseInvite", []any{"echofog://join?v=2&card=secretvalue"}},
		{"JoinInvite", []any{"echofog://join?v=2&card=secretvalue"}},
		{"AddContactByKey", []any{"secretvalue", "имя"}},
		{"AddContactByKey", []any{"secretvalue", " "}},
		{"AcceptMessageRequest", []any{"secretvalue", "имя"}},
		{"ChatSend", []any{ref, map[string]string{"text": "  "}}},
		{"ChatEdit", []any{ref, "secretvalue", "x"}},
		{"ChatMessage", []any{ref, "secretvalue"}},
	}
	for _, c := range cases {
		_, err := page[any](t, c.name, c.args...)
		if err == nil || err.Error() == "" || strings.Contains(err.Error(), "secretvalue") {
			t.Errorf("%s%v: %v", c.name, c.args, err)
		}
	}
}

// The login screens: the account is made and sealed by the host, so the web view opens it without a password.
func TestTheLoginNamesOpenTheAccountOfTheHost(t *testing.T) {
	startApp(t, t.TempDir(), &fakeCallbacks{}, &xorStore{}, "")
	defer func() { _ = Stop() }()
	if got := must[[]string](t, "GetProfiles"); len(got) != 1 || got[0] != "default" {
		t.Fatalf("GetProfiles = %v", got)
	}
	must[any](t, "SelectProfile", "default")
	if !must[bool](t, "IsRegistered") {
		t.Fatal("the account of the host is not registered")
	}
	a := must[map[string]any](t, "AutoUnlock")
	if a["profile"] != "default" || a["unlocked"] != true || a["reason"] != "" || a["error"] != "" {
		t.Fatalf("AutoUnlock = %v", a)
	}
	must[any](t, "StartNode")
	pub := must[string](t, "GetMyPubKey")
	if raw, err := hex.DecodeString(pub); err != nil || len(raw) != 32 {
		t.Fatalf("GetMyPubKey = %q", pub)
	}
	if id := must[string](t, "GetMyID"); len(id) != 64 || id == pub {
		t.Fatalf("GetMyID = %q", id)
	}
	if p := must[map[string]any](t, "GetProtocol"); p["running"] != float64(2) || p["next"] != float64(2) || p["blocked"] != false {
		t.Fatalf("GetProtocol = %v", p)
	}
	n := must[map[string]any](t, "GetNetworkStatus")
	for _, k := range []string{"peerCount", "bytesRx", "bytesTx", "status", "state", "reason", "sessions"} {
		if _, ok := n[k]; !ok {
			t.Errorf("GetNetworkStatus without %q: %v", k, n)
		}
	}
	if got := must[[]any](t, "ChatList"); got == nil || len(got) != 0 {
		t.Fatalf("ChatList = %v", got)
	}
	if got := must[[]any](t, "GetContacts"); len(got) != 0 {
		t.Fatalf("GetContacts = %v", got)
	}
	if got := must[[]any](t, "GetBlockedPeers"); len(got) != 0 {
		t.Fatalf("GetBlockedPeers = %v", got)
	}
}

type contactView struct {
	PeerID string `json:"peer_id"`
	PubKey string `json:"pub_key"`
	Alias  string `json:"alias"`
}

type rowView struct {
	Ref    app.ChatRef `json:"ref"`
	Unread int         `json:"unread"`
}

type msgView struct {
	ID      string `json:"id"`
	Mine    bool   `json:"mine"`
	Text    string `json:"text"`
	Edited  bool   `json:"edited"`
	Deleted bool   `json:"deleted"`
	ReplyTo string `json:"replyTo"`
	Pinned  bool   `json:"pinned"`
	Kind    string `json:"kind"`
	Poll    *struct {
		Voters  int `json:"voters"`
		Options []struct {
			Count int      `json:"count"`
			By    []string `json:"by"`
		} `json:"options"`
		Mine   []int `json:"mine"`
		Closed bool  `json:"closed"`
	} `json:"poll"`
}

type pageView struct {
	Messages []msgView `json:"messages"`
}

// Contacts and a direct chat through the desktop's names, between a phone and a node behind a listener:
// add, send, reply, read, edit, react, pin, delete, block.
func TestADirectChatThroughTheDesktopNames(t *testing.T) {
	host, line := entryHost(t)
	cb := newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer func() { _ = Stop() }()
	must[any](t, "SetCountry", "de")
	must[any](t, "AddBootstrapNode", line)
	self := call(t, "self", "{}")["node"].(string)
	var own string
	eventually(t, "the phone has a contact link", func() bool {
		st := must[map[string]any](t, "GetAccessStatus")
		own, _ = st["link"].(string)
		return strings.HasPrefix(own, "echofog://")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	theirs, err := host.app.ContactLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hostNode := host.account.NodeID()
	hostHex := hex.EncodeToString(hostNode[:])
	info := must[map[string]any](t, "ParseInvite", theirs.URL)
	if info["peerId"] != hostHex {
		t.Fatalf("ParseInvite = %v, want %s", info, hostHex)
	}
	c := must[contactView](t, "AddContactByKey", " "+theirs.URL+"\n", "Друг")
	if c.PeerID != hostHex || c.Alias != "Друг" {
		t.Fatalf("added %+v", c)
	}
	if got := must[[]contactView](t, "GetContacts"); len(got) != 1 || got[0].PeerID != hostHex {
		t.Fatalf("contacts = %+v", got)
	}
	must[any](t, "SetContactProfile", hostHex, "Хозяин", "")
	ref := map[string]string{"kind": "dm", "id": hostHex}
	if _, err := host.app.AddByLink(ctx, own); err != nil {
		t.Fatal(err)
	}
	sent := must[msgView](t, "ChatSend", ref, map[string]string{"text": "с телефона"})
	theirRef := app.ChatRef{Kind: "dm", ID: self}
	has := func(text string) func() bool {
		return func() bool {
			p, err := host.app.ChatHistory(ctx, theirRef, "", 20)
			return err == nil && slices.ContainsFunc(p.Messages, func(m convlog.Message) bool { return m.Text == text && !m.Mine })
		}
	}
	eventually(t, "the phone's message arrives", has("с телефона"))
	if _, err := host.app.ChatSend(ctx, theirRef, app.SendReq{Text: "ответ"}); err != nil {
		t.Fatal(err)
	}
	var back msgView
	eventually(t, "the answer is in the history", func() bool {
		p := must[pageView](t, "ChatHistory", ref, "", 50)
		for _, m := range p.Messages {
			if m.Text == "ответ" && !m.Mine {
				back = m
				return true
			}
		}
		return false
	})
	rows := must[[]rowView](t, "ChatList")
	if len(rows) != 1 || rows[0].Ref.ID != hostHex || rows[0].Unread != 1 {
		t.Fatalf("ChatList = %+v", rows)
	}
	// the window is told by a signal, with no text; it reads the data by the call
	eventually(t, "a signal of the chat", func() bool {
		return slices.ContainsFunc(cb.all(), func(e string) bool {
			return strings.Contains(e, `"event":"conv:change"`) && strings.Contains(e, hostHex)
		})
	})
	for _, e := range cb.all() {
		if strings.Contains(e, "ответ") || strings.Contains(e, "с телефона") {
			t.Fatalf("an event carries a text: %s", e)
		}
	}
	must[any](t, "ChatMarkRead", ref, back.ID)
	if rows := must[[]rowView](t, "ChatList"); rows[0].Unread != 0 {
		t.Fatalf("after ChatMarkRead: %+v", rows)
	}
	reply := must[msgView](t, "ChatSend", ref, map[string]string{"text": "реплика", "replyTo": back.ID})
	if reply.ReplyTo != back.ID {
		t.Fatalf("reply = %+v", reply)
	}
	must[any](t, "ChatEdit", ref, sent.ID, "правка")
	if m := must[msgView](t, "ChatMessage", ref, sent.ID); m.Text != "правка" || !m.Edited {
		t.Fatalf("after ChatEdit: %+v", m)
	}
	must[any](t, "ChatReact", ref, back.ID, "👍", true)
	must[any](t, "ChatPin", ref, back.ID, true)
	// a poll: made, voted on (the latest vote replaces the earlier) and closed
	poll := must[msgView](t, "ChatPollSend", ref, map[string]any{"question": "куда?", "options": []string{"а", "б"}})
	if poll.Kind != "poll" || poll.Poll == nil || len(poll.Poll.Options) != 2 {
		t.Fatalf("ChatPollSend = %+v", poll)
	}
	must[any](t, "ChatPollVote", ref, poll.ID, []int{0})
	must[any](t, "ChatPollVote", ref, poll.ID, []int{1})
	if m := must[msgView](t, "ChatMessage", ref, poll.ID); m.Poll.Voters != 1 || m.Poll.Options[0].Count != 0 || m.Poll.Options[1].Count != 1 || len(m.Poll.Mine) != 1 || m.Poll.Mine[0] != 1 {
		t.Fatalf("after the votes: %+v", m.Poll)
	}
	must[any](t, "ChatPollClose", ref, poll.ID)
	if m := must[msgView](t, "ChatMessage", ref, poll.ID); !m.Poll.Closed {
		t.Fatalf("after ChatPollClose: %+v", m.Poll)
	}
	if p := must[[]msgView](t, "ChatPins", ref); len(p) != 1 || p[0].ID != back.ID {
		t.Fatalf("ChatPins = %+v", p)
	}
	must[any](t, "ChatDelete", ref, sent.ID)
	if m := must[msgView](t, "ChatMessage", ref, sent.ID); !m.Deleted {
		t.Fatalf("after ChatDelete: %+v", m)
	}
	must[any](t, "BlockPeer", hostHex)
	if got := must[[]map[string]any](t, "GetBlockedPeers"); len(got) != 1 {
		t.Fatalf("blocked = %v", got)
	}
	must[any](t, "UnblockPeer", hostHex)
	must[any](t, "DeleteContact", hostHex)
	if got := must[[]contactView](t, "GetContacts"); len(got) != 0 {
		t.Fatalf("after DeleteContact: %+v", got)
	}
	// the state of the way in: the window is told, then reads it
	eventually(t, "a signal of the link", func() bool {
		return slices.ContainsFunc(cb.all(), func(e string) bool { return strings.Contains(e, `"event":"v2:link"`) })
	})
}
