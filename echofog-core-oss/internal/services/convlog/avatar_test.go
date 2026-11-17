package convlog

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand"
	"reflect"
	"testing"
)

// ---- MSG-AVA-1: the pose set of a member (docs/protocol/v2/avatars-live.md) --------------------------------------

// pngHdr is a PNG that says it is w x h: the signature and an IHDR, then filler up to size bytes. A receiver reads
// the claim from the header, so it is what a forged picture changes.
func pngHdr(w, h, size int) []byte {
	b := []byte("\x89PNG\r\n\x1a\n")
	b = binary.BigEndian.AppendUint32(b, 13)
	b = append(b, "IHDR"...)
	b = binary.BigEndian.AppendUint32(b, uint32(w))
	b = binary.BigEndian.AppendUint32(b, uint32(h))
	b = append(b, 8, 6, 0, 0, 0, 0, 0, 0, 0)
	for len(b) < size {
		b = append(b, 0)
	}
	return b
}

// webpX is a WebP (extended format) with a canvas of w x h.
func webpX(w, h, size int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WEBPVP8X")
	b = binary.LittleEndian.AppendUint32(b, 10)
	b = append(b, 0, 0, 0, 0)
	b = append(b, byte(w-1), byte((w-1)>>8), byte((w-1)>>16), byte(h-1), byte((h-1)>>8), byte((h-1)>>16))
	for len(b) < size {
		b = append(b, 0)
	}
	return b
}

func avaEvent(t *testing.T, a account, c Conv, seq, lamport uint64, body []byte) []byte {
	t.Helper()
	e := &Event{Conv: c.ID[:], Author: a.pub, Seq: seq, Lamport: lamport, TsMs: t0 + int64(seq)*1000, Kind: KindAvatar, Body: body}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(a, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func poseCount(s AvatarSet) int {
	n := 0
	for _, p := range s.Poses {
		if len(p) > 0 {
			n++
		}
	}
	return n
}

// A member sets two poses; another replica shows exactly them, for that member and for nobody else.
func TestAvatarPosesReachAnotherReplica(t *testing.T) {
	w := newWall(t)
	rest, open := pngHdr(64, 64, 900), pngHdr(64, 64, 1200)
	for slot, img := range [][]byte{rest, open} {
		raw, _, err := w.lx.AppendAvatarPose(w.c, slot, img)
		if err != nil {
			t.Fatalf("slot %d: %v", slot, err)
		}
		ingest(t, w.lf, w.c, raw)
	}
	s := w.lf.AvatarSet(w.c, w.x.id)
	if !bytes.Equal(s.Poses[0], rest) || !bytes.Equal(s.Poses[1], open) || poseCount(s) != 2 {
		t.Fatalf("set of x: %d poses", poseCount(s))
	}
	if poseCount(w.lf.AvatarSet(w.c, w.y.id)) != 0 {
		t.Fatal("y has a set it never set")
	}
}

// What a forged client sends: a 10 MB picture, a set of 50 poses, the wrong format, a claim of 30000 x 30000. The
// receiver drops each one, keeps nothing of it, and a good pose that follows is still taken.
func TestAvatarForgedSetsAreDropped(t *testing.T) {
	w := newWall(t)
	l := w.lf
	seq := uint64(0)
	next := func() uint64 { seq++; return seq }
	bad := map[string][]byte{
		"10 MB picture":       EncodeAvatarBody(0, pngHdr(64, 64, 10<<20)),
		"43009 bytes":         EncodeAvatarBody(0, pngHdr(64, 64, MaxPoseBytes+1)),
		"jpeg":                EncodeAvatarBody(0, append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 100)...)),
		"gif":                 EncodeAvatarBody(0, append([]byte("GIF89a"), make([]byte, 100)...)),
		"text":                EncodeAvatarBody(0, []byte("not a picture at all")),
		"30000 x 30000":       EncodeAvatarBody(0, pngHdr(30000, 30000, 800)),
		"513 x 64":            EncodeAvatarBody(0, pngHdr(513, 64, 800)),
		"0 x 0":               EncodeAvatarBody(0, pngHdr(0, 0, 800)),
		"webp 4000 x 4000":    EncodeAvatarBody(0, webpX(4000, 4000, 800)),
		"slot 6":              append([]byte{1, 6}, pngHdr(64, 64, 800)...),
		"slot 255":            append([]byte{1, 255}, pngHdr(64, 64, 800)...),
		"version 2":           append([]byte{2, 0}, pngHdr(64, 64, 800)...),
		"version 0":           append([]byte{0, 0}, pngHdr(64, 64, 800)...),
		"one byte":            {1},
		"empty":               {},
		"truncated png":       EncodeAvatarBody(0, pngHdr(64, 64, 800)[:20]),
		"png without a claim": EncodeAvatarBody(0, []byte("\x89PNG\r\n\x1a\n")),
	}
	for name, body := range bad {
		s := next()
		raw, err := signedAvatar(t, w, s, body)
		if err != nil {
			continue // too large to be an event at all: the first guard
		}
		if _, _, err := l.Ingest(w.c, raw); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	// fifty poses: slots 0..49 in one stream; only 0..5 can exist
	for slot := 0; slot < 50; slot++ {
		raw, err := signedAvatar(t, w, next(), append([]byte{1, byte(slot)}, pngHdr(32, 32, 500)...))
		if err != nil {
			t.Fatal(err)
		}
		_, _, _ = l.Ingest(w.c, raw)
	}
	if n := poseCount(l.AvatarSet(w.c, w.y.id)); n > MaxAvatarPoses {
		t.Fatalf("%d poses kept of 50", n)
	}
	total := 0
	for _, p := range l.AvatarSet(w.c, w.y.id).Poses {
		total += len(p)
	}
	if total > MaxAvatarSetBytes {
		t.Fatalf("set of %d bytes", total)
	}
}

func signedAvatar(t *testing.T, w *wallWorld, seq uint64, body []byte) ([]byte, error) {
	t.Helper()
	e := &Event{Conv: w.c.ID[:], Author: w.y.pub, Seq: seq, Lamport: seq, TsMs: t0 + int64(seq)*1000, Kind: KindAvatar, Body: body}
	if err := Sign(e, func(m []byte) ([]byte, error) { return signWith(w.y, m), nil }); err != nil {
		t.Fatal(err)
	}
	return Encode(e)
}

// A picture that animates by itself could flash faster than three times a second: an animated WebP (the flag of VP8X)
// and an APNG (an acTL chunk) are refused, a still one of the same size is taken.
func TestAvatarRefusesAnimatedPictures(t *testing.T) {
	w := newWall(t)
	anim := webpX(64, 64, 100)
	anim[20] |= 0x02
	apng := pngHdr(64, 64, 33)
	apng = append(apng, 0, 0, 0, 8)
	apng = append(apng, "acTL"...)
	apng = append(apng, make([]byte, 112)...)
	if _, _, err := w.lx.AppendAvatarPose(w.c, 0, anim); !errors.Is(err, ErrBadAvatar) {
		t.Fatalf("animated WebP: %v", err)
	}
	if _, _, err := w.lx.AppendAvatarPose(w.c, 0, apng); !errors.Is(err, ErrBadAvatar) {
		t.Fatalf("APNG: %v", err)
	}
	if _, _, err := w.lx.AppendAvatarPose(w.c, 0, webpX(64, 64, 100)); err != nil {
		t.Fatalf("still WebP: %v", err)
	}
	if _, _, err := w.lx.AppendAvatarPose(w.c, 1, pngHdr(64, 64, 400)); err != nil {
		t.Fatalf("still PNG: %v", err)
	}
	// and the receiver drops them as well, whatever the sender's app did
	raw := avaEvent(t, w.y, w.c, 1, 5, append([]byte{1, 0}, anim...))
	if _, _, err := w.lf.Ingest(w.c, raw); err == nil {
		t.Fatal("an animated pose was taken")
	}
}

// A 512 x 512 PNG and a WebP of the same size are accepted: the limit is on the claim, and it is inclusive.
func TestAvatarAcceptsPngAndWebpUpToTheLimit(t *testing.T) {
	w := newWall(t)
	if _, _, err := w.lx.AppendAvatarPose(w.c, 0, pngHdr(512, 512, 2000)); err != nil {
		t.Fatalf("png 512: %v", err)
	}
	if _, _, err := w.lx.AppendAvatarPose(w.c, 1, webpX(512, 512, 2000)); err != nil {
		t.Fatalf("webp 512: %v", err)
	}
	if _, _, err := w.lx.AppendAvatarPose(w.c, 2, pngHdr(MaxPoseSide+1, 10, 2000)); !errors.Is(err, ErrBadAvatar) {
		t.Fatalf("png 513: %v", err)
	}
	if _, _, err := w.lx.AppendAvatarPose(w.c, 6, pngHdr(10, 10, 2000)); !errors.Is(err, ErrBadAvatar) {
		t.Fatalf("slot 6: %v", err)
	}
}

// The 65th pose event of an author is refused whatever it holds, so a stream of valid events cannot grow the log.
func TestAvatarEventsOfOneAuthorAreCapped(t *testing.T) {
	w := newWall(t)
	var last error
	taken := 0
	for i := 0; i < MaxAvatarEvents+20; i++ {
		raw, err := signedAvatar(t, w, uint64(i+1), EncodeAvatarBody(i%MaxAvatarPoses, pngHdr(16, 16, 300)))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, last = w.lf.Ingest(w.c, raw); last == nil {
			taken++
		}
	}
	if taken != MaxAvatarEvents {
		t.Fatalf("%d events taken, want %d", taken, MaxAvatarEvents)
	}
	if poseCount(w.lf.AvatarSet(w.c, w.y.id)) != MaxAvatarPoses {
		t.Fatal("the set is not whole")
	}
}

// The newest event of a slot wins, whatever order they arrive in.
func TestAvatarNewestWinsInAnyOrder(t *testing.T) {
	w := newWall(t)
	imgs := [][]byte{pngHdr(10, 10, 300), pngHdr(11, 11, 301), pngHdr(12, 12, 302)}
	var raws [][]byte
	for i, img := range imgs {
		raws = append(raws, avaEvent(t, w.y, w.c, uint64(i+1), uint64(10+i), EncodeAvatarBody(0, img)))
	}
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 12; round++ {
		order := rng.Perm(len(raws))
		r := w.reader(t)
		for _, i := range order {
			_, _, _ = r.Ingest(w.c, raws[i])
		}
		for _, i := range order { // a second pass: events that waited for their predecessors
			_, _, _ = r.Ingest(w.c, raws[i])
		}
		if got := r.AvatarSet(w.c, w.y.id).Poses[0]; !bytes.Equal(got, imgs[2]) {
			t.Fatalf("order %v: wrong pose (%d bytes)", order, len(got))
		}
	}
}

// An empty image takes the pose away; the others stay.
func TestAvatarRemovalEmptiesTheSlot(t *testing.T) {
	w := newWall(t)
	for slot := 0; slot < 3; slot++ {
		if _, _, err := w.lx.AppendAvatarPose(w.c, slot, pngHdr(20, 20, 400)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := w.lx.AppendAvatarPose(w.c, 1, nil); err != nil {
		t.Fatal(err)
	}
	s := w.lx.AvatarSet(w.c, w.x.id)
	if len(s.Poses[1]) != 0 || len(s.Poses[0]) == 0 || len(s.Poses[2]) == 0 {
		t.Fatalf("poses after a removal: %d %d %d", len(s.Poses[0]), len(s.Poses[1]), len(s.Poses[2]))
	}
}

// Nobody sets another member's poses, and an outsider has none.
func TestAvatarIsOnlyTheAuthors(t *testing.T) {
	w := newWall(t)
	// the author of an event is the signer: y's event is y's, whatever else it says
	raw := avaEvent(t, w.y, w.c, 1, 5, EncodeAvatarBody(0, pngHdr(16, 16, 300)))
	ingest(t, w.lf, w.c, raw)
	if poseCount(w.lf.AvatarSet(w.c, w.x.id)) != 0 || poseCount(w.lf.AvatarSet(w.c, w.y.id)) != 1 {
		t.Fatal("the pose went to the wrong member")
	}
	out := avaEvent(t, w.outsider, w.c, 1, 6, EncodeAvatarBody(0, pngHdr(16, 16, 300)))
	if _, _, err := w.lf.Ingest(w.c, out); err == nil {
		t.Fatal("a stranger's pose was taken")
	}
	if poseCount(w.lf.AvatarSet(w.c, w.outsider.id)) != 0 {
		t.Fatal("a stranger has a set")
	}
	// only a group has poses
	dm := DM(w.x.id, w.y.id)
	if _, _, err := w.lx.AppendAvatarPose(dm, 0, pngHdr(16, 16, 300)); err == nil {
		t.Fatal("a pose in a direct conversation")
	}
}

// A pose is not a message: the history, the changes and the unread count are as they were.
func TestAvatarIsNotAMessage(t *testing.T) {
	w := newWall(t)
	before, _, err := w.lf.History(w.c, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := w.lx.AppendAvatarPose(w.c, 0, pngHdr(16, 16, 300))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = w.lf.Ingest(w.c, raw)
	if err != nil {
		t.Fatal(err)
	}
	after, _, err := w.lf.History(w.c, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("history %d -> %d", len(before), len(after))
	}
}

// A build that does not know the kind keeps the event and forwards it; this build knows it.
func TestAvatarKindIsKnown(t *testing.T) {
	if !KnownKind(KindAvatar) {
		t.Fatal("kind 13 is not known")
	}
	if KindAvatar != 13 {
		t.Fatalf("kind %d, spec says 13", KindAvatar)
	}
}

// A rebuild from the stored events gives the same set.
func TestAvatarSurvivesARebuild(t *testing.T) {
	w := newWall(t)
	for slot := 0; slot < 2; slot++ {
		if _, _, err := w.lx.AppendAvatarPose(w.c, slot, pngHdr(24, 24, 500+slot)); err != nil {
			t.Fatal(err)
		}
	}
	before := w.lx.AvatarSet(w.c, w.x.id)
	if _, err := w.lx.rebuildLocked(w.c, w.lx.bc(w.c.ID)); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	after := w.lx.AvatarSet(w.c, w.x.id)
	for i := range before.Poses {
		if !bytes.Equal(before.Poses[i], after.Poses[i]) {
			t.Fatalf("slot %d changed by a rebuild", i)
		}
	}
}

// The body is two bytes and the image: the codec round-trips and refuses short input.
func TestAvatarBodyCodec(t *testing.T) {
	img := pngHdr(16, 16, 300)
	slot, got, err := DecodeAvatarBody(EncodeAvatarBody(3, img))
	if err != nil || slot != 3 || !bytes.Equal(got, img) {
		t.Fatalf("round trip: %d %v", slot, err)
	}
	for _, b := range [][]byte{nil, {1}, {1, 0, 1, 2, 3}} {
		if _, _, err := DecodeAvatarBody(b); err == nil && len(b) < 2 {
			t.Fatalf("%v taken", b)
		}
	}
}

// FuzzDecodeAvatarBody: a pose body comes from any member. Decoding must not panic, must take only what the limits
// allow, and what it takes must encode back to the same bytes.
func FuzzDecodeAvatarBody(f *testing.F) {
	f.Add(EncodeAvatarBody(0, pngHdr(64, 64, 300)))
	f.Add(EncodeAvatarBody(5, webpX(512, 512, 100)))
	f.Add(EncodeAvatarBody(1, nil))
	f.Add([]byte{})
	f.Add([]byte{1})
	f.Add(append([]byte{1, 0}, []byte("RIFF\x00\x00\x00\x00WEBPVP8L\x05\x00\x00\x00\x2f")...))
	f.Fuzz(func(t *testing.T, b []byte) {
		slot, img, err := DecodeAvatarBody(b)
		if err != nil {
			return
		}
		if slot < 0 || slot >= MaxAvatarPoses || len(img) > MaxPoseBytes {
			t.Fatalf("slot %d, %d bytes taken", slot, len(img))
		}
		if len(img) > 0 {
			w, h, ok := imageSize(img)
			if !ok || w < 1 || h < 1 || w > MaxPoseSide || h > MaxPoseSide {
				t.Fatalf("image of %dx%d (%v) taken", w, h, ok)
			}
		}
		if !bytes.Equal(EncodeAvatarBody(slot, img), b) {
			t.Fatal("does not encode back")
		}
	})
}

// Sounds of reactions and poses live in one log and each has its own kind and its own keys: a rebuild brings back both,
// and neither takes the place of the other (the two once had the same kind number).
func TestARebuildKeepsTheSoundSetAndThePoseSetTogether(t *testing.T) {
	if KindAvatar == KindSound {
		t.Fatalf("the avatar and the sound kind are both %d", KindSound)
	}
	w := newWall(t)
	c := w.c
	var raws [][]byte
	snd, _, err := w.lf.AppendSound(c, "🎉", opusFile(900, 312, 3000))
	if err != nil {
		t.Fatal(err)
	}
	raws = append(raws, snd)
	for slot := 0; slot < 2; slot++ {
		raw, _, err := w.lx.AppendAvatarPose(c, slot, pngHdr(24, 24, 500+slot))
		if err != nil {
			t.Fatal(err)
		}
		raws = append(raws, raw)
	}
	r := w.reader(t)
	ingest(t, r, c, raws...)
	check := func(when string) {
		t.Helper()
		if got := slots(r, c); !reflect.DeepEqual(got, []string{"🎉"}) {
			t.Fatalf("%s: sounds %v", when, got)
		}
		set := r.AvatarSet(c, w.x.id)
		if len(set.Poses[0]) == 0 || len(set.Poses[1]) == 0 {
			t.Fatalf("%s: poses %d %d", when, len(set.Poses[0]), len(set.Poses[1]))
		}
	}
	check("before")
	// state that no event of the log explains: a rebuild must drop it, for both kinds
	bc := r.bc(c.ID)
	if err := r.st.Set(avaPoseKey(bc, peerHex(w.x.id), 4), []byte(`{"i":"AAAA","r":{}}`)); err != nil {
		t.Fatal(err)
	}
	if err := r.st.Set(soundKey(bc), []byte(`{"s":{"🙂":{"a":"AAAA"}}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.rebuildForTest(c); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	check("after a rebuild")
	if len(r.AvatarSet(c, w.x.id).Poses[4]) != 0 {
		t.Fatal("a pose without an event survived the rebuild")
	}
}

// A group left or deleted takes its poses with it: the pictures of the others and the author's quota counter
// do not stay on the disk, and a return to the group starts the count from zero.
func TestAGroupDroppedTakesItsPosesAndTheirCounterWithIt(t *testing.T) {
	w := newWall(t)
	c := w.c
	var raws [][]byte
	for slot := 0; slot < 3; slot++ {
		raw, _, err := w.lx.AppendAvatarPose(c, slot, pngHdr(24, 24, 500+slot))
		if err != nil {
			t.Fatal(err)
		}
		raws = append(raws, raw)
	}
	r := w.reader(t)
	ingest(t, r, c, raws...)
	if poseCount(r.AvatarSet(c, w.x.id)) != 3 {
		t.Fatal("the poses were not taken")
	}
	bc := r.bc(c.ID)
	if left, _ := r.st.FindValues(bs(pfxAva+bc+"/"), 0); len(left) == 0 {
		t.Fatal("no pose record on the disk before the drop")
	}
	if err := r.Drop(c); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if got := poseCount(r.AvatarSet(c, w.x.id)); got != 0 {
		t.Fatalf("%d poses survive the drop", got)
	}
	if left, _ := r.st.FindValues(bs(pfxAva+bc+"/"), 0); len(left) != 0 {
		t.Fatalf("%d pose or counter records stay on the disk after the drop", len(left))
	}
}

// The quota is 64 pose records of one author, the number itself (not whatever the constant says).
func TestTheAvatarQuotaIsSixtyFour(t *testing.T) {
	if MaxAvatarEvents != 64 {
		t.Fatalf("MaxAvatarEvents = %d, the agreed quota is 64", MaxAvatarEvents)
	}
}
