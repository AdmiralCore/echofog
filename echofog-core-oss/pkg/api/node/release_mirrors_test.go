package node

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/stretchr/testify/require"
)

// writeV2NodeJSON puts the profile's v2 settings next to the store (node.json, AD7). The test writes
// JSON text, not the struct, so the file format is part of what is checked.
func writeV2NodeJSON(t *testing.T, api *NodeApi, body string) {
	t.Helper()
	dir, err := api.node.V2DataDir()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, v2SettingsFile), []byte(body), 0o600))
}

func keyStrings(ks ...keys.AKey) []string {
	out := make([]string, len(ks))
	for i, k := range ks {
		out[i] = hex.EncodeToString(k.Key())
	}
	return out
}

// releaseSettingsJSON is node.json with the "source of the entry-list update": the release keys the
// profile trusts and the https mirrors of the release page, in the order they are tried (SURV-4).
func releaseSettingsJSON(mirrors []string, ks ...keys.AKey) string {
	body := `{"release":{"keys":[`
	for i, k := range keyStrings(ks...) {
		if i > 0 {
			body += ","
		}
		body += `"` + k + `"`
	}
	body += `],"mirrors":[`
	for i, m := range mirrors {
		if i > 0 {
			body += ","
		}
		body += `"` + m + `"`
	}
	return body + `]}}`
}

// TestV2ReleaseKeysFromSettingsTurnTheManagerOn (SURV-4 point 1): the desktop takes the release keys
// from the profile settings, not from the test hook. With keys configured the manager runs; the
// built-in entry list of an OSS build stays empty (no addresses in the source tree).
func TestV2ReleaseKeysFromSettingsTurnTheManagerOn(t *testing.T) {
	signer := listSigner(t, 21)
	cosigner := listSigner(t, 22)
	third := listSigner(t, 23)

	p := newV2Peer(t, "relsettings")
	writeV2NodeJSON(t, p.api, releaseSettingsJSON([]string{"https://mirror.example/release"},
		signer.Public(), cosigner.Public(), third.Public()))
	p.start()

	p.api.v2l.Lock()
	s := p.api.v2s
	p.api.v2l.Unlock()
	require.NotNil(t, s)
	require.NotNil(t, s.rt.Release(), "the release keys of node.json did not turn the manager on")
	require.Len(t, s.rt.Release().Keys(), 3)

	st, err := p.api.GetBootstrapNodes()
	require.NoError(t, err)
	require.NotNil(t, st.Source, "the settings screen is not told about the source")
	require.Equal(t, 1, st.Source.Mirrors)
}

// TestV2ReleaseOffWithoutKeys (SURV-4 point 5): a build and a profile without release keys run
// without the manager. This is the OSS default and it is expected, not a failure.
func TestV2ReleaseOffWithoutKeys(t *testing.T) {
	p := newV2Peer(t, "relnone")
	p.start()
	p.api.v2l.Lock()
	s := p.api.v2s
	p.api.v2l.Unlock()
	require.NotNil(t, s)
	require.Nil(t, s.rt.Release())

	st, err := p.api.GetBootstrapNodes()
	require.NoError(t, err)
	require.Nil(t, st.Source)
}

// mirrorRig is one mirror of the release page in the desktop test: a mutable body and status.
type mirrorRig struct {
	body   []byte
	status int
}

func (m *mirrorRig) set(body []byte, status int) { m.body, m.status = body, status }

func (m *mirrorRig) server() *httptest.Server {
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		b, st := m.body, m.status
		w.WriteHeader(st)
		_, _ = w.Write(b)
	}))
}

// mirrorsClient trusts the certificates of the test mirrors. The mirror URL stays https: the client
// only says where the test servers' certificates come from.
func mirrorsClient(t *testing.T, srvs ...*httptest.Server) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	for _, srv := range srvs {
		pool.AddCert(srv.Certificate())
	}
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	t.Cleanup(hc.CloseIdleConnections)
	return hc
}

// TestV2ReleaseMirrorAppliesSignedList (SURV-4 points 2 and 3): a desktop runtime with the release
// keys in its settings and two test mirrors applies the signed entry list of a manifest served by
// the second mirror after the first one failed, and the settings screen shows the source: which
// mirror delivered, when the list was applied, and no error.
func TestV2ReleaseMirrorAppliesSignedList(t *testing.T) {
	signer, cosigner, third := listSigner(t, 31), listSigner(t, 32), listSigner(t, 33)
	now := time.Now()
	notAfter := uint64(now.Add(30 * 24 * time.Hour).Unix())

	list := func(seq uint64) []byte {
		raw, err := bootstrap.SealList(signer, seq, notAfter, bootLine+"\n")
		require.NoError(t, err)
		return raw
	}
	manifest := func(released uint64, body []byte, signer *keys.Signer, cosigner *keys.Signer, expires uint64) []byte {
		raw, err := objects.SealRelease(signer, expires, &pb.Release{
			Version: "0.3.1", ReleasedAt: released, BootstrapList: body,
		}, cosigner)
		require.NoError(t, err)
		return raw
	}

	first := &mirrorRig{status: http.StatusServiceUnavailable}
	second := &mirrorRig{status: http.StatusOK}
	firstSrv, secondSrv := first.server(), second.server()
	t.Cleanup(firstSrv.Close)
	t.Cleanup(secondSrv.Close)

	released := uint64(now.Unix())
	second.set(manifest(released, list(5), signer, cosigner, uint64(now.Add(30*24*time.Hour).Unix())), http.StatusOK)

	p := newV2Peer(t, "relmirror")
	p.api.v2h.HTTP = func() *http.Client { return mirrorsClient(t, firstSrv, secondSrv) }
	writeV2NodeJSON(t, p.api, releaseSettingsJSON(
		[]string{firstSrv.URL + "/release", secondSrv.URL + "/release"},
		signer.Public(), cosigner.Public(), third.Public()))
	p.start()

	p.api.v2l.Lock()
	s := p.api.v2s
	p.api.v2l.Unlock()
	require.NotNil(t, s)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s.rt.CheckRelease(ctx)

	st, err := p.api.GetBootstrapNodes()
	require.NoError(t, err)
	require.Equal(t, uint64(5), st.Seq, "the signed list of the second mirror was not applied")
	require.Len(t, st.BuiltIn, 1)
	require.NotNil(t, st.Source)
	require.Equal(t, 2, st.Source.Mirror, "the source is not the second mirror")
	require.NotEmpty(t, st.Source.Host)
	require.Equal(t, int64(released), st.Source.Updated)
	require.Empty(t, st.Source.Error)
	require.Equal(t, 2, st.Source.Mirrors)
}

// TestV2ReleaseMirrorRefusals (SURV-4 point 2): an unsigned manifest, a manifest under a foreign key,
// an expired one and a rollback are refused; the applied list and its seq stay, and the source
// reports the refusal by class, never by address.
func TestV2ReleaseMirrorRefusals(t *testing.T) {
	signer, cosigner, third := listSigner(t, 41), listSigner(t, 42), listSigner(t, 43)
	foreign := listSigner(t, 44)
	now := time.Now()
	notAfter := uint64(now.Add(30 * 24 * time.Hour).Unix())

	list := func(seq uint64) []byte {
		raw, err := bootstrap.SealList(signer, seq, notAfter, bootLine+"\n")
		require.NoError(t, err)
		return raw
	}
	manifest := func(released, expires uint64, body []byte, s *keys.Signer, cos *keys.Signer) []byte {
		raw, err := objects.SealRelease(s, expires, &pb.Release{
			Version: "0.3.1", ReleasedAt: released, BootstrapList: body,
		}, cos)
		require.NoError(t, err)
		return raw
	}

	rig := &mirrorRig{status: http.StatusOK}
	fallback := &mirrorRig{status: http.StatusOK}
	srv, fallbackSrv := rig.server(), fallback.server()
	t.Cleanup(srv.Close)
	t.Cleanup(fallbackSrv.Close)
	released := uint64(now.Unix())
	rig.set(manifest(released, uint64(now.Add(30*24*time.Hour).Unix()), list(5), signer, cosigner), http.StatusOK)

	p := newV2Peer(t, "relrefuse")
	p.api.v2h.HTTP = func() *http.Client { return mirrorsClient(t, srv, fallbackSrv) }
	writeV2NodeJSON(t, p.api, releaseSettingsJSON([]string{srv.URL + "/release", fallbackSrv.URL + "/release"},
		signer.Public(), cosigner.Public(), third.Public()))
	p.start()

	p.api.v2l.Lock()
	s := p.api.v2s
	p.api.v2l.Unlock()
	require.NotNil(t, s)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	s.rt.CheckRelease(ctx)
	st, err := p.api.GetBootstrapNodes()
	require.NoError(t, err)
	require.Equal(t, uint64(5), st.Seq)
	require.Equal(t, 1, st.Source.Mirror)

	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"unsigned", []byte("this is not a signed release object"), "malformed"},
		{"foreign key", manifest(released+1, uint64(now.Add(30*24*time.Hour).Unix()), list(6), foreign, foreign), "signature"},
		{"expired", manifest(released+2, uint64(now.Add(-time.Hour).Unix()), list(6), signer, cosigner), "expired"},
		{"rollback", manifest(released, uint64(now.Add(30*24*time.Hour).Unix()), list(6), signer, cosigner), "stale"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig.set(tc.raw, http.StatusOK)
			fallback.set(tc.raw, http.StatusOK)
			s.rt.CheckRelease(ctx)
			got, err := p.api.GetBootstrapNodes()
			require.NoError(t, err)
			require.Equal(t, uint64(5), got.Seq, "a refused manifest changed the applied list")
			require.Len(t, got.BuiltIn, 1)
			require.NotNil(t, got.Source)
			require.Equal(t, 1, got.Source.Mirror, "the last mirror that delivered was forgotten")
			require.Equal(t, tc.want, got.Source.Error)
			require.NotContains(t, got.Source.Error, "://")
			require.NotContains(t, got.Source.Error, "http")
		})
	}

	// A valid, newer manifest from the second mirror is applied after the first one refuses.
	rig.set([]byte("still not signed"), http.StatusOK)
	fallback.set(manifest(released+5, uint64(now.Add(30*24*time.Hour).Unix()), list(7), signer, cosigner), http.StatusOK)
	s.rt.CheckRelease(ctx)
	got, err := p.api.GetBootstrapNodes()
	require.NoError(t, err)
	require.Equal(t, uint64(7), got.Seq, "the fallback mirror did not deliver")
	require.Equal(t, 2, got.Source.Mirror)
	require.Empty(t, got.Source.Error)
}

// TestV2ReleaseSettingsAreChecked: a mistyped key or a non-https mirror is a start-up error, not a
// silently disabled manager (the keys are the trust root).
func TestV2ReleaseSettingsAreChecked(t *testing.T) {
	good := listSigner(t, 51).Public()
	other := listSigner(t, 52).Public()
	third := listSigner(t, 53).Public()
	cases := []struct {
		name string
		set  releaseSetting
		ok   bool
	}{
		{"settings absent", releaseSetting{}, true},
		{"two keys", releaseSetting{Keys: keyStrings(good, other)}, true},
		{"empty mirror list", releaseSetting{Keys: keyStrings(good, other, third)}, true},
		{"bad key", releaseSetting{Keys: []string{"zzz"}}, false},
		{"one key", releaseSetting{Keys: keyStrings(good)}, false},
		{"plain http mirror", releaseSetting{Keys: keyStrings(good, other), Mirrors: []string{"http://mirror.example/r"}}, false},
		{"mirror without host", releaseSetting{Keys: keyStrings(good, other), Mirrors: []string{"https:///r"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := releaseConfig(tc.set, nil)
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}

	// The build's keys are the default when the profile does not name its own.
	build := []keys.AKey{good, other, third}
	saved := bootstrap.ReleaseKeys
	bootstrap.ReleaseKeys = build
	t.Cleanup(func() { bootstrap.ReleaseKeys = saved })
	ks, _, err := releaseConfig(releaseSetting{}, nil)
	require.NoError(t, err)
	require.Len(t, ks, 3)
}
