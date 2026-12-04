package bootstrap_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
)

// bootstrap-list.md section 4: the site and its mirrors.
func TestFetchTakesTheFirstUsableMirror(t *testing.T) {
	signer := testSigner(t, 7)
	seal := func(s byte, seq uint64, days int) []byte {
		raw, err := bootstrap.SealList(testSigner(t, s), seq, uint64(testNow.Add(time.Duration(days)*24*time.Hour).Unix()), listB+"\n")
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	good := seal(7, 20, 30)
	forged := bytes.Clone(good)
	forged[listBodyAt()] ^= 1
	var calls, dirty atomic.Int32
	bodies := map[string][]byte{
		"/garbage": []byte("<html>not a list</html>"),
		"/forged":  forged,
		"/foreign": seal(8, 99, 30),
		"/stale":   seal(7, 10, 30),
		"/expired": seal(7, 21, -1),
		"/huge":    make([]byte, 1<<20),
		"/good":    good,
		"/later":   seal(7, 30, 30),
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
			dirty.Add(1)
		}
		switch r.URL.Path {
		case "/downgrade":
			http.Redirect(w, r, "http://example.invalid/list", http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		default:
			_, _ = w.Write(bodies[r.URL.Path])
		}
	}))
	defer srv.Close()

	m, _ := newManager(t, newMemKV())
	_ = signer
	var sites []string
	for _, p := range []string{"/missing", "/garbage", "/forged", "/foreign", "/stale", "/expired", "/huge", "/downgrade", "/good", "/later"} {
		sites = append(sites, srv.URL+p)
	}
	sites = append([]string{"http://example.invalid/list"}, sites...)
	idx, err := bootstrap.Fetch(context.Background(), srv.Client(), sites, m.Offer)
	if err != nil || idx != 10 {
		t.Fatalf("mirror %d, %v", idx, err)
	}
	if m.Seq() != 20 {
		t.Fatalf("seq %d", m.Seq())
	}
	if calls.Load() != 9 {
		t.Fatalf("%d requests: the mirrors after the first usable one must not be asked", calls.Load())
	}
	if dirty.Load() != 0 {
		t.Fatal("a request carried a cookie, a query or credentials")
	}
	// nothing usable: an error and no change
	idx, err = bootstrap.Fetch(context.Background(), srv.Client(), []string{srv.URL + "/forged", srv.URL + "/stale"}, m.Offer)
	if err == nil || idx != 0 || m.Seq() != 20 {
		t.Fatalf("mirror %d, %v, seq %d", idx, err, m.Seq())
	}
}

// The source tree has no list key: nothing is trusted, so nothing is asked for.
func TestSourceTreeHasNoListKeys(t *testing.T) {
	if len(bootstrap.BuildListKeys()) != 0 {
		t.Fatal("the source tree carries a list key")
	}
	if len(bootstrap.DefaultSites()) == 0 {
		t.Fatal("no default site")
	}
	for _, s := range bootstrap.DefaultSites() {
		if s[:8] != "https://" {
			t.Fatalf("site %q", s)
		}
	}
}
