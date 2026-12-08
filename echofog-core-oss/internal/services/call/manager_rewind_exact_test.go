//go:build !android && !ios

package call

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// PIC-KF-2: with a key picture only every 10 s, going back lands exactly where it was asked and a clip is
// exactly as long as it was asked. The replay starts at the key picture before the target, hands the pictures
// up to the target to the decoder at once (a short scroll) and plays on at the pace they arrived from there.

const frameDur = time.Second / 30

func TestRewind_ExactLanding_TheRunUpToTheTargetGoesAtOnceThenAtPace(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 37*time.Second, 300) // a key picture every 10 s: the one before the target is 7 s earlier (at 20 s)
	st, err := v.cm.RewindStream("s", 10*time.Second)
	require.NoError(t, err)
	assert.InDelta(t, float64(10*time.Second), float64(st.Behind), float64(frameDur), "it lands where it was asked, to the frame, not up to 7 s earlier")

	time.Sleep(300 * time.Millisecond)
	n1 := v.sink.replayed()
	assert.GreaterOrEqual(t, n1, 205, "the 7 s run-up (210 pictures) reached the decoder at once, not at the pace it arrived")
	time.Sleep(500 * time.Millisecond)
	n2 := v.sink.replayed()
	assert.InDelta(t, 15, n2-n1, 6, "from the target on it plays at the pace of the stream: about 30 pictures a second")
}

func TestRewind_ExactLanding_TheSoundStartsAtTheTarget(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 37*time.Second, 300)
	_, err := v.cm.RewindStream("s", 10*time.Second)
	require.NoError(t, err)
	time.Sleep(300 * time.Millisecond)
	_, a, _ := v.sink.counts()
	live := 37 * 30 * 2 // the live packets of sound that reached the sink before the rewind
	assert.Less(t, a-live, 40, "the sound of the run-up is not played: only what follows the target")
}

func TestRewind_ExactLanding_AWindowShorterThanAskedStartsAtTheOldestKeyPicture(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 12*time.Second, 300) // one key picture, at 0
	st, err := v.cm.RewindStream("s", 20*time.Second)
	require.NoError(t, err)
	assert.True(t, st.Short)
	assert.InDelta(t, float64(12*time.Second), float64(st.Behind), float64(frameDur), "as far as the oldest key picture")
	time.Sleep(200 * time.Millisecond)
	assert.Less(t, v.sink.replayed(), 40, "nothing to run up to: it plays at the pace from the start")
}

func TestRewind_ExactClip_TenSecondsIsTenSecondsWithKeyPicturesEveryTen(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.send("s", 37*time.Second, 300)
	clip, err := v.cm.ExportClip("s", 10*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(clip.Path) })
	assert.InDelta(t, float64(10*time.Second), float64(clip.Info.Duration), float64(frameDur), "it lasts what was asked, to the frame (it was 7 s)")

	b, err := os.ReadFile(clip.Path)
	require.NoError(t, err)
	var p pmp4.Presentation
	require.NoError(t, p.Unmarshal(bytes.NewReader(b)))
	var decoded uint64
	for _, tr := range p.Tracks {
		if tr.ID == 1 {
			for _, s := range tr.Samples {
				decoded += uint64(s.Duration)
			}
		}
	}
	// the decoder starts at the key picture 7 s before the start: the file holds 17 s of pictures, the edit list shows the last 10
	assert.InDelta(t, 17.0, float64(decoded)/90000, 0.2, "pictures from the key picture on")
}

func TestRewind_ExactClip_ShorterThanTheWindowKeepsItsOldBehaviour(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.send("s", 40*time.Second, 60)
	clip, err := v.cm.ExportClip("s", 30*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(clip.Path) })
	assert.InDelta(t, float64(30*time.Second), float64(clip.Info.Duration), float64(frameDur))
}
