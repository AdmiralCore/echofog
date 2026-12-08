package app

import "testing"

func TestRoomAnnouncementWire(t *testing.T) {
	head := callPrefix + `{"v":1,"k":"alive","g":"g","r":"r","c":"c",`
	for _, good := range []string{`"nm":0`, `"nm":256`, `"nc":"AAAAAAAAAAA"`} {
		if _, _, ok := parseCallWire(builtinEvents, head+good+`}`); !ok {
			t.Errorf("%s was dropped", good)
		}
	}
	for _, bad := range []string{`"nm":257`, `"nm":-1`, `"nm":"1"`, `"nc":"AAAAAAAAAA"`, `"nc":"AAAAAAAAAAAA"`, `"nc":"!!!!!!!!!!!"`, `"nc":7`, `"NM":1`, `"Nc":"AAAAAAAAAAA"`} {
		if _, _, ok := parseCallWire(builtinEvents, head+bad+`}`); ok {
			t.Errorf("%s was taken", bad)
		}
	}
	if w, _, ok := parseCallWire(builtinEvents, callPrefix+`{"v":1,"k":"enter","g":"g","r":"r"}`); !ok || w.K != "enter" {
		t.Error("enter was dropped")
	}
	for _, bad := range []string{`{"v":1,"k":"enter","g":"g"}`, `{"v":1,"k":"enter","g":"g","r":"r","c":"c"}`, `{"v":1,"k":"alive","g":"g","r":"r"}`} {
		if _, _, ok := parseCallWire(builtinEvents, callPrefix+bad); ok {
			t.Errorf("%s was taken", bad)
		}
	}
}
