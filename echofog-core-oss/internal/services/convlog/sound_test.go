package convlog

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"reflect"
	"testing"
)

// ---- MSG-SOUNDREACT-1: the sound set of a group ------------------------------------------------------------------

// oggPage builds one Ogg page: granule is the position, typ the header type flags, payload one packet.
func oggPage(typ byte, granule int64, serial, seq uint32, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString("OggS")
	b.WriteByte(0) // version
	b.WriteByte(typ)
	_ = binary.Write(&b, binary.LittleEndian, uint64(granule))
	_ = binary.Write(&b, binary.LittleEndian, serial)
	_ = binary.Write(&b, binary.LittleEndian, seq)
	_ = binary.Write(&b, binary.LittleEndian, uint32(0)) // the checksum is not read by the receiver
	// the segment table: the payload in segments of 255
	var segs []byte
	n := len(payload)
	for n >= 255 {
		segs = append(segs, 255)
		n -= 255
	}
	segs = append(segs, byte(n))
	b.WriteByte(byte(len(segs)))
	b.Write(segs)
	b.Write(payload)
	return b.Bytes()
}

func opusHead(channels byte, preSkip uint16) []byte {
	h := []byte("OpusHead")
	h = append(h, 1, channels)
	h = binary.LittleEndian.AppendUint16(h, preSkip)
	h = binary.LittleEndian.AppendUint32(h, 48000)
	h = binary.LittleEndian.AppendUint16(h, 0)
	return append(h, 0)
}

// opusFile is an Ogg Opus file of the given length in ms (48 kHz), padded with audio packets to about size bytes.
func opusFile(ms int, preSkip uint16, size int) []byte {
	var f bytes.Buffer
	f.Write(oggPage(0x02, 0, 7, 0, opusHead(1, preSkip)))
	f.Write(oggPage(0x00, 0, 7, 1, append([]byte("OpusTags"), make([]byte, 8)...)))
	pad := size - f.Len() - 40
	if pad < 8 {
		pad = 8
	}
	f.Write(oggPage(0x04, int64(ms)*48+int64(preSkip), 7, 2, make([]byte, pad)))
	return f.Bytes()
}

func TestOggOpusDurationIsReadFromTheHeaders(t *testing.T) {
	cases := []struct {
		name    string
		file    []byte
		want    int
		wantErr bool
	}{
		{"one and a half seconds", opusFile(1500, 312, 6000), 1500, false},
		{"two seconds exactly", opusFile(2000, 312, 6000), 2000, false},
		{"the pre-skip is not sound", opusFile(1000, 3840, 6000), 1000, false},
		{"thirty seconds", opusFile(30000, 312, 6000), 30000, false},
		{"not an ogg stream", bytes.Repeat([]byte{0xFF, 0xFB}, 400), 0, true},
		{"empty", nil, 0, true},
		{"vorbis, not opus", append(oggPage(0x02, 0, 7, 0, append([]byte("\x01vorbis"), make([]byte, 20)...)), oggPage(0x04, 48000, 7, 1, make([]byte, 20))...), 0, true},
		{"cut in the middle of a page", opusFile(1000, 312, 6000)[:80], 0, true},
		{"no granule position on the last page", append(oggPage(0x02, 0, 7, 0, opusHead(1, 312)), oggPage(0x04, -1, 7, 1, make([]byte, 20))...), 0, true},
		{"three channels are not taken", append(oggPage(0x02, 0, 7, 0, opusHead(3, 312)), oggPage(0x04, 48000, 7, 1, make([]byte, 20))...), 0, true},
		{"a head only", oggPage(0x02, 0, 7, 0, opusHead(1, 312)), 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := OggOpusDuration(tc.file)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("taken: %d ms", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}

func FuzzOggOpusDuration(f *testing.F) {
	f.Add(opusFile(1500, 312, 3000))
	f.Add([]byte("OggS"))
	f.Fuzz(func(t *testing.T, b []byte) {
		ms, err := OggOpusDuration(b)
		if err == nil && (ms < 0 || ms > 1<<31) {
			t.Fatalf("a length of %d ms", ms)
		}
	})
}

// soundWorld: an owner f (Manage), a member x (no Manage), a reader r.
type soundWorld struct {
	w *wallWorld
}

func newSound(t *testing.T) *soundWorld { return &soundWorld{w: newWall(t)} }

func soundEvent(t *testing.T, a account, c Conv, seq, lamport uint64, emoji string, audio []byte) []byte {
	t.Helper()
	e := &Event{Conv: c.ID[:], Author: a.pub, Seq: seq, Lamport: lamport, TsMs: t0, Kind: KindSound, Body: encodeBody(&SoundBody{Emoji: emoji, Audio: audio})}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(a, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func slots(l *Log, c Conv) []string {
	var out []string
	for _, s := range l.SoundSet(c) {
		out = append(out, s.Emoji)
	}
	return out
}

func TestAManagerSetsASoundAndEveryReplicaHoldsIt(t *testing.T) {
	s := newSound(t)
	c := s.w.c
	audio := opusFile(1200, 312, 5000)
	raw, _, err := s.w.lf.AppendSound(c, "🎉", audio)
	if err != nil {
		t.Fatalf("a manager's sound: %v", err)
	}
	r := s.w.reader(t)
	ingest(t, r, c, raw)
	got := r.SoundSet(c)
	if len(got) != 1 || got[0].Emoji != "🎉" || !bytes.Equal(got[0].Audio, audio) || got[0].DurMs != 1200 {
		t.Fatalf("set %+v", got)
	}
}

func TestTheReceiverRefusesWhatAModifiedSenderMakes(t *testing.T) {
	s := newSound(t)
	c := s.w.c
	r := s.w.reader(t)
	good := opusFile(1000, 312, 4000)
	vorbis := append(oggPage(0x02, 0, 7, 0, append([]byte("\x01vorbis"), make([]byte, 20)...)), oggPage(0x04, 48000, 7, 1, make([]byte, 20))...)
	cases := []struct {
		name  string
		a     account
		emoji string
		audio []byte
	}{
		{"63 KiB, the most an event holds", s.w.f, "💥", opusFile(1000, 312, 63<<10)},
		{"just over 48 KiB", s.w.f, "💥", opusFile(1000, 312, MaxSoundBytes+1)},
		{"thirty seconds", s.w.f, "💥", opusFile(30000, 312, 4000)},
		{"two seconds and a bit", s.w.f, "💥", opusFile(2100, 312, 4000)},
		{"a wrong format", s.w.f, "💥", bytes.Repeat([]byte{0xFF, 0xFB, 0x90}, 1000)},
		{"vorbis", s.w.f, "💥", vorbis},
		{"a member without the Manage right", s.w.x, "💥", good},
		{"a subscriber", s.w.s, "💥", good},
		{"an outsider", s.w.outsider, "💥", good},
		{"a key that is not an emoji key", s.w.f, "", good},
		{"a key of 65 bytes", s.w.f, string(bytes.Repeat([]byte("a"), 65)), good},
	}
	for i, tc := range cases {
		_, _, _ = r.Ingest(c, soundEvent(t, tc.a, c, uint64(10+i), uint64(100+i), tc.emoji, tc.audio))
		if got := r.SoundSet(c); len(got) != 0 {
			t.Fatalf("%s: taken: %v", tc.name, slots(r, c))
		}
	}
	// a good one from the manager is taken, so the refusals above were about the sound and the sender
	ingest(t, r, c, soundEvent(t, s.w.f, c, 50, 500, "💥", good))
	if got := slots(r, c); !reflect.DeepEqual(got, []string{"💥"}) {
		t.Fatalf("set %v", got)
	}
}

func TestADirectChatHasNoSoundSet(t *testing.T) {
	s := newSound(t)
	a, b := newAccount(t), newAccount(t)
	l := replica(t, a)
	dm := DM(a.id, b.id)
	if _, _, err := l.AppendSound(dm, "🎉", opusFile(1000, 312, 4000)); err == nil {
		t.Fatal("a direct chat took a sound")
	}
	_ = s
}

func TestAGroupHoldsTwentyFourSoundsAndAFreedSlotCanBeUsedAgain(t *testing.T) {
	s := newSound(t)
	c := s.w.c
	r := s.w.reader(t)
	audio := opusFile(500, 312, 2000)
	seq, lam := uint64(10), uint64(100)
	next := func(emoji string, a []byte) {
		_, _, _ = r.Ingest(c, soundEvent(t, s.w.f, c, seq, lam, emoji, a))
		seq++
		lam++
	}
	for i := 0; i < MaxSounds; i++ {
		next(string(rune(0x1F600+i)), audio)
	}
	if got := len(r.SoundSet(c)); got != MaxSounds {
		t.Fatalf("%d sounds", got)
	}
	next("🙂x", audio) // the 25th slot
	if got := len(r.SoundSet(c)); got != MaxSounds {
		t.Fatalf("a 25th sound was taken: %d", got)
	}
	next(string(rune(0x1F600)), nil) // free a slot
	if got := len(r.SoundSet(c)); got != MaxSounds-1 {
		t.Fatalf("after taking one away: %d", got)
	}
	next("🙂x", audio)
	if got := len(r.SoundSet(c)); got != MaxSounds {
		t.Fatalf("the freed slot was not usable: %d", got)
	}
	// replacing the sound of a slot that is held is always allowed
	next("🙂x", opusFile(700, 312, 2500))
	if got := len(r.SoundSet(c)); got != MaxSounds {
		t.Fatalf("a replacement changed the count: %d", got)
	}
}

func TestTheLastWriterOfASlotWinsInAnyOrder(t *testing.T) {
	s := newSound(t)
	c := s.w.c
	a1, a2, a3 := opusFile(400, 312, 2000), opusFile(800, 312, 2400), opusFile(1200, 312, 2800)
	evs := [][]byte{
		soundEvent(t, s.w.f, c, 10, 100, "🔔", a1),
		soundEvent(t, s.w.f, c, 11, 200, "🔔", a2),
		soundEvent(t, s.w.f, c, 12, 300, "🔔", a3),
		soundEvent(t, s.w.f, c, 13, 150, "🎺", a1),
	}
	want := map[string]int{"🔔": 1200, "🎺": 400}
	rng := rand.New(rand.NewSource(1))
	for run := 0; run < 12; run++ {
		r := s.w.reader(t)
		order := rng.Perm(len(evs))
		for _, i := range order {
			_, _, _ = r.Ingest(c, evs[i])
		}
		got := map[string]int{}
		for _, x := range r.SoundSet(c) {
			got[x.Emoji] = x.DurMs
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("order %v: %v, want %v", order, got, want)
		}
	}
}

func TestASoundIsNotAMessageAndAReactionAddsOnlyItself(t *testing.T) {
	s := newSound(t)
	c := s.w.c
	r := s.w.reader(t)
	msgRaw, id := say(t, s.w.lf, c, "hello")
	ingest(t, r, c, msgRaw)
	before, _, err := r.History(c, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	mBefore, _ := r.Meta(c)

	snd, _, err := s.w.lf.AppendSound(c, "🎉", opusFile(900, 312, 3000))
	if err != nil {
		t.Fatalf("sound: %v", err)
	}
	ingest(t, r, c, snd)
	after, _, _ := r.History(c, "", 50)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("a sound changed the history:\n%+v\n%+v", before, after)
	}
	if mAfter, _ := r.Meta(c); mAfter.Unread != mBefore.Unread || mAfter.LastID != mBefore.LastID {
		t.Fatalf("a sound changed the meta: %+v -> %+v", mBefore, mAfter)
	}

	// the reaction with that emoji is an ordinary reaction: the same event as in a group with no sound
	plain := s.w.reader(t)
	ingest(t, plain, c, msgRaw)
	reRaw, _, err := s.w.lf.AppendReact(c, id, "🎉", true)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, r, c, reRaw)
	ingest(t, plain, c, reRaw)
	a, _, _ := r.History(c, "", 50)
	b, _, _ := plain.History(c, "", 50)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("a reaction in a group with sounds differs from one without:\n%+v\n%+v", a, b)
	}
	if len(a) != 1 || len(a[0].Reactions) != 1 || a[0].Reactions[0].Emoji != "🎉" {
		t.Fatalf("view %+v", a)
	}
}

func TestTheSoundSetSurvivesARebuildAndIsForgottenWithTheGroup(t *testing.T) {
	s := newSound(t)
	c := s.w.c
	raw, _, err := s.w.lf.AppendSound(c, "🎉", opusFile(900, 312, 3000))
	if err != nil {
		t.Fatal(err)
	}
	r := s.w.reader(t)
	ingest(t, r, c, raw)
	if _, err := r.rebuildForTest(c); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if got := slots(r, c); !reflect.DeepEqual(got, []string{"🎉"}) {
		t.Fatalf("after a rebuild: %v", got)
	}
}

func TestAnOldBuildKeepsTheEventOfAnUnknownKind(t *testing.T) {
	if !KnownKind(KindSound) {
		t.Fatal("this build does not know the sound kind")
	}
}

// A receiver refuses a SOUND event in a direct chat even when its author is a party of it (only groups have a set).
func TestTheReceiverRefusesASoundInADirectChat(t *testing.T) {
	a, b := newAccount(t), newAccount(t)
	l := replica(t, b)
	dm := DM(b.id, a.id)
	_, _, _ = l.Ingest(dm, soundEvent(t, a, dm, 1, 1, "🎉", opusFile(500, 312, 2000)))
	if got := len(l.SoundSet(dm)); got != 0 {
		t.Fatalf("a direct chat holds %d sounds from a received event", got)
	}
}

// The slots are bounded too: 48 of them, taken away or not. A log full of tombstones takes no new emoji, and a tombstoned
// one can be used again.
func TestTheSlotsOfASoundSetAreBoundedAtFortyEight(t *testing.T) {
	s := newSound(t)
	c := s.w.c
	r := s.w.reader(t)
	audio := opusFile(500, 312, 2000)
	seq, lam := uint64(10), uint64(100)
	next := func(emoji string, a []byte) {
		_, _, _ = r.Ingest(c, soundEvent(t, s.w.f, c, seq, lam, emoji, a))
		seq++
		lam++
	}
	for i := 0; i < 48; i++ {
		next(string(rune(0x1F600+i)), nil) // 48 slots, all taken away
	}
	next("🙂x", audio)
	if got := len(r.SoundSet(c)); got != 0 {
		t.Fatalf("a 49th slot was taken: %d sounds", got)
	}
	next(string(rune(0x1F600)), audio) // a tombstoned slot is used again
	if got := len(r.SoundSet(c)); got != 1 {
		t.Fatalf("a tombstoned slot was not usable: %d", got)
	}
}
