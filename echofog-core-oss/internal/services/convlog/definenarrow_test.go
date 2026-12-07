package convlog

// 1144: a role definition that narrows a role takes back what needs the permissions it took, and nothing
// else.

import (
	"slices"
	"testing"
)

func TestANarrowingDefinitionTakesOnlyWhatItTook(t *testing.T) {
	w := newAuthz(t)
	define := func(perms uint32) []byte {
		return member(t, w.lo, w.c, &MemberBody{Action: MemberDefine, Def: &RoleDef{Id: "admin", Perms: perms}})
	}
	w.spread(define(PermSend | PermPin | PermDelete))
	message := func(text string) EventID {
		raw, id := say(t, w.ly, w.c, text)
		w.spread(raw)
		return id
	}
	seenPinned, heldPinned, laterPinned := message("one"), message("two"), message("three")
	heldKept, laterKept, seenDeleted := message("four"), message("five"), message("six")
	byAdmin := func(raw []byte, _ EventID, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// what the owner has seen when narrowing
	w.spread(byAdmin(w.la.AppendPin(w.c, seenPinned, true)))
	w.spread(byAdmin(w.la.AppendDelete(w.c, seenDeleted)))
	// what the admin does without having heard of the definition; the owner's messages put the
	// definition after it in the order of the log
	heldSaid, saidID := say(t, w.la, w.c, "the admin says meanwhile")
	heldPin := byAdmin(w.la.AppendPin(w.c, heldPinned, true))
	heldDelete := byAdmin(w.la.AppendDelete(w.c, heldKept))
	first, _ := say(t, w.lo, w.c, "so that the definition stands after")
	second, _ := say(t, w.lo, w.c, "what the admin writes meanwhile")
	third, _ := say(t, w.lo, w.c, "and one more")
	fourth, _ := say(t, w.lo, w.c, "and another")
	narrowed := define(PermSend | PermPin)
	// what the admin does after having heard of it
	for _, raw := range [][]byte{first, second, third, fourth, narrowed} {
		if _, _, err := w.la.Ingest(w.c, raw); err != nil {
			t.Fatal(err)
		}
	}
	w.la.RebuildIfNeeded(w.c)
	laterSaid, laterID := say(t, w.la, w.c, "the admin says after")
	laterPin := byAdmin(w.la.AppendPin(w.c, laterPinned, true))
	// its own copy may refuse to write the deletion; one that is written counts nowhere
	laterDelete, _, err := w.la.AppendDelete(w.c, laterKept)
	if err != nil {
		laterDelete = nil
	}

	for name, events := range map[string][][]byte{
		"the definition last":  {heldSaid, heldPin, heldDelete, first, second, third, fourth, narrowed, laterSaid, laterPin, laterDelete},
		"the definition first": {first, second, third, fourth, narrowed, heldSaid, heldPin, heldDelete, laterSaid, laterPin, laterDelete},
	} {
		l := w.receiver(slices.DeleteFunc(events, func(raw []byte) bool { return raw == nil })...)
		of := func(id EventID) Message {
			m, ok := l.Message(w.c, id)
			if !ok {
				t.Fatalf("%s: message %v is not there", name, id)
			}
			return m
		}
		for what, id := range map[string]EventID{"seen": seenPinned, "unheard": heldPinned, "later": laterPinned} {
			if !of(id).Pinned {
				t.Errorf("%s: the %s pin is taken back", name, what)
			}
		}
		if !of(seenDeleted).Deleted {
			t.Errorf("%s: the deletion the owner had seen is taken back", name)
		}
		of(saidID)
		of(laterID)
		if of(heldKept).Deleted || of(laterKept).Deleted {
			t.Errorf("%s: a deletion of another's message counts", name)
		}
	}
}
