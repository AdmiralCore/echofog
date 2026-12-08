package app_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// A member without a way writes its mail alone into the log of a space, once, and the others read it.
func TestAMemberWithoutAWayPublishesItsMail(t *testing.T) {
	w, ns, id := team(t, 2)
	alice := ns[0]
	c := convlog.Group(id)
	count := func(n int) (records, keys int) {
		l := ns[n].eng.Log()
		return len(l.Reaches(c)), len(l.MemberKEMKeys(c))
	}
	app.PublishMailAlone(alice.app, id)
	w.drain()
	if r, k := count(1); r != 1 || k != 1 {
		t.Fatalf("the other sees %d records and %d keys", r, k)
	}
	before := ns[0].eng.Log().Reaches(c)
	app.PublishMailAlone(alice.app, id)
	for pub, r := range ns[0].eng.Log().Reaches(c) {
		if r.Reg != before[pub].Reg {
			t.Fatal("the same record was written again")
		}
	}
}
