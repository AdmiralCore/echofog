package app

import (
	"encoding/json"
	"testing"
)

func announcement(t *testing.T, w callWire) string {
	t.Helper()
	b, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	return callPrefix + string(b)
}

func TestCallRoomAge(t *testing.T) {
	age := func(n uint32) *uint32 { return &n }
	for _, kind := range []string{"call", "alive"} {
		for _, n := range []uint32{0, 7, maxRoomAge} {
			w, _, ok := parseCallWire(builtinEvents, announcement(t, callWire{V: 1, K: kind, G: "g", R: "r", C: "c", AG: age(n), LV: true}))
			if !ok || w.AG == nil || *w.AG != n || !w.LV {
				t.Errorf("%s, age %d: %v %+v", kind, n, ok, w)
			}
		}
		if _, _, ok := parseCallWire(builtinEvents, announcement(t, callWire{V: 1, K: kind, G: "g", R: "r", C: "c", AG: age(maxRoomAge + 1)})); ok {
			t.Errorf("%s: an age above the limit was taken", kind)
		}
	}
	old := callPrefix + `{"v":1,"k":"alive","g":"g","r":"r","c":"c"}`
	if w, _, ok := parseCallWire(builtinEvents, old); !ok || w.AG != nil || w.LV {
		t.Errorf("an announcement of the old kind: %v %+v", ok, w)
	}
	for _, bad := range []string{`"ag":-1`, `"ag":1.5`, `"ag":"7"`, `"ag":4294967296`, `"lv":1`, `"Ag":7`, `"AG":7`, `"LV":true`} {
		if _, _, ok := parseCallWire(builtinEvents, callPrefix+`{"v":1,"k":"alive","g":"g","r":"r","c":"c",`+bad+`}`); ok {
			t.Errorf("%s was taken", bad)
		}
	}
}
