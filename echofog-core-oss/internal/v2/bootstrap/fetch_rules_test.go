package bootstrap_test

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
)

// bootstrap-list.md section 4, one rule per test. The offer takes anything: only the rules of the
// download stand between the answer and it.

func fetchSizes(t *testing.T, hc *http.Client, site string) (sizes []int, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err = bootstrap.Fetch(ctx, hc, []string{site}, func(raw []byte) error {
		sizes = append(sizes, len(raw))
		return nil
	})
	return sizes, err
}

func countingPlain(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("list"))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestFetchAsksNoPlainSite(t *testing.T) {
	plain, calls := countingPlain(t)
	sizes, err := fetchSizes(t, plain.Client(), plain.URL+"/list")
	if err == nil || len(sizes) != 0 || calls.Load() != 0 {
		t.Fatalf("a plain site was used: %v, %d requests", err, calls.Load())
	}
}

func TestFetchFollowsNoRedirectToPlain(t *testing.T) {
	plain, calls := countingPlain(t)
	srv := httptest.NewTLSServer(http.RedirectHandler(plain.URL+"/list", http.StatusFound))
	defer srv.Close()
	sizes, err := fetchSizes(t, srv.Client(), srv.URL+"/list")
	if err == nil || len(sizes) != 0 || calls.Load() != 0 {
		t.Fatalf("redirected to a plain site: %v, %d requests", err, calls.Load())
	}
}

// The body is bounded before it is in memory: an answer with no length that never ends is given up
// as soon as it passes the limit.
func TestFetchStopsReadingPastTheLimit(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, bootstrap.ListMaxBytes+1))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	start := time.Now()
	sizes, err := fetchSizes(t, srv.Client(), srv.URL+"/list")
	if err == nil || len(sizes) != 0 {
		t.Fatalf("a body over the limit was offered: %v, %v bytes", err, sizes)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("the body was read past the limit for %s", d)
	}
}

func TestFetchSendsNoCookie(t *testing.T) {
	var cookies atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			cookies.Add(1)
		}
		_, _ = w.Write([]byte("list"))
	}))
	defer srv.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(u, []*http.Cookie{{Name: "who", Value: "profile"}})
	hc := srv.Client()
	hc.Jar = jar
	sizes, err := fetchSizes(t, hc, srv.URL+"/list")
	if err != nil || len(sizes) != 1 || cookies.Load() != 0 {
		t.Fatalf("%v, %d offers, %d requests with a cookie", err, len(sizes), cookies.Load())
	}
}
