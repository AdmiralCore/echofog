package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// ---- the registry itself (CALL-EVENTS-1) ---------------------------------------------------------------------

func TestTheRegistryHasTheThrowAndEveryTypeIsWellFormed(t *testing.T) {
	if builtinEvents.types["throw"] == nil {
		t.Fatal("the throw of MSG-FUN-7 is not in the registry")
	}
	for kind, et := range builtinEvents.types {
		if et.Kind != kind {
			t.Errorf("%s: filed under %q", et.Kind, kind)
		}
		if !et.NeverJournal {
			t.Errorf("%s: an ephemeral event that may reach the log", kind)
		}
		if et.Size <= 0 || et.Size > maxCallWire {
			t.Errorf("%s: size limit %d, want 1..%d", kind, et.Size, maxCallWire)
		}
		if et.Burst < 1 || et.Window <= 0 {
			t.Errorf("%s: rate %d per %v", kind, et.Burst, et.Window)
		}
		if et.Switch != "" && !builtinEvents.knownSwitch(et.Switch) {
			t.Errorf("%s: switch %q is not a room switch", kind, et.Switch)
		}
	}
}

func TestTheLimiterAllowsTheBurstAndThenWaitsForTheWindow(t *testing.T) {
	l := newEventLimiter()
	now := time.Unix(1_800_000_000, 0)
	// a modified sender: ten times the rate of three per five seconds
	ok := 0
	for i := 0; i < 30; i++ {
		if l.admit("room\x00throw\x00a", 3, 5*time.Second, now) {
			ok++
		}
	}
	if ok != 3 {
		t.Fatalf("%d of 30 events in one instant admitted, want the burst of 3", ok)
	}
	// another sender has a counter of its own
	if !l.admit("room\x00throw\x00b", 3, 5*time.Second, now) {
		t.Fatal("one sender held another back")
	}
	// the window passes: the sender may send again
	if !l.admit("room\x00throw\x00a", 3, 5*time.Second, now.Add(5*time.Second)) {
		t.Fatal("a counter whose window had passed still refused")
	}
}

func TestTheLimiterKeepsABoundedNumberOfCounters(t *testing.T) {
	l := newEventLimiter()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 4*maxEventCounters; i++ {
		l.admit(fmt.Sprintf("room\x00throw\x00sender-%d", i), 1, 3*time.Second, now)
	}
	if n := l.size(); n > maxEventCounters {
		t.Fatalf("%d counters held, the bound is %d", n, maxEventCounters)
	}
	// counters whose window has passed make room again
	later := now.Add(10 * time.Second)
	if !l.admit("room\x00throw\x00fresh", 1, 3*time.Second, later) {
		t.Fatal("a new sender was refused although every old counter had expired")
	}
	if n := l.size(); n > maxEventCounters {
		t.Fatalf("%d counters held after expiry, the bound is %d", n, maxEventCounters)
	}
}

// ---- the decoders face the wire ------------------------------------------------------------------------------

// FuzzParseCallWire feeds the parser and the decoders of every type with arbitrary messages. Whatever
// they get, they do not panic, and what they accept is within the limits of the spec.
func FuzzParseCallWire(f *testing.F) {
	for _, seed := range []string{
		`{"v":1,"k":"throw","g":"g","r":"room","c":"c1","t":"tomato","p":"` + hex64() + `"}`,
		`{"v":1,"k":"alive","g":"g","r":"room","c":"c1","s":{"throw":false,"x":1,"y":[1]}}`,
		`{"v":1,"k":"rcfg","g":"g","r":"room","c":"c1","s":{"throw":true}}`,
		`{"v":1,"k":"tcfg","g":"g","r":"room","c":"c1","x":false}`,
		`{"v":1,"k":"doodle9","g":"g","r":"room","c":"c1","e":{"a":[1,2,3]}}`,
		`{"v":1,"k":"dice","g":"g","r":"room","c":"c1","e":{"ph":"open","i":"` + strings.Repeat("a", 32) + `","n":6}}`,
		`{"v":1,"k":"dice","g":"g","r":"room","c":"c1","e":{"ph":"close","i":"` + strings.Repeat("a", 32) + `","p":["` + strings.Repeat("a", 32) + `","` + strings.Repeat("b", 32) + `"]}}`,
		`{"v":1,"k":"dice","g":"g","r":"room","c":"c1","e":{"ph":"reveal","o":"` + hex64() + `","i":"` + strings.Repeat("a", 32) + `","s":"` + hex64() + `","m":""}}`,
		`{"v":2,"k":"throw"}`, `{`, ``, `null`, `[]`,
		`{"v":1,"k":"alive","g":"g","c":"c1","wv":1,"wk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}`, // whisper members
		`{"v":1,"k":"call","g":"g","c":"c1","Wk":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","wv":"x"}`,
	} {
		f.Add(callPrefix + seed)
	}
	f.Fuzz(func(t *testing.T, md string) {
		w, et, ok := parseCallWire(builtinEvents, md)
		if !ok {
			return
		}
		if len(md) > maxCallWire || w.V != 1 || w.C == "" || len(w.C) > maxCallID {
			t.Fatalf("accepted a message outside the spec: %q", md)
		}
		if et != nil {
			if len(md) > et.Size {
				t.Fatalf("accepted %d bytes for a type of %d", len(md), et.Size)
			}
			if p, ok := et.Decode(&w); ok {
				ev := GroupEvent{Kind: et.Screen}
				et.Fill(&ev, p)
				if ev.Kind != et.Screen || ev.Group != "" || ev.From != "" {
					t.Fatalf("the filler of %s changed more than the payload: %+v", et.Kind, ev)
				}
			}
		}
		// switches never keep a name the registry does not know, whatever the message says
		b := &callBook{}
		applied, _ := b.applySwitches(builtinEvents, "k", w.S)
		for n := range applied {
			if !builtinEvents.knownSwitch(n) {
				t.Fatalf("kept the switch %q", n)
			}
		}
		if len(applied) > maxSwitchNames {
			t.Fatalf("applied %d switches", len(applied))
		}
	})
}

func hex64() string {
	const h = "0123456789abcdef"
	b := make([]byte, 64)
	for i := range b {
		b[i] = h[i%16]
	}
	return string(b)
}

// ---- what the receiver pays for a flood ------------------------------------------------------------------------

var benchWire = callPrefix + `{"v":1,"k":"throw","g":"g","r":"room","c":"call_0123456789abcdef","t":"tomato","p":"` + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + `"}`

// BenchmarkCallEventParse is the cost of reading one event off the wire and running its decoder.
func BenchmarkCallEventParse(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		w, et, ok := parseCallWire(builtinEvents, benchWire)
		if !ok || et == nil {
			b.Fatal("not parsed")
		}
		if _, ok := et.Decode(&w); !ok {
			b.Fatal("not decoded")
		}
	}
}

// BenchmarkLimiterAdmit is the cost of judging one event of a sender that sends ten times its rate: nine
// of ten are refused, and the counters do not grow.
func BenchmarkLimiterAdmit(b *testing.B) {
	l := newEventLimiter()
	now := time.Unix(1_800_000_000, 0)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		l.admit("room\x00throw\x00sender", 1, 3*time.Second, now.Add(time.Duration(i)*300*time.Millisecond))
	}
	if l.size() != 1 {
		b.Fatalf("%d counters", l.size())
	}
}

// FuzzOverlayDecoders feeds the payloads of scrawls and comments with arbitrary bytes. What the decoders
// accept is inside the spec: at most 24 points on the frame grid, a comment of 1..60 characters on one line.
func FuzzOverlayDecoders(f *testing.F) {
	for _, seed := range []string{
		`{"w":2,"p":"AAEA"}`, `{"w":9,"p":"AAEA"}`, `{"w":2,"p":""}`, `[]`, `null`, `{}`,
		`{"text":"привет","tone":"shout"}`, `{"text":"a‮b"}`, `{"text":"` + string(make([]byte, 0)) + `"}`, `{"text":123}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		w := callWire{E: raw}
		if p, ok := decodeScrawl(&w); ok {
			if p.Scrawl == nil || len(p.Scrawl.Points) < 1 || len(p.Scrawl.Points) > scrawlMaxPoints || p.Scrawl.Width < 1 || p.Scrawl.Width > scrawlMaxWidth {
				t.Fatalf("accepted a segment outside the spec: %+v", p.Scrawl)
			}
			for _, pt := range p.Scrawl.Points {
				if pt.X < 0 || pt.X >= scrawlGrid || pt.Y < 0 || pt.Y >= scrawlGrid || pt.T < 0 || pt.T > scrawlMaxT {
					t.Fatalf("a point outside the frame: %+v", pt)
				}
			}
		}
		if p, ok := decodeDanmaku(&w); ok {
			if _, ok := danmakuText(p.Danmaku.Text); !ok || p.Danmaku.Tone != "" && !toneCodes[p.Danmaku.Tone] {
				t.Fatalf("accepted a comment outside the spec: %+v", p.Danmaku)
			}
		}
	})
}

// BenchmarkOverlayDecode is the cost of reading one scrawl segment (12 points) and one running comment off the wire.
func BenchmarkOverlayDecode(b *testing.B) {
	pts := make([]chatpb.DoodlePoint, 12)
	for i := range pts {
		pts[i] = chatpb.DoodlePoint{T: int64(i * 60), X: 100 + i*200, Y: 2000 + i*30, Pressure: 128}
	}
	scrawl := callWire{E: []byte(`{"w":2,"p":"` + chatpb.EncodeDoodlePoints(pts) + `"}`)}
	comment := callWire{E: []byte(`{"text":"это был бой","tone":"shout"}`)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := decodeScrawl(&scrawl); !ok {
			b.Fatal("scrawl")
		}
		if _, ok := decodeDanmaku(&comment); !ok {
			b.Fatal("comment")
		}
	}
}

// FuzzNoteWhisper: whatever an announcement says, the book keeps a whisper key only for a member that announced
// version 1 with a key of exactly 32 bytes.
func FuzzNoteWhisper(f *testing.F) {
	f.Add(callPrefix+`{"v":1,"k":"alive","g":"g","c":"c1","wv":1,"wk":"`+wkOf(4)+`"}`, int64(10))
	f.Add(callPrefix+`{"v":1,"k":"alive","g":"g","c":"c1","wv":1,"wk":"short"}`, int64(1))
	f.Add(callPrefix+`{"v":1,"k":"alive","g":"g","c":"c1","wv":2}`, int64(0))
	f.Fuzz(func(t *testing.T, md string, ts int64) {
		w, _, ok := parseCallWire(builtinEvents, md)
		if !ok {
			return
		}
		a := &App{}
		g := &gcall{}
		a.noteWhisper(g, &w, "member", ts, false)
		a.noteWhisper(g, &w, "member", ts-1, false) // an older copy never changes what the newer left
		if k, have := g.whisper["member"]; have {
			if w.WV != whisperVersion {
				t.Fatalf("a key was kept for version %d", w.WV)
			}
			if _, good := decodeWK(w.WK); !good || k.ts != ts {
				t.Fatalf("a malformed key was kept: %q", w.WK)
			}
		}
	})
}
