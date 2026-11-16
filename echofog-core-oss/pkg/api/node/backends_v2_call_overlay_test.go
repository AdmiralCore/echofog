package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The screen gets the events of the overlay as DTOs: what the node accepted, nothing more, and nothing
// when there is nothing.
func TestOverlayEventsReachTheScreenAsDTOs(t *testing.T) {
	if scrawlDTO(nil) != nil || danmakuDTO(nil) != nil {
		t.Fatal("a missing payload became a DTO")
	}
	s := scrawlDTO(&app.ScrawlSeg{Color: 7, Width: 2, Points: []app.ScrawlPoint{{T: 0, X: 1, Y: 2}, {T: 40, X: 3, Y: 4}}})
	if s.Color != 7 || s.Width != 2 || len(s.Points) != 2 || s.Points[1] != (ScrawlPointDTO{T: 40, X: 3, Y: 4}) {
		t.Fatalf("%+v", s)
	}
	d := danmakuDTO(&app.DanmakuMsg{Text: "привет", Tone: "joy"})
	if d.Text != "привет" || d.Tone != "joy" {
		t.Fatalf("%+v", d)
	}
}

func TestDiceEventReachesTheScreenAsADTO(t *testing.T) {
	if diceDTO(nil) != nil {
		t.Fatal("a missing roll became a DTO")
	}
	d := diceDTO(&app.DiceView{Roll: "r", Opener: "o", Sides: 20, Phase: "result", Parts: []string{"a", "b"}, Value: 17, Verified: true, Reroll: 1})
	if d.Roll != "r" || d.Sides != 20 || d.Phase != "result" || len(d.Parts) != 2 || d.Value != 17 || !d.Verified || d.Reroll != 1 {
		t.Fatalf("%+v", d)
	}
}
