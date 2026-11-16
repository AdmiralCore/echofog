package app

import (
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/wrapped"
)

// ErrBadPeriod reports a recap asked for a period that is not "YYYY-MM" or "YYYY".
var ErrBadPeriod = errors.New("app: the period is a month (YYYY-MM) or a year (YYYY)")

// ChatWrapped counts the recap of a group for a month or a year from this account's own conversation
// log (docs/protocol/v2/wrapped.md). It never goes to the network, never reads the reading device's clock
// and names nobody. With hide on, this account's own events are left out of it.
func (a *App) ChatWrapped(group, period string, hide bool) (wrapped.Result, error) {
	p, ok := wrapped.ParsePeriod(period)
	if !ok {
		return wrapped.Result{}, ErrBadPeriod
	}
	_, cv, c, _, err := a.grp(group)
	if err != nil {
		return wrapped.Result{}, err
	}
	log := cv.Log()
	var msgs []convlog.Message
	log.WalkMessages(c, func(m convlog.Message) bool {
		if m.TS >= p.From && m.TS < p.To {
			msgs = append(msgs, m)
		}
		return true
	})
	return wrapped.Count(msgs, p, wrapped.Options{Self: log.Self().String(), Hide: hide}), nil
}
