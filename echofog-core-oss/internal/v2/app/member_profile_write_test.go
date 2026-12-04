package app_test

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// writeClock calls the armed hook once, at the first look at the time made by the write of a profile
// record: the moment between reading what to say and saying it.
type writeClock struct {
	app.Clock
	hook *func()
}

func (c writeClock) Now() time.Time {
	if f := *c.hook; f != nil {
		pc := make([]uintptr, 8)
		fr := runtime.CallersFrames(pc[:runtime.Callers(2, pc)])
		for {
			x, more := fr.Next()
			if strings.HasSuffix(x.Function, ".publishProfile") {
				*c.hook = nil
				f()
				break
			}
			if !more {
				break
			}
		}
	}
	return c.Clock.Now()
}

// A change that comes while the record of the previous one is being written still goes out, also when it
// goes back to what the others see until that record arrives.
func TestAChangeDuringTheWriteIsNotLost(t *testing.T) {
	for _, tc := range []struct{ name, before, written, during string }{
		{"a new name", "", "Аня", "Анна"},
		{"back to the name before", "Аня", "Борис", "Аня"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hook func()
			groupWorldConfig = func(c *app.Config) { c.Clock = writeClock{c.Clock, &hook} }
			defer func() { groupWorldConfig = nil }()
			w, ns, id := team(t, 2)
			alice, bob := ns[0], ns[1]
			ctx := context.Background()
			set := func(name string) {
				if err := alice.app.SetOwnProfile(ctx, name, nil); err != nil {
					t.Error(err)
				}
			}
			if tc.before != "" {
				set(tc.before)
				w.pass(31 * time.Second)
				w.pass(11 * time.Minute)
			}
			set(tc.written)
			fired := false
			hook = func() { fired = true; set(tc.during) }
			w.pass(31 * time.Second)
			if !fired {
				t.Fatal("the hook did not fire")
			}
			for range 6 {
				w.pass(10 * time.Minute)
				alice.app.MaintainProfiles(ctx)
				w.drain()
			}
			if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != tc.during {
				t.Fatalf("an hour later the other sees %q, the last change was %q", m.Name, tc.during)
			}
		})
	}
}
