package convsync

import (
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// PrefRule is the notification choice of one channel (or the "*" of a whole space) of a conversation, as a device
// carries it to another: the rule, if one was set, and the unix time the silence runs to.
type PrefRule struct {
	Conv    string `json:"c"`
	Channel string `json:"h,omitempty"`
	Rule    int    `json:"r"` // the Mode, or -1: no rule
	Mute    int64  `json:"m,omitempty"`
}

const maxPrefRules = 20000

// ExportRules lists the rules and the silences this device keeps, one entry for each channel that has either.
func (p *Prefs) ExportRules() []PrefRule {
	by := map[string]*PrefRule{}
	get := func(conv, ch string) *PrefRule {
		k := conv + "/" + ch
		r := by[k]
		if r == nil {
			r = &PrefRule{Conv: conv, Channel: ch, Rule: -1}
			by[k] = r
		}
		return r
	}
	split := func(rest string) (string, string, bool) {
		conv, ch, ok := strings.Cut(rest, "/")
		var id convlog.ConvID
		return conv, ch, ok && parseConv(conv, &id)
	}
	if ents, err := p.scanAll("mode/"); err == nil {
		for _, e := range ents {
			if conv, ch, ok := split(strings.TrimPrefix(string(e.Key), "mode/")); ok && len(e.Value) == 1 && Mode(e.Value[0]) <= ModeNone {
				get(conv, ch).Rule = int(e.Value[0])
			}
		}
	}
	if ents, err := p.scanAll("muteuntil/"); err == nil {
		for _, e := range ents {
			if conv, ch, ok := split(strings.TrimPrefix(string(e.Key), "muteuntil/")); ok && len(e.Value) == 8 {
				var id convlog.ConvID
				parseConv(conv, &id)
				get(conv, ch).Mute = p.MuteUntil(id, ch)
			}
		}
	}
	out := make([]PrefRule, 0, len(by))
	for _, r := range by {
		out = append(out, *r)
	}
	return out
}

// ImportRules sets the rules and silences of another device. Entries that are not well formed are left out; it
// returns how many were taken. Taking the same list twice changes nothing.
func (p *Prefs) ImportRules(list []PrefRule) int {
	n := 0
	for _, r := range list {
		var id convlog.ConvID
		if !parseConv(r.Conv, &id) || len(r.Channel) > 64 || r.Rule < -1 || r.Rule > int(ModeNone) {
			continue
		}
		if r.Channel != "" && r.Channel != "*" && !plainID(r.Channel) {
			continue
		}
		if r.Rule >= 0 {
			if p.SetMode(id, r.Channel, Mode(r.Rule)) != nil {
				continue
			}
		}
		if r.Mute > 0 {
			_ = p.SetMuteUntil(id, r.Channel, r.Mute)
		}
		n++
	}
	return n
}

// plainID: a channel or category id is of a-z, 0-9 and "-".
func plainID(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return s != ""
}

// scanAll reads every record under prefix, a page at a time (up to maxPrefRules).
func (p *Prefs) scanAll(prefix string) ([]store.Entry, error) {
	var out []store.Entry
	var start []byte
	for len(out) < maxPrefRules {
		page, err := p.kv.ScanFrom([]byte(prefix), start, store.MaxScanLimit)
		if err != nil {
			return out, err
		}
		if len(page) == 0 {
			break
		}
		out = append(out, page...)
		start = page[len(page)-1].Key
	}
	return out, nil
}
