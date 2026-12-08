package app

import (
	"encoding/json"
	"strings"
)

// WorstAliveLen is the size of the largest alive this build can send (stage.md §10, M8): every member at its longest.
func WorstAliveLen() int {
	hex64 := strings.Repeat("a", 64)
	sw := map[string]json.RawMessage{}
	for _, n := range []string{"throw", "whisper", "stage", "dice", "danmaku", "scrawl", "clip", "knock"} {
		sw[n] = json.RawMessage("false")
	}
	sm := 1
	w := callWire{V: 1, K: "alive", G: hex64, R: strings.Repeat("r", 32), C: strings.Repeat("c", 128), O: hex64, D: hex64, F: hex64,
		S: sw, DV: 1, SL: strings.Repeat("s", 43), WV: 1, WK: strings.Repeat("k", 43), SK: strings.Repeat("k", 43),
		SV: 1, SN: 2147483647, SM: &sm, SR: strings.Repeat("h", 11)}
	b, _ := json.Marshal(w)
	return len(callPrefix) + len(b)
}

// HoldCallBook locks the book of calls, as a handler of an announcement does, and returns the release.
func (a *App) HoldCallBook() func() {
	a.gc.mu.Lock()
	return a.gc.mu.Unlock
}

// StageScans is how many times the judge scanned the members of a group (Н2: it must not do so for every unit).
func StageScans() int64 { return stageScans.Load() }

// SignAnnounceForTest is the `sk` this node announces for a call, by the call's secret as the app names it.
func (a *App) SignAnnounceForTest(callID string) string { return a.signAnnounce(callID) }
