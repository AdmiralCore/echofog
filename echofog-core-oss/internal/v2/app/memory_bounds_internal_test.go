package app

import (
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/call"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/files"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// One MiB of junk makes no wire parser allocate more than a few times its size.
func TestWireParsersStayBoundedOnAMiBOfJunk(t *testing.T) {
	const size, limit = 1 << 20, 8 << 20
	rng := rand.New(rand.NewPCG(1, 2))
	random := make([]byte, size)
	for i := range random {
		random[i] = byte(rng.Uint32())
	}
	inputs := map[string][]byte{
		"random": random,
		"zeros":  make([]byte, size),
		// a protobuf of very many small repeated fields: the costliest shape for a decoder
		"fields": []byte(strings.Repeat("\x0a\x00\x12\x00\x1a\x00", size/6)),
		"json":   []byte("[" + strings.Repeat("{},", size/3) + "{}]"),
	}
	parsers := map[string]func(b []byte){
		"chat.SecureMessage":  func(b []byte) { _, _ = chatpb.ParseSecureMessage(b) },
		"chat.X3DHInit":       func(b []byte) { _, _ = chatpb.ParseX3DHInit(b) },
		"chat.Bundle":         func(b []byte) { _, _ = chatpb.ParseBundle(b) },
		"chat.Personal":       func(b []byte) { _, _ = chatpb.ParsePersonal(b) },
		"chat.Inner":          func(b []byte) { _, _ = chatpb.ParseInner(b) },
		"chat.SealedEnvelope": func(b []byte) { _, _ = chatpb.ParseSealedEnvelope(b) },
		"chat.Deliver":        func(b []byte) { _, _ = chatpb.ParseDeliver(b) },
		"chat.Delivered":      func(b []byte) { _, _ = chatpb.ParseDelivered(b) },
		"chat.LinkIntro":      func(b []byte) { _, _ = chatpb.ParseLinkIntro(b) },
		"convlog.Decode":      func(b []byte) { _, _, _ = convlog.Decode(b) },
		// a sync reaches the decoder only inside a letter, so the largest letter bounds its input
		"convlog.DecodeSync": func(b []byte) { _, _ = convlog.DecodeSync(b[:min(len(b), chatpb.Buckets[len(chatpb.Buckets)-1])]) },
		"call.Parse":         func(b []byte) { _, _ = call.Parse(b) },
		"dht.Nodes":          func(b []byte) { _, _ = dht.UnmarshalNodes(b) },
		"dht.Value":          func(b []byte) { _, _ = dht.UnmarshalValue(b) },
		"files.Offer":        func(b []byte) { _, _ = files.ParseOffer(b) },
		"files.Want":         func(b []byte) { _, _ = files.ParseWant(b) },
		"files.Chunk":        func(b []byte) { _, _ = files.ParseChunk(b) },
		"mailbox.Deposit":    func(b []byte) { _, _ = mailbox.ParseDeposit(b) },
		"mailbox.Fetch":      func(b []byte) { _, _ = mailbox.ParseFetch(b) },
		"mailbox.FetchMany":  func(b []byte) { _, _ = mailbox.ParseFetchMany(b) },
		"mailbox.Items":      func(b []byte) { _, _ = mailbox.ParseItems(b) },
		"mailbox.Forward":    func(b []byte) { _, _ = mailbox.ParseForward(b) },
		"objects.ParseLink":  func(b []byte) { _, _ = objects.ParseLink("echofog://join?v=2&card=" + string(b)) },
		"links.Open":         func(b []byte) { _, _ = links.Open("echofog://join?v=2&card="+string(b), time.Unix(0, 0)) },
		"app.parseInvite":    func(b []byte) { _, _ = (&GroupBook{}).parseInvite(linkPrefix + string(b)) },
		"devlink.Invitation": func(b []byte) { _, _ = devlink.ParseInvitation(devlink.Scheme + "?d=" + string(b)) },
		"devlink.Inbox":      func(b []byte) { new(devlink.Inbox).Take("fogl1|pkg|0/1|" + string(b)) },
		"devlink.DeviceCard": func(b []byte) { _, _ = devlink.OpenDeviceCard(b) },
		"objects.DeviceList": func(b []byte) { _, _ = objects.VerifyKeptDeviceList(b) },
		"frame.Reject":       func(b []byte) { _, _ = frame.ParseReject(b) },
	}
	for name, parse := range parsers {
		var worst uint64
		for _, in := range inputs {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			parse(in)
			runtime.ReadMemStats(&after)
			worst = max(worst, after.TotalAlloc-before.TotalAlloc)
		}
		t.Logf("%-22s %8d KiB", name, worst>>10)
		if worst > limit {
			t.Errorf("%s allocated %d KiB for %d KiB of input", name, worst>>10, size>>10)
		}
	}
}

// A pasted text of very many words after the prefix is read at a cost that grows with its length, not with its square.
func TestAPastedTextOfManyWordsIsReadCheaply(t *testing.T) {
	text := linkPrefix + strings.Repeat(" a", 32<<10)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := (&GroupBook{}).parseInvite(text)
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("junk read as an invitation")
	}
	kib := (after.TotalAlloc - before.TotalAlloc) >> 10
	t.Logf("%d KiB of text: %d KiB allocated", len(text)>>10, kib)
	if kib > 16<<10 {
		t.Fatalf("%d KiB allocated for %d KiB of text", kib, len(text)>>10)
	}
}
