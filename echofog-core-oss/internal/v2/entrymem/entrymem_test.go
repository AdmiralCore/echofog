package entrymem

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/store"
)

var start = time.Unix(1_800_000_000, 0)

type kv map[string][]byte

func (m kv) Get(k []byte) ([]byte, error) {
	if v, ok := m[string(k)]; ok {
		return v, nil
	}
	return nil, store.ErrNotFound
}
func (m kv) Put(k, v []byte) error { m[string(k)] = append([]byte(nil), v...); return nil }

func card(t *testing.T, name string, life time.Duration) *objects.Card {
	t.Helper()
	return cardNaming(t, name, life, "example.com")
}

func cardNaming(t *testing.T, name string, life time.Duration, serverName string) *objects.Card {
	t.Helper()
	seed := func(what string) []byte {
		h := sha256.Sum256([]byte("entrymem " + name + what))
		return h[:]
	}
	account, _ := keys.NewEd25519Signer(seed("account"))
	device, _ := keys.NewEd25519Signer(seed("device"))
	x := keys.New(keys.X25519, seed("x25519"))
	sni, err := objects.Marshal(&pb.SuiteParams{Sni: serverName})
	if err != nil {
		t.Fatal(err)
	}
	until := uint64(start.Add(life).Unix())
	devices, err := objects.SealDeviceList(account, 1, until, &pb.DeviceList{Devices: []*pb.Device{{Key: device.Public(), Added: uint64(start.Unix())}}})
	if err != nil {
		t.Fatal(err)
	}
	env, err := objects.SealCard(device, 1, until, &pb.NodeCard{ProtoVer: 200, HsKey: x, L1Suites: []uint32{1, 2},
		Account: account.Public(), Devices: devices, Scope: uint32(objects.ScopePublic),
		MaskKeys: []*pb.MaskKey{{Key: x, NotAfter: until}},
		Addrs:    []*pb.Addr{{Suite: objects.SuiteReality2QUIC, Host: "192.0.2.10", Port: 443, Mask: 1, Params: sni}}, Release: "test"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := objects.VerifyCard(env, start)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const long = 6 * 24 * time.Hour // a card lives at most a week; what is remembered of it lasts longer

func names(m *Memory) (out [][32]byte) {
	for _, l := range m.Lines() {
		out = append(out, l.Device)
	}
	return out
}

func TestWhatIsNotedSurvivesARestartAndCanBeForgotten(t *testing.T) {
	now, disk := start, kv{}
	clock := func() time.Time { return now }
	m := Open(disk, clock)
	a := card(t, "a", long)
	m.Note(a, RoleEntry)
	again := Open(disk, clock)
	if got := again.List(); len(got) != 1 || got[0].Device != a.DeviceID || got[0].Role != RoleEntry || !got[0].LastOK.Equal(start) {
		t.Fatalf("after a restart: %+v", got)
	}
	again.Forget(a.DeviceID)
	if n := len(Open(disk, clock).List()); n != 0 {
		t.Fatalf("%d after forgetting", n)
	}
}

func TestARecordLastsThirtyDaysFromItsLastSuccess(t *testing.T) {
	now := start
	m := Open(kv{}, func() time.Time { return now })
	a := card(t, "a", long)
	m.Note(a, RoleEntry)
	now = start.Add(29 * 24 * time.Hour)
	if len(m.Lines()) != 1 {
		t.Fatal("gone before thirty days")
	}
	now = start.Add(31 * 24 * time.Hour)
	if len(m.Lines()) != 0 || len(m.List()) != 0 {
		t.Fatal("kept past thirty days")
	}
}

func TestPastTheCapTheMostFailedGoesAndTheBestComesFirst(t *testing.T) {
	now := start
	m := Open(kv{}, func() time.Time { return now })
	var all []*objects.Card
	for i := range Max {
		c := card(t, fmt.Sprint(i), long)
		all = append(all, c)
		now = start.Add(time.Duration(i) * time.Minute)
		m.Note(c, RoleEntry)
	}
	m.Failed(all[5].DeviceID)
	extra := card(t, "extra", long)
	now = start.Add(2 * time.Hour)
	m.Note(extra, RoleMailbox)
	got := names(m)
	if len(got) != Max || got[0] != extra.DeviceID {
		t.Fatalf("%d kept, the newest is not first", len(got))
	}
	for _, d := range got {
		if d == all[5].DeviceID {
			t.Fatal("the one that failed was kept")
		}
	}
	m.Failed(extra.DeviceID)
	if names(m)[0] == extra.DeviceID {
		t.Fatal("one that failed is still tried first")
	}
}

// What is remembered is a line the entry list takes: the address, the mask and the device that must answer.
func TestARememberedNodeIsAnEntryLine(t *testing.T) {
	m := Open(kv{}, func() time.Time { return start })
	a := card(t, "a", long)
	m.Note(a, RoleEntry)
	lines := m.Lines()
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	es, err := bootstrap.Parse(lines[0].Text, start)
	if err != nil || len(es) != 1 || es[0].Kind != bootstrap.KindDevice || es[0].Device != a.DeviceID || es[0].Addr.GetHost() != "192.0.2.10" {
		t.Fatalf("%q: %v %+v", lines[0].Text, err, es)
	}
}

// A node the user has told to forget is not written down again while the session with it lasts.
func TestAForgottenNodeIsNotNotedAgainInThisRun(t *testing.T) {
	m := Open(kv{}, func() time.Time { return start })
	a := card(t, "a", long)
	m.Note(a, RoleRelay)
	m.Forget(a.DeviceID)
	m.Note(a, RoleRelay)
	if n := len(m.List()); n != 0 {
		t.Fatalf("%d after forgetting", n)
	}
}

// What a node writes in its card does not make lines of its own in the list.
func TestACardCannotAddLinesToTheMemory(t *testing.T) {
	m := Open(kv{}, func() time.Time { return start })
	other := "noise3://198.51.100.7:4430?mask=" + strings.Repeat("02", 32)
	for i, name := range []string{"a.example\n" + other, "a.example&device=" + strings.Repeat("03", 32), "a.example#x"} {
		m.Note(cardNaming(t, fmt.Sprint("bad", i), long, name), RoleEntry)
	}
	if l := m.Lines(); len(l) != 0 {
		t.Fatalf("remembered %q", l[0].Text)
	}
}
