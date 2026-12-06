package convlog

import (
	"testing"
)

// FuzzIngestKindBodies feeds one signed event of every kind (the polls 19 and 20, the broadcast channel,
// the looks, the keys) with a body of the fuzzer's making: whatever the body, applying the event and
// reading the conversation back must not panic. The founder signs, so the body reaches its view.
func FuzzIngestKindBodies(f *testing.F) {
	fz := fuzzWorld()
	seed := func(k uint32, b []byte) { f.Add(k, uint8(1), b) }
	seed(KindPollVote, mustMarshal(&PollVoteBody{Choices: []uint32{0, 1}}))
	seed(KindPollVote, mustMarshal(&PollVoteBody{Choices: make([]uint32, 300)}))
	seed(KindPollClose, nil)
	seed(KindChannel, mustMarshal(&ChannelBody{Id: "b", Name: "news", Broadcast: true, ReadOnly: true}))
	seed(KindChannel, mustMarshal(&ChannelBody{Id: "v", Name: "room", Voice: true, Broadcast: true}))
	seed(KindMsg, mustMarshal(&MsgBody{Text: "poll", Att: goodAtt()}))
	seed(KindPixel, mustMarshal(&PixelBody{}))
	seed(KindSound, mustMarshal(&SoundBody{}))
	seed(KindReach, mustMarshal(&ReachBody{}))
	seed(KindMemberKeys, mustMarshal(&MemberKeysBody{}))
	seed(KindGroupMeta, mustMarshal(&GroupMetaBody{}))
	seed(KindGroupLook, mustMarshal(&GroupLookBody{}))
	seed(KindMemberProfile, mustMarshal(&MemberProfileBody{}))
	seed(KindAvatar, []byte{0x08, 0x01, 0x12, 0x04, 1, 2, 3, 4})
	seed(KindMember, mustMarshal(&MemberBody{Role: "member"}))
	seed(KindProfile, mustMarshal(&ProfileBody{}))
	seed(KindThread, mustMarshal(&ThreadBody{}))
	seed(KindClose, mustMarshal(&CloseBody{}))
	var n uint64 = 100
	f.Fuzz(func(t *testing.T, kind uint32, ref uint8, body []byte) {
		fz.mu.Lock()
		defer fz.mu.Unlock()
		kind = 1 + kind%24 // the kinds this build knows and a few past them
		n++
		var target []byte
		if len(fz.ids) > 0 && ref > 0 {
			id := fz.ids[int(ref)%len(fz.ids)]
			target = id[:]
		}
		raw := fz.eventIn(fz.group, fz.founder, n, n, kind, target, body)
		if id, ok, _ := fz.log.Ingest(fz.group, raw); ok && len(fz.ids) < 64 {
			fz.ids = append(fz.ids, id)
		}
		_, _, _ = fz.log.History(fz.group, "", 20)
		_ = fz.log.Channels(fz.group)
		_ = fz.log.Roles(fz.group)
		_, _ = fz.log.Meta(fz.group)
	})
}
