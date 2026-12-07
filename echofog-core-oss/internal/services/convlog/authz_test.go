package convlog

// Forged events of a space (1095 GROUP-AUTHZ-AUDIT): for every kind that changes something the whole group sees,
// the owner's event changes it and the same event signed by someone without the right changes nothing.

import (
	"encoding/json"
	"testing"
)

type authzWorld struct {
	t                  *testing.T
	c                  Conv
	rules              testRules
	owner, admin, x, y account
	banned, out, other account
	lo, la, lx, ly     *Log
	base               [][]byte
	msg, poll          EventID
}

func newAuthz(t *testing.T) *authzWorld {
	t.Helper()
	w := &authzWorld{t: t, c: Group("authz"), owner: newAccount(t), admin: newAccount(t), x: newAccount(t), y: newAccount(t),
		banned: newAccount(t), out: newAccount(t), other: newAccount(t)}
	w.rules = testRules{founder: w.owner.id}
	w.lo, w.la = groupReplica(t, w.owner, w.rules), groupReplica(t, w.admin, w.rules)
	w.lx, w.ly = groupReplica(t, w.x, w.rules), groupReplica(t, w.y, w.rules)
	w.spread(member(t, w.lo, w.c, roster(w.owner, "owner", w.admin, "admin", w.x, "member", w.y, "member", w.banned, "member")))
	w.spread(member(t, w.lo, w.c, &MemberBody{Action: MemberBan, Member: w.banned.pub}))
	raw, id := say(t, w.ly, w.c, "y says")
	w.msg = id
	w.spread(raw)
	raw, id, err := w.ly.AppendPoll(w.c, "", PollSpec{Question: "q", Options: []string{"a", "b"}}, EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	w.poll = id
	w.spread(raw)
	return w
}

func (w *authzWorld) spread(raw []byte) {
	w.base = append(w.base, raw)
	for _, l := range []*Log{w.lo, w.la, w.lx, w.ly} {
		_, _, _ = l.Ingest(w.c, raw)
		l.RebuildIfNeeded(w.c)
	}
}

// receiver is a device that got what happened so far and then the events in extra.
func (w *authzWorld) receiver(extra ...[]byte) *Log {
	l := groupReplica(w.t, newAccount(w.t), w.rules)
	for _, raw := range append(append([][]byte{}, w.base...), extra...) {
		_, _, _ = l.Ingest(w.c, raw)
		l.RebuildIfNeeded(w.c)
	}
	return l
}

// state is everything of the group that its members see and an event could change.
func (w *authzWorld) state(l *Log) string {
	c := w.c
	msgs, _, err := l.History(c, "", 100)
	if err != nil {
		w.t.Fatal(err)
	}
	meta, _ := l.GroupMeta(c)
	look, _ := l.GroupLook(c)
	var timeouts []int64
	for _, a := range []account{w.owner, w.admin, w.x, w.y} {
		timeouts = append(timeouts, l.TimeoutOf(c, a.id))
	}
	b, err := json.Marshal([]any{msgs, l.Members(c), l.Banned(c), l.Roles(c), l.Invites(c), l.Channels(c), l.Closed(c),
		l.GroupPhoto(c), meta, look, l.SoundSet(c), l.PixelWallOf(c), timeouts})
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

// resign is the event raw says, signed by the author of l instead, as a changed program would.
func (w *authzWorld) resign(l *Log, raw []byte) []byte {
	e, _, err := Decode(raw)
	if err != nil {
		w.t.Fatal(err)
	}
	d := Draft{Kind: e.Kind, Body: e.Body, Ext: e.Ext}
	copy(d.Target[:], e.Target)
	copy(d.Thread[:], e.Thread)
	out, _, err := l.AppendKept(w.c, d)
	if err != nil {
		w.t.Fatalf("a changed program signs kind %d: %v", e.Kind, err)
	}
	return out
}

func authzMember(b func(w *authzWorld) *MemberBody) func(*authzWorld) ([]byte, EventID, error) {
	return func(w *authzWorld) ([]byte, EventID, error) {
		return w.lo.AppendKept(w.c, Draft{Kind: KindMember, Body: encodeBody(b(w))})
	}
}

// The events a plain member has no right to, as the owner writes them.
var authzForged = map[string]func(*authzWorld) ([]byte, EventID, error){
	"roster":          authzMember(func(w *authzWorld) *MemberBody { return roster(w.x, "owner") }),
	"join of another": authzMember(func(w *authzWorld) *MemberBody { return &MemberBody{Action: MemberJoin, Member: w.other.pub} }),
	"role": authzMember(func(w *authzWorld) *MemberBody {
		return &MemberBody{Action: MemberRole, Member: w.x.pub, Role: "admin"}
	}),
	"remove": authzMember(func(w *authzWorld) *MemberBody { return &MemberBody{Action: MemberRemove, Member: w.y.pub} }),
	"ban":    authzMember(func(w *authzWorld) *MemberBody { return &MemberBody{Action: MemberBan, Member: w.y.pub} }),
	"unban":  authzMember(func(w *authzWorld) *MemberBody { return &MemberBody{Action: MemberUnban, Member: w.banned.pub} }),
	"define role": authzMember(func(w *authzWorld) *MemberBody {
		return &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "mine", Rank: 5, Perms: PermSend}}
	}),
	"invite with a role": authzMember(func(w *authzWorld) *MemberBody {
		return &MemberBody{Action: MemberInvite, Invite: &InviteDef{N: "0123456789abcdef0123456789abcdef", Exp: 4102444800, Role: "admin"}}
	}),
	"timeout": func(w *authzWorld) ([]byte, EventID, error) {
		return w.lo.AppendTimeout(w.c, w.y.pub, 4102444800, w.lo.AuthorSeq(w.c, w.y.id))
	},
	"edit of another": func(w *authzWorld) ([]byte, EventID, error) {
		// the owner may not either: the control is the author
		return w.ly.AppendEdit(w.c, w.msg, "changed")
	},
	"delete of another": func(w *authzWorld) ([]byte, EventID, error) { return w.lo.AppendDelete(w.c, w.msg) },
	"pin":               func(w *authzWorld) ([]byte, EventID, error) { return w.lo.AppendPin(w.c, w.msg, true) },
	"channel": func(w *authzWorld) ([]byte, EventID, error) {
		return w.lo.AppendChannel(w.c, ChannelSpec{ID: "news", Name: "news"})
	},
	"close": func(w *authzWorld) ([]byte, EventID, error) { return w.lo.AppendClose(w.c) },
	"photo": func(w *authzWorld) ([]byte, EventID, error) { return w.lo.AppendGroupPhoto(w.c, pngHdr(64, 64, 200)) },
	"sound": func(w *authzWorld) ([]byte, EventID, error) {
		return w.lo.AppendSound(w.c, "🎉", opusFile(900, 312, 3000))
	},
	"name": func(w *authzWorld) ([]byte, EventID, error) { return w.lo.AppendGroupMeta(w.c, "mine", "") },
	"look": func(w *authzWorld) ([]byte, EventID, error) {
		return w.lo.AppendGroupLook(w.c, []byte(`{"v":1,"name":"x"}`), nil)
	},
	"thread title":            func(w *authzWorld) ([]byte, EventID, error) { return w.lo.AppendThreadTitle(w.c, w.msg, "mine") },
	"close of another's poll": func(w *authzWorld) ([]byte, EventID, error) { return w.ly.AppendPollClose(w.c, w.poll) },
	"pixel settings": func(w *authzWorld) ([]byte, EventID, error) {
		return w.lo.AppendPixelSettings(w.c, PixelSettings{Enabled: true, Width: 16, Height: 16, IntervalSecs: 60})
	},
}

func TestForgedEventsChangeNothing(t *testing.T) {
	for name, write := range authzForged {
		t.Run(name, func(t *testing.T) {
			w := newAuthz(t)
			good, _, err := write(w)
			if err != nil {
				t.Fatalf("the one with the right writes: %v", err)
			}
			before := w.state(w.receiver())
			if w.state(w.receiver(good)) == before && name != "roster" { // a second roster never counts, the founder's neither
				t.Fatal("the control changes nothing: the case checks nothing")
			}
			for who, l := range map[string]*Log{"a member": w.lx, "a stranger": groupReplica(t, w.out, w.rules)} {
				bad := w.resign(l, good)
				if got := w.state(w.receiver(bad)); got != before {
					t.Errorf("forged by %s it counts:\n%s\n%s", who, before, got)
				}
			}
		})
	}
}

// An admin whose rights went writes from a copy that has not heard of it, so their event stands earlier in the log
// than their removal. Whichever of the two a device gets first, it does not count, and every device ends the same.
func TestWhatAnAdminWritesAfterTheyLostTheRightDoesNotCount(t *testing.T) {
	losses := map[string]func(w *authzWorld) *MemberBody{
		"removed": func(w *authzWorld) *MemberBody { return &MemberBody{Action: MemberRemove, Member: w.admin.pub} },
		"banned":  func(w *authzWorld) *MemberBody { return &MemberBody{Action: MemberBan, Member: w.admin.pub} },
		"demoted": func(w *authzWorld) *MemberBody {
			return &MemberBody{Action: MemberRole, Member: w.admin.pub, Role: "member"}
		},
	}
	acts := []string{"ban", "remove", "delete of another", "channel", "role"}
	for how, loss := range losses {
		for _, act := range acts {
			t.Run(how+" then "+act, func(t *testing.T) {
				w := newAuthz(t)
				var late []byte
				switch act {
				case "ban":
					late = member(t, w.la, w.c, &MemberBody{Action: MemberBan, Member: w.y.pub})
				case "remove":
					late = member(t, w.la, w.c, &MemberBody{Action: MemberRemove, Member: w.y.pub})
				case "role":
					late = member(t, w.la, w.c, &MemberBody{Action: MemberRole, Member: w.y.pub, Role: "subscriber"})
				default:
					var good []byte
					var err error
					switch act {
					case "delete of another":
						good, _, err = w.la.AppendDelete(w.c, w.msg)
					case "channel":
						good, _, err = w.la.AppendChannel(w.c, ChannelSpec{ID: "late", Name: "late"})
					}
					if err != nil {
						t.Fatal(err)
					}
					late = good
				}
				gone := member(t, w.lo, w.c, loss(w))
				want := w.state(w.receiver(gone))
				for order, got := range map[string]*Log{"loss first": w.receiver(gone, late), "act first": w.receiver(late, gone)} {
					if act == "delete of another" && order == "act first" {
						continue // open (partition_test.go, case 6): a deletion erases the body at once
					}
					if s := w.state(got); s != want {
						t.Errorf("%s: it counts:\n%s\n%s", order, want, s)
					}
				}
			})
		}
	}
}

// A thread title may arrive before the message it names (sync gives the authors in any order). Only the title of the
// message's author, or of who moderates, counts, whatever came first.
func TestThreadTitleThatComesBeforeItsMessage(t *testing.T) {
	w := newAuthz(t)
	rawMsg, msg := say(t, w.ly, w.c, "another of y")
	if _, _, err := w.lx.Ingest(w.c, rawMsg); err != nil {
		t.Fatal(err)
	}
	title := func(l *Log, text string) []byte {
		raw, _, err := l.AppendKept(w.c, Draft{Kind: KindThread, Target: msg, Body: encodeBody(&ThreadBody{Title: text})})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	forged := title(groupReplicaOf(w, w.x), "x names it")
	for order, l := range map[string]*Log{"title first": w.receiver(forged, rawMsg), "message first": w.receiver(rawMsg, forged)} {
		if m, _ := l.Message(w.c, msg); m.ThreadTitle != "" {
			t.Errorf("%s: a member named another's thread: %q", order, m.ThreadTitle)
		}
	}
	if _, _, err := w.la.Ingest(w.c, rawMsg); err != nil {
		t.Fatal(err)
	}
	mine, mods := title(w.ly, "y names it"), title(w.la, "the admin names it")
	for name, c := range map[string]struct {
		raws [][]byte
		want string
	}{
		"author, title first":    {[][]byte{mine, rawMsg}, "y names it"},
		"moderator, title first": {[][]byte{mods, rawMsg}, "the admin names it"},
		"forged over the author": {[][]byte{mine, forged, rawMsg}, "y names it"},
	} {
		if m, _ := w.receiver(c.raws...).Message(w.c, msg); m.ThreadTitle != c.want {
			t.Errorf("%s: %q, want %q", name, m.ThreadTitle, c.want)
		}
	}
}

// groupReplicaOf is another device of a, which has the group as it was.
func groupReplicaOf(w *authzWorld, a account) *Log {
	l := groupReplica(w.t, a, w.rules)
	for _, raw := range w.base {
		_, _, _ = l.Ingest(w.c, raw)
		l.RebuildIfNeeded(w.c)
	}
	return l
}

// A right may also be taken by redefining the role, which names no events as seen: what the holder writes from a
// copy that has not heard still counts.
func TestARightTakenByRedefiningTheRole(t *testing.T) {
	t.Skip("1095, БЛОК: a role definition cuts nothing (cutoff.go cutsFrom); needs a rule from the architect")
	w := newAuthz(t)
	late := member(t, w.la, w.c, &MemberBody{Action: MemberBan, Member: w.y.pub})
	narrowed := member(t, w.lo, w.c, &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "admin", Perms: PermSend}})
	want := w.state(w.receiver(narrowed))
	for order, l := range map[string]*Log{"loss first": w.receiver(narrowed, late), "act first": w.receiver(late, narrowed)} {
		if got := w.state(l); got != want {
			t.Errorf("%s: it counts", order)
		}
	}
}

// A channel may forbid a moderator to delete in it. A deletion that comes before its message is weighed without
// the channel, so one device takes it and another does not.
func TestADeletionThatComesBeforeItsMessageInAClosedChannel(t *testing.T) {
	t.Skip("1095, БЛОК: eventChannel (overrides.go) does not know the channel of a target that has not come")
	w := newAuthz(t)
	ch, _, err := w.lo.AppendChannel(w.c, ChannelSpec{ID: "quiet", Name: "quiet",
		Overrides: []Override{{Role: "admin", Deny: PermDelete}}})
	if err != nil {
		t.Fatal(err)
	}
	w.spread(ch)
	rawMsg, msg, err := w.ly.AppendMessageIn(w.c, "quiet", "stays", 0, "", EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	del, _, err := w.la.AppendKept(w.c, Draft{Kind: KindDelete, Target: msg})
	if err != nil {
		t.Fatal(err)
	}
	for order, l := range map[string]*Log{"delete first": w.receiver(del, rawMsg), "message first": w.receiver(rawMsg, del)} {
		if m, ok := l.Message(w.c, msg); !ok || m.Deleted || m.Text != "stays" {
			t.Errorf("%s: %+v", order, m)
		}
	}
}

// A view stored before the names were kept per writer still shows its thread name.
func TestThreadTitleOfAStoredViewStays(t *testing.T) {
	var v View
	if err := json.Unmarshal([]byte(`{"id":"x","thread_title":{"l":1,"a":"b","x":"old"}}`), &v); err != nil {
		t.Fatal(err)
	}
	if got := v.threadTitle(); got != "old" {
		t.Fatalf("thread title = %q", got)
	}
}
