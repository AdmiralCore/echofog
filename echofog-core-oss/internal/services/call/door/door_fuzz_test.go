package door

import "testing"

func FuzzDecodeMsg(f *testing.F) {
	f.Add(`fogcall2:{"v":1,"k":"knock","g":"g","c":"d1.` + "0000000000000000000000000000000000000000000000000000000000000000" + `","kp":"` + "00000000000000000000000000000000000000000000000000000000000000ff" + `","ch":"00000000000000000000000000000000"}`)
	f.Add(`fogcall2:{"v":1,"k":"admit","g":"g","Tk":"x"}`)
	f.Add(`fogcall2:{"v":1,"k":"call"}`)
	f.Fuzz(func(t *testing.T, s string) {
		m, ok := DecodeMsg(s)
		if !ok {
			return
		}
		// what is accepted obeys the limits the spec sets
		if len(s) > maxMetadata || len(m.G) > maxName || len(m.R) > maxName || len(m.TK) > maxTK {
			t.Fatalf("accepted past a limit: %q", s)
		}
	})
}

func FuzzParseManifest(f *testing.F) {
	f.Add([]byte("EFDM\x01"))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := ParseManifest(b)
		if err != nil {
			return
		}
		if got := m.Bytes(); string(got) != string(b) {
			// an accepted manifest re-encodes to the same bytes only when its lists were sorted
			if _, err := ParseManifest(got); err != nil {
				t.Fatalf("an accepted manifest does not re-encode: %v", err)
			}
		}
	})
}

func FuzzParseTicket(f *testing.F) {
	f.Add([]byte("EFDT\x01"))
	f.Fuzz(func(t *testing.T, b []byte) {
		tk, why := parseTicket(b)
		if why == "" && (len(b) > maxTicket || len(tk.sig) != 64) {
			t.Fatalf("accepted a malformed ticket of %d bytes", len(b))
		}
	})
}
