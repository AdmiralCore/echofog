package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// an album stays open for further files only while it is the sender's latest run, is not full and is young
func TestAnAlbumIsOpenOnlyWhileItIsTheLatestRunYoungAndNotFull(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	item := func(id string, i int, age time.Duration) convlog.Message {
		return convlog.Message{Mine: true, TS: now.Add(-age).UnixMilli(), File: &convlog.FileRef{ID: fmt.Sprint(i)},
			Metadata: fmt.Sprintf(`{"album":{"id":%q,"i":%d,"n":10}}`, id, i)}
	}
	run := func(n int, age time.Duration) (out []convlog.Message) {
		for i := 0; i < n; i++ {
			out = append(out, item("aa", i, age))
		}
		return out
	}
	theirs := convlog.Message{TS: now.UnixMilli(), Text: "чужое"}
	text := convlog.Message{Mine: true, TS: now.UnixMilli(), Metadata: `{"album":{"id":"aa","i":1,"n":10}}`}
	for _, c := range []struct {
		name string
		msgs []convlog.Message
		want bool
	}{
		{"one file", run(1, time.Second), true},
		{"nine files, another member between", append(run(9, time.Second), theirs), true},
		{"ten files", run(10, time.Second), false},
		{"older than the window", run(3, 31*time.Second), false},
		{"the first is older than the window", append([]convlog.Message{item("aa", 0, 31*time.Second)}, item("aa", 1, time.Second)), false},
		{"another message of mine since", append(run(2, time.Second), convlog.Message{Mine: true, TS: now.UnixMilli()}), false},
		{"a text with the tag is not a file", []convlog.Message{text}, false},
		{"another album", []convlog.Message{item("bb", 0, time.Second)}, false},
		{"nothing", nil, false},
	} {
		newestFirst := slices.Clone(c.msgs) // the cases are written in the order of writing; the log pages backwards
		slices.Reverse(newestFirst)
		if got := albumOpen(newestFirst, "aa", now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
