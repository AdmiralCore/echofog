package node

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/session"
)

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return false }

// Every state of a refused incoming session has its own class.
func TestIncomingRefusalClasses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    error
		hidden bool
		want   string
	}{
		{"hidden node closes silently", fmt.Errorf("%w: no pass", session.ErrSilent), true, IncomingNoCover},
		{"malformed handshake", fmt.Errorf("%w: not a hello", session.ErrSilent), false, IncomingHandshake},
		{"unknown suite", &session.ErrRejected{Reason: handshake.ReasonSuite}, false, IncomingSuite},
		{"version mismatch", &session.ErrRejected{Reason: handshake.ReasonVersion}, false, IncomingSuite},
		{"card refused", &session.ErrRejected{Reason: handshake.ReasonCardInvalid}, false, IncomingHandshake},
		{"clock skew", &session.ErrRejected{Reason: handshake.ReasonClockSkew}, false, IncomingHandshake},
		{"overloaded", &session.ErrRejected{Reason: handshake.ReasonOverloaded}, false, IncomingRateLimit},
		{"rate limited", &session.ErrRejected{Reason: handshake.ReasonRateLimited}, false, IncomingRateLimit},
		{"policy", &session.ErrRejected{Reason: handshake.ReasonPolicy}, false, IncomingPolicy},
		{"banned", session.ErrBanned, false, IncomingPolicy},
		{"deadline", context.DeadlineExceeded, false, IncomingTimeout},
		{"network timeout", timeoutError{}, false, IncomingTimeout},
		{"local wiring", session.ErrConfig, false, IncomingOther},
		{"anything else", errors.New("unexpected"), false, IncomingOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IncomingRefusalClass(tc.err, tc.hidden); got != tc.want {
				t.Fatalf("class %q, want %q", got, tc.want)
			}
		})
	}
}

// The journal names the class and, for a protocol rejection, its reason code. It never carries an
// address, a key or a device id.
func TestIncomingRefusalLogCarriesNoSecrets(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	r := &Runtime{log: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	secretErr := fmt.Errorf("peer 127.0.0.1:4444 mask=%s device=%s", strings.Repeat("ab", 32), strings.Repeat("cd", 32))
	classes := []string{IncomingNoCover, IncomingSuite, IncomingHandshake, IncomingAccess,
		IncomingRateLimit, IncomingPolicy, IncomingTimeout, IncomingOther}
	for _, class := range classes {
		r.logIncomingRefusal(secretErr, class)
	}
	r.logIncomingRefusal(&session.ErrRejected{Reason: handshake.ReasonRateLimited}, IncomingRateLimit)

	out := buf.String()
	for _, class := range classes {
		if !strings.Contains(out, "class="+class) {
			t.Errorf("no line for class %q:\n%s", class, out)
		}
	}
	if !strings.Contains(out, "reason=9") {
		t.Errorf("a rejection does not carry its reason code:\n%s", out)
	}
	for _, bad := range []string{"127.0.0.1", "4444", "mask=", strings.Repeat("ab", 32), strings.Repeat("cd", 32)} {
		if strings.Contains(out, bad) {
			t.Errorf("the journal carries %q:\n%s", bad, out)
		}
	}
}

// The comment above IncomingRefusalClass must describe both sides of ErrSilent: the same error is
// no-cover on a hidden node and handshake elsewhere. The code does that; the text has to say so.
func TestIncomingRefusalCommentNamesTheHiddenCase(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("incoming.go")
	if err != nil {
		t.Fatalf("read incoming.go: %v", err)
	}
	i := strings.Index(string(src), "func IncomingRefusalClass(")
	if i < 0 {
		t.Fatal("IncomingRefusalClass is not in incoming.go")
	}
	lines := strings.Split(string(src)[:i], "\n")
	j := len(lines) - 1
	for j >= 0 && strings.TrimSpace(lines[j]) == "" {
		j--
	}
	var doc []string
	for ; j >= 0; j-- {
		if !strings.HasPrefix(strings.TrimSpace(lines[j]), "//") {
			break
		}
		doc = append([]string{lines[j]}, doc...)
	}
	text := strings.Join(doc, "\n")
	if !strings.Contains(text, "no-cover") || !strings.Contains(text, "hidden") {
		t.Fatalf("the comment does not name the hidden/no-cover branch:\n%s", text)
	}
}
