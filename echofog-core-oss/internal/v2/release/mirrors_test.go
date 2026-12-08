package release_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/release"
)

// mirrorRig is one mirror of the release page: the body and the status it answers with.
type mirrorRig struct {
	mu     sync.Mutex
	body   []byte
	status int
}

func (m *mirrorRig) set(body []byte, status int) {
	m.mu.Lock()
	m.body, m.status = body, status
	m.mu.Unlock()
}

func (m *mirrorRig) serve() *httptest.Server {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		b, st := m.body, m.status
		m.mu.Unlock()
		w.WriteHeader(st)
		_, _ = w.Write(b)
	}))
	return srv
}

// TestMirrorsAreTriedInOrder: the first mirror that answers with a manifest the manager accepts
// delivers; a mirror that fails (here a 503) is skipped and the next one is tried. The status names
// the mirror by its 1-based number and its host, and carries no error after a success (SURV-4).
func TestMirrorsAreTriedInOrder(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	raw := r.seal("0.3.1", time.Hour, proto(200, 210), r.k[0], r.k[1])

	bad := &mirrorRig{status: http.StatusServiceUnavailable}
	good := &mirrorRig{status: http.StatusOK}
	good.set(raw, http.StatusOK)
	s1, s2 := bad.serve(), good.serve()
	t.Cleanup(s1.Close)
	t.Cleanup(s2.Close)

	cfg := r.config()
	cfg.Sites = []string{s1.URL + "/release", s2.URL + "/release"}
	m, err := release.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	idx, err := m.PollSites(t.Context(), s2.Client())
	if err != nil || idx != 2 {
		t.Fatalf("PollSites = %d, %v; want mirror 2", idx, err)
	}
	if got := m.Latest(); string(got) != string(raw) {
		t.Fatal("the manifest of the second mirror was not applied")
	}
	st := m.SourceStatus()
	if st.Configured != 2 || st.Mirror != 2 || st.Err != "" || st.At.IsZero() {
		t.Fatalf("source status %+v: want two mirrors, the second one delivered, no error", st)
	}
	if !strings.Contains(s2.URL, st.Host) || st.Host == "" {
		t.Fatalf("source status host %q does not name the second mirror %q", st.Host, s2.URL)
	}
}

// TestMirrorFailuresAreClassesNotAddresses: a failure is reported as a short class of the reason.
// Neither the error of PollSites nor the status may carry the mirror's address: the settings screen
// shows the class, the log shows the class, and neither leaks where the mirror is.
func TestMirrorFailuresAreClassesNotAddresses(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	raw := r.seal("0.3.1", time.Hour, proto(200, 210), r.k[0], r.k[1])

	cases := []struct {
		name   string
		body   []byte
		status int
		want   string
	}{
		{"not a signed object", []byte("not a release"), http.StatusOK, "malformed"},
		{"under one signature", r.seal("0.3.2", 0, nil, r.k[0]), http.StatusOK, "signature"},
		{"signed by a foreign key", r.seal("0.3.3", 0, nil, signer(t, 9)), http.StatusOK, "signature"},
		{"expired", r.sealExpired("0.3.4"), http.StatusOK, "expired"},
		{"bad status", raw, http.StatusNotFound, "source"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := (&mirrorRig{body: tc.body, status: tc.status}).serve()
			t.Cleanup(srv.Close)
			cfg := r.config()
			cfg.Sites = []string{srv.URL + "/release"}
			m, err := release.Open(cfg)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if idx, err := m.PollSites(t.Context(), srv.Client()); idx != 0 || err == nil {
				t.Fatalf("PollSites = %d, %v; want a refusal", idx, err)
			}
			st := m.SourceStatus()
			if st.Err != tc.want {
				t.Fatalf("source status error %q, want %q", st.Err, tc.want)
			}
			if st.Mirror != 0 {
				t.Fatalf("a failed mirror counts as the source: %+v", st)
			}
			if strings.Contains(st.Err, srv.URL) || strings.Contains(st.Err, "://") {
				t.Fatalf("the source status carries an address: %q", st.Err)
			}
			if m.Latest() != nil {
				t.Fatal("a refused manifest became current")
			}
		})
	}
}

// TestPollSitesWithoutMirrors: no configured mirror is not an error of the node, it is a source
// that is off (the DHT and pex/2 remain).
func TestPollSitesWithoutMirrors(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	m := r.open()
	if idx, err := m.PollSites(t.Context(), nil); idx != 0 || err != nil {
		t.Fatalf("PollSites without mirrors = %d, %v", idx, err)
	}
	if st := m.SourceStatus(); st.Configured != 0 || st.Mirror != 0 {
		t.Fatalf("source status %+v: want no mirrors", st)
	}
}

// TestErrorClassIsShort: the class of an error text never repeats the text itself.
func TestErrorClassIsShort(t *testing.T) {
	t.Parallel()
	classes := []string{
		release.ErrorClass(errServerError{}),
		release.ErrorClass(nil),
	}
	for _, c := range classes {
		if strings.ContainsAny(c, "/: ") {
			t.Fatalf("class %q is not a short word", c)
		}
	}
}

type errServerError struct{}

func (errServerError) Error() string {
	return "Get \"https://mirror.example/release\": dial tcp 203.0.113.7:443"
}

// sealExpired builds a manifest whose term has passed (the envelope is well-formed and signed).
func (r *rig) sealExpired(version string) []byte {
	r.t.Helper()
	rel := &pb.Release{Version: version, ReleasedAt: uint64(r.clk.Now().Add(-2 * time.Hour).Unix())}
	raw, err := objects.SealRelease(r.k[0], uint64(r.clk.Now().Add(-time.Hour).Unix()), rel, r.k[1])
	if err != nil {
		r.t.Fatalf("SealRelease: %v", err)
	}
	return raw
}
