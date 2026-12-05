package app

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/node"
)

type movingClock struct{ t time.Time }

func (c *movingClock) Now() time.Time { return c.t }

// A record is written again for the cards in it at most once in six hours in a space, and the journal
// says so without the space or the card.
func TestARecordIsWrittenAgainForItsCardsOnceInSixHours(t *testing.T) {
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(old)
	clk := &movingClock{t: time.Unix(1_800_000_000, 0)}
	a := &App{cfg: Config{Clock: clk}}
	ext, _ := spaceMailOf(cardRT{}, "g")
	body := reachBody(node.GroupWay{Card: []byte("card"), Secret: make([]byte, 16), NotAfter: 1_900_000_000}, ext)
	cur := convlog.Reach{Queue: &convlog.ReachBox{Anchor: ext.Queue.Anchor, Queue: ext.Queue.Queue, NotAfter: ext.Queue.NotAfter}, SealKey: ext.SealKey}
	for _, an := range ext.Anchors {
		cur.Anchors = append(cur.Anchors, convlog.ReachMail{Node: an.Node, HS: an.Hs, Card: []byte("ends soon")})
	}
	first, second := convlog.Group("first-space-id"), convlog.Group("second-space-id")
	for _, s := range []struct {
		after time.Duration
		space convlog.Conv
		keep  bool
	}{{0, first, false}, {0, first, true}, {6*time.Hour - time.Second, first, true}, {0, second, false}, {time.Second, first, false}} {
		clk.t = clk.t.Add(s.after)
		if got := a.keepRecord(s.space, cur, body); got != s.keep {
			t.Fatalf("at %v in %s: kept %v, want %v", clk.t.Unix(), s.space.Group, got, s.keep)
		}
	}
	got := out.String()
	if n := strings.Count(got, `msg="delivery: reach record written again"`); n != 3 {
		t.Fatalf("%d lines, want 3:\n%s", n, got)
	}
	if strings.Contains(got, "space-id") || strings.Contains(got, "ends soon") {
		t.Fatalf("the journal holds too much:\n%s", got)
	}
}
