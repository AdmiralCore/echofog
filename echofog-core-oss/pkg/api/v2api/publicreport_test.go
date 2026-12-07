package v2api

import (
	"strings"
	"testing"
)

// The corpus: everything that points at somebody, planted into every kind of line a report has.
func TestAPublicReportNamesNobody(t *testing.T) {
	const (
		node    = "9f3a1c07b2d4e8f1a0b9c8d7e6f5a4b3c2d1e0f9a8b7c6d5e4f3a2b1c0d9e8f7"
		device  = "5be01dd0aa11bb22cc33dd44ee55ff6600112233445566778899aabbccddeeff"
		akey    = "akey1qpzry9x8gf2tvdw0s3jn54khce6mua7lqpzry9x8gf2tvdw0s3"
		secret  = "Q29tcGxldGVseVNlY3JldEtleTAxMjM0NTY3ODk+/w=="
		contact = "Таня Воронова"
		group   = "Beekeepers"
	)
	secrets := []string{
		"203.0.113.77", "198.51.100.4", "2001:db8::5", "fe80::1c2b:3aff:fe4d:5e6f", "10.1.2.3", "47123", "8455", "51820",
		node, node[:8], device, device[:12], "12345678", akey, secret,
		contact, "таня воронова", group, "relay.example.org", "echofog://join", "https://", "AAAABBBBCCCC",
		"someone@example.org", `Users\vasya`, "/home/vasya", "123e4567-e89b-12d3-a456-426614174000",
	}
	text := strings.Join([]string{
		"app: 2.0.0-rc1  protocol: 2  os: windows/amd64",
		"country: PL (guess)",
		"sessions: 2  direct 1  relay 1  paths: 3  standby: 1",
		"suite 0x1301: 2",
		"10:15:02 WARN dial failed addr=203.0.113.77:47123 relay=198.51.100.4:8455 reason=timeout attempt=3",
		"10:15:03 WARN no path to [2001:db8::5]:51820 and fe80::1c2b:3aff:fe4d:5e6f%12",
		"10:15:04 ERROR sync dir=out with=" + node[:8] + " peer=" + node + " device=" + device + " bytes=40960000",
		"10:15:05 WARN again with=" + node[:8] + " device=" + device[:12] + " space=12345678",
		"10:15:06 ERROR bad card " + akey + " secret " + secret,
		"10:15:07 WARN message from " + contact + " (таня воронова) in " + group + " name=\"" + contact + "\"",
		"10:15:08 WARN lookup relay.example.org:8455 and 10.1.2.3 port=8455 listen=:51820",
		"10:15:09 ERROR link echofog://join/AAAABBBBCCCC?n=10.1.2.3 and https://example.org/i#x",
		"10:15:10 ERROR open C:\Users\vasya\AppData\x.db and /home/vasya/.echofog/db: someone@example.org",
		"10:15:11 WARN call 123e4567-e89b-12d3-a456-426614174000 ended code=relay-required",
	}, "\n")
	got := PublicReport(text, []string{contact, group, "", "x"})
	for _, s := range secrets {
		if strings.Contains(strings.ToLower(got), strings.ToLower(s)) {
			t.Errorf("%q is still in the report", s)
		}
	}
	for _, s := range []string{
		"app: 2.0.0-rc1  protocol: 2  os: windows/amd64", "country: PL (guess)", "sessions: 2  direct 1  relay 1  paths: 3  standby: 1",
		"suite 0x1301: 2", "10:15:02 WARN dial failed", "reason=timeout attempt=3", "bytes=40960000", "code=relay-required", "10:15:11",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("%q was lost", s)
		}
	}
	// one ID has one label through the report, short or whole, and another ID has another
	lines := strings.Split(got, "\n")
	label := func(line, key string) string {
		_, rest, _ := strings.Cut(line, " "+key+"=")
		v, _, _ := strings.Cut(rest, " ")
		return v
	}
	n, d := label(lines[6], "with"), label(lines[6], "device")
	if n == "" || d == "" || n == d {
		t.Fatalf("labels %q and %q in %q", n, d, lines[6])
	}
	if label(lines[6], "peer") != n || label(lines[7], "with") != n || label(lines[7], "device") != d {
		t.Errorf("labels are not stable:\n%s\n%s", lines[6], lines[7])
	}
	if t.Failed() {
		t.Log(got)
	}
}
