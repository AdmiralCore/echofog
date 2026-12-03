package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// TestFreshProfileJoinsByTheListOfTheBuild: a profile that was never given a bootstrap file joins
// through the signed list of the build; without list keys the same bytes give no entry.
func TestFreshProfileJoinsByTheListOfTheBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("starts two stores")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	serverDir, clientDir, plainDir := t.TempDir(), t.TempDir(), t.TempDir()
	for dir, role := range map[string]string{serverDir: "server", clientDir: "desktop", plainDir: "desktop"} {
		if _, err := createIdentity(dir, role); err != nil {
			t.Fatal(err)
		}
	}
	port := freeUDPPort(t)
	srv, err := openApp(ctx, serverDir, []listenSpec{{
		Suite: objects.SuiteNoise3, Bind: fmt.Sprintf("127.0.0.1:%d", port), AdvertiseHost: "127.0.0.1", Port: uint32(port),
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)
	if err := srv.rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	line := noise3Line(t, srv, port)

	signer, err := keys.NewEd25519Signer(bytes.Repeat([]byte{21}, 32))
	if err != nil {
		t.Fatal(err)
	}
	signed, err := bootstrap.SealList(signer, 1, uint64(time.Now().Add(time.Hour).Unix()), line+"\n")
	if err != nil {
		t.Fatal(err)
	}

	plain, err := openApp(ctx, plainDir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close(ctx)
	if got := openEntryList(plain, signed, nil, nopLogger()).Entries(); len(got) != 0 {
		t.Fatalf("%d entries without list keys", len(got))
	}

	cli, err := openApp(ctx, clientDir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close(ctx)
	if err := cli.rt.Start(ctx); err != nil {
		t.Fatal(err)
	}
	entries := openEntryList(cli, signed, []keys.AKey{signer.Public()}, nopLogger()).Entries()
	rep := runBootstrap(ctx, cli, entries, nopLogger())
	if rep.Joined != 1 || rep.Failed != 0 {
		t.Fatalf("report %+v", rep)
	}
}

// TestLinkEntryLineIsKeptByTheProfile: the entry line of a redeemed link is stored and comes back
// in the list of the next start; a private address is not.
func TestLinkEntryLineIsKeptByTheProfile(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	if _, err := createIdentity(dir, "desktop"); err != nil {
		t.Fatal(err)
	}
	a, err := openApp(ctx, dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	key := strings.Repeat("02", 32)
	good := "noise3://203.0.113.7:4430?mask=" + key + "&device=" + key
	m := openEntryList(a, nil, nil, nopLogger())
	useLinkLine(ctx, a, m, "noise3://10.0.0.1:4430?mask="+key+"&device="+key, nopLogger())
	useLinkLine(ctx, a, m, good, nopLogger())
	next := openEntryList(a, nil, nil, nopLogger())
	got := next.Entries()
	if len(got) != 1 || got[0].Line != good || !got[0].FromLink {
		t.Fatalf("entries %d", len(got))
	}
}

// noise3Line is the device entry line of a listening profile on loopback.
func noise3Line(t *testing.T, a *app, port int) string {
	t.Helper()
	priv, err := decode32(a.idf.MaskPrivate, "mask key")
	if err != nil {
		t.Fatal(err)
	}
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("noise3://127.0.0.1:%d?mask=%x&device=%s", port, pub, a.idf.DeviceID)
}
