package chat

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// A letter to a member names its sender's device list by hash (services.md 4.2.2); who has not got the list
// asks for it.

// newStrangePair is a pair whose receiver has not got the sender's list.
func newStrangePair(t *testing.T) *memberPair {
	t.Helper()
	p := newMemberPair(t)
	list, err := p.self.Devices(p.now)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(list)
	if err := p.inbox.Seen.Delete([]byte(memberListKey + listID(keys.New(keys.Ed25519, p.pub[:]).ID(), sum[:]))); err != nil {
		t.Fatal(err)
	}
	return p
}

func page() *chatpb.PersonalMessageProto {
	return &chatpb.PersonalMessageProto{ConvSync: []byte("page")}
}

// listLetter is a letter that carries the list whole: a request for it or the answer to one.
func (p *memberPair) listLetter(t *testing.T, want []byte) []byte {
	t.Helper()
	env, err := SealMemberWithList(p.self, p.to, memberContent(t, &chatpb.PersonalMessageProto{Control: &chatpb.Control{
		Kind: &chatpb.Control_Devices{Devices: &chatpb.DevicesAsk{Want: want}}}}), p.now)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestALetterOfAnUnknownListWaitsForTheListAndIsThenTaken(t *testing.T) {
	p := newStrangePair(t)
	env := p.letter(t, page())
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || ack || len(p.sink.got) != 0 {
		t.Fatalf("a letter whose list is unknown: mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
	asks := p.inbox.Due(p.now)
	if len(asks) != 1 || asks[0].Pub != p.pub || len(asks[0].Want) != 32 {
		t.Fatalf("asked: %+v", asks)
	}
	if mine, ack := p.inbox.Take(context.Background(), p.listLetter(t, nil)); !mine || !ack {
		t.Fatalf("the answer: mine %v ack %v", mine, ack)
	}
	if len(p.sink.got) != 1 || string(p.sink.got[0].GetConvSync()) != "page" {
		t.Fatalf("the letter that waited: handed over %d", len(p.sink.got))
	}
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack || len(p.sink.got) != 1 {
		t.Errorf("its box again: mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
	// the list is known now: the next letter is taken at once
	if mine, ack := p.inbox.Take(context.Background(), p.letter(t, page())); !mine || !ack || len(p.sink.got) != 2 {
		t.Errorf("a later letter: mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
}

func TestAListIsAskedThreeTimesAndTheLetterStaysWithItsAnchor(t *testing.T) {
	p := newStrangePair(t)
	env := p.letter(t, page())
	p.inbox.Take(context.Background(), env)
	start, asked := p.now, 0
	for s := 0; s < 120; s += 5 {
		p.now = start.Add(time.Duration(s) * time.Second)
		asked += len(p.inbox.Due(p.now))
		if _, ack := p.inbox.Take(context.Background(), env); ack {
			t.Fatalf("given up after %d s", s)
		}
	}
	if asked != 3 {
		t.Errorf("asked %d times, want 3", asked)
	}
	p.now = start.Add(121 * time.Second)
	if n := len(p.inbox.Due(p.now)); n != 0 {
		t.Errorf("asked again after two minutes: %d", n)
	}
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || ack || len(p.inbox.Due(p.now)) != 0 {
		t.Errorf("after two minutes: mine %v ack %v", mine, ack)
	}
	// the list comes at last, and the anchor offers the letter again
	p.inbox.Take(context.Background(), p.listLetter(t, nil))
	if mine, ack := p.inbox.Take(context.Background(), env); !mine || !ack || len(p.sink.got) != 1 {
		t.Errorf("with the list: mine %v ack %v, handed over %d", mine, ack, len(p.sink.got))
	}
}

func TestNobodyAsksForTheListOfAStranger(t *testing.T) {
	p := newStrangePair(t)
	p.sink.member = false
	if mine, ack := p.inbox.Take(context.Background(), p.letter(t, page())); !mine || !ack {
		t.Fatalf("mine %v ack %v", mine, ack)
	}
	if asks := p.inbox.Due(p.now); len(asks) != 0 {
		t.Errorf("asked a stranger: %+v", asks)
	}
}

// A request is answered with the list, and not again for a while: it is not a way to make a node send.
func TestARequestForTheListIsAnsweredOnceInAWhile(t *testing.T) {
	p := newMemberPair(t)
	for range 3 {
		p.inbox.Take(context.Background(), p.listLetter(t, make([]byte, 32)))
	}
	if out := p.inbox.Due(p.now); len(out) != 1 || out[0].Pub != p.pub || out[0].Want != nil || !out[0].Answer {
		t.Fatalf("answers: %+v", out)
	}
	p.now = p.now.Add(time.Minute)
	p.inbox.Take(context.Background(), p.listLetter(t, make([]byte, 32)))
	if out := p.inbox.Due(p.now); len(out) != 1 {
		t.Errorf("a request a minute later: %+v", out)
	}
}
