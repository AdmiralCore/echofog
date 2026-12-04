package webmogg

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/voice"
)

// testdata/tone.webm is 2 s of a 440 Hz tone recorded by Chromium's own MediaRecorder (audio/webm;codecs=opus,
// mono): 36 blocks of 60 ms in 8 clusters, the segment and the clusters of unknown size.
const (
	clipPackets = 36
	clipMillis  = 2160
	clipAudio   = 6444 // bytes of the Opus packets
)

func clip(t testing.TB) []byte {
	b, err := os.ReadFile("testdata/tone.webm")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// oggPackets splits the audio of an Ogg stream (every page after the two headers) into packets.
func oggPackets(t *testing.T, ogg []byte) (packets [][]byte) {
	var open []byte
	for page := 0; len(ogg) > 0; page++ {
		if len(ogg) < 27 || string(ogg[:4]) != "OggS" {
			t.Fatalf("page %d is not a page", page)
		}
		segs := ogg[27 : 27+int(ogg[26])]
		body := ogg[27+len(segs):]
		used := 0
		for _, s := range segs {
			open = append(open, body[used:used+int(s)]...)
			used += int(s)
			if s < 255 {
				if page >= 2 {
					packets = append(packets, open)
				}
				open = nil
			}
		}
		ogg = body[used:]
	}
	return packets
}

func TestRemuxOfARealRecordingPassesTheVoiceCheck(t *testing.T) {
	webm := clip(t)
	ogg, err := Remux(webm)
	if err != nil {
		t.Fatal(err)
	}
	clean, ms, err := voice.Sanitize(ogg)
	if err != nil {
		t.Fatalf("Sanitize: %v", err)
	}
	if ms != clipMillis {
		t.Fatalf("lasts %d ms, want %d", ms, clipMillis)
	}
	packets := oggPackets(t, clean)
	if len(packets) != clipPackets {
		t.Fatalf("%d packets, want %d", len(packets), clipPackets)
	}
	// the packets are the recording's own, in its order, none decoded or lost
	total, at := 0, 0
	for i, p := range packets {
		j := bytes.Index(webm[at:], p)
		if j < 0 {
			t.Fatalf("packet %d is not in the recording after the one before", i)
		}
		at += j + len(p)
		total += len(p)
	}
	if total != clipAudio || at != len(webm) {
		t.Fatalf("%d bytes of audio ending at %d, want %d ending at %d", total, at, clipAudio, len(webm))
	}
}

// withTrack changes one byte of the OpusHead the recording carries.
func withHead(t *testing.T, off int, v byte) []byte {
	b := clip(t)
	i := bytes.Index(b, []byte("OpusHead"))
	if i < 0 {
		t.Fatal("no OpusHead in the clip")
	}
	b[i+off] = v
	return b
}

func TestRemuxRefusesWhatIsNotAMonoOpusRecording(t *testing.T) {
	whole := clip(t)
	for name, in := range map[string][]byte{
		"empty":        nil,
		"not webm":     []byte("OggS and nothing else"),
		"stereo":       withHead(t, 9, 2),
		"other codec":  bytes.Replace(clip(t), []byte("A_OPUS"), []byte("A_FLAC"), 1),
		"cut block":    whole[:len(whole)-5],
		"headers only": whole[:bytes.Index(whole, []byte{0x1f, 0x43, 0xb6, 0x75})],
	} {
		if _, err := Remux(in); !errors.Is(err, ErrWebM) {
			t.Errorf("%s: %v, want ErrWebM", name, err)
		}
	}
	if _, err := Remux(make([]byte, MaxInput+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversize: %v, want ErrTooLarge", err)
	}
}

// a recording has one track: the second is refused where it stands, so that a file full of empty track entries costs
// nothing
func TestRemuxRefusesASecondTrackAtOnce(t *testing.T) {
	whole := clip(t)
	at := bytes.Index(whole, []byte{0x16, 0x54, 0xae, 0x6b}) // Tracks
	if at < 0 {
		t.Fatal("no Tracks in the clip")
	}
	// Tracks of unstated length, then nothing but empty track entries
	in := append(append([]byte{}, whole[:at+4]...), 0x40, 0x02, 0xae, 0x80)
	for len(in)+2 <= MaxInput {
		in = append(in, 0xae, 0x80)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Remux(in)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrWebM) {
		t.Fatalf("%v, want ErrWebM", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 1<<20 {
		t.Fatalf("%d bytes allocated for a file of empty tracks", got)
	}
}

func FuzzRemux(f *testing.F) {
	whole := clip(f)
	f.Add(whole)
	f.Add(whole[:200])
	f.Fuzz(func(t *testing.T, in []byte) {
		out, err := Remux(in)
		if err != nil {
			return
		}
		if len(out) == 0 {
			t.Fatal("no error and no stream")
		}
		_, _, _ = voice.Sanitize(out)
	})
}
