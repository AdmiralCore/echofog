package secret_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awnumar/memguard"
	"golang.org/x/sys/unix"

	"github.com/echofog/echofog-core/internal/crypto/keymanager"
	"github.com/echofog/echofog-core/internal/v2/secret"
)

const lockFailEnv = "ECHOFOG_LOCKFAIL_CASE"

// noMoreLocks makes every later mlock of this process fail, as on a device whose locked-memory
// budget is used up.
func noMoreLocks(t *testing.T) {
	t.Helper()
	if err := unix.Setrlimit(unix.RLIMIT_MEMLOCK, &unix.Rlimit{}); err != nil {
		t.Fatalf("setrlimit: %v", err)
	}
	page, err := unix.Mmap(-1, 0, 4096, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatalf("mmap: %v", err)
	}
	if unix.Mlock(page) == nil {
		t.Skip("this process may lock memory past the limit")
	}
}

func lockFailCases() map[string]func(t *testing.T) {
	seed := func() []byte { return make([]byte, 64) }
	return map[string]func(t *testing.T){
		// the first enclave of the process: the key that seals enclaves is made here
		"first-enclave": func(t *testing.T) {
			noMoreLocks(t)
			keymanager.NewKeyManager(seed(), nil)
		},
		// the limit is used up later: at the first message
		"later-enclave": func(t *testing.T) {
			keymanager.NewKeyManager(seed(), nil)
			noMoreLocks(t)
			keymanager.NewKeyManager(seed(), nil)
		},
		"derive-account": func(t *testing.T) {
			km := keymanager.NewKeyManager(seed(), nil)
			noMoreLocks(t)
			if _, err := km.GetAccount(0); err != nil {
				t.Logf("error: %v", err)
			}
		},
		// the probe found locking available and the budget ran out afterwards
		"locked-value": func(t *testing.T) {
			secret.New(make([]byte, 32))
			noMoreLocks(t)
			v := secret.New(make([]byte, 32))
			if err := v.Use(func([]byte) error { return nil }); err != nil {
				t.Logf("error: %v", err)
			}
		},
		// the refusal is reported once, lowers the level and puts no value into the log
		"reported": reportedRefusal,
		// the budget was used up for a moment before the probe, which then succeeds
		"before-the-probe": refusedBeforeTheProbe,
		// the code of protocol v1 on the same path calls the library directly
		"direct-library-call": func(t *testing.T) {
			memguard.NewEnclave(make([]byte, 32))
			noMoreLocks(t)
			memguard.NewEnclave(make([]byte, 32))
		},
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func refusedBeforeTheProbe(t *testing.T) {
	var was unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_MEMLOCK, &was); err != nil {
		t.Fatalf("getrlimit: %v", err)
	}
	// only the soft limit: it is put back below
	if err := unix.Setrlimit(unix.RLIMIT_MEMLOCK, &unix.Rlimit{Max: was.Max}); err != nil {
		t.Fatalf("setrlimit: %v", err)
	}
	page, err := unix.Mmap(-1, 0, 4096, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatalf("mmap: %v", err)
	}
	if unix.Mlock(page) == nil {
		t.Skip("this process may lock memory past the limit")
	}
	memguard.NewEnclave(make([]byte, 32))
	if err := unix.Setrlimit(unix.RLIMIT_MEMLOCK, &was); err != nil {
		t.Fatalf("setrlimit back: %v", err)
	}

	told := make(chan secret.Status, 4)
	secret.Observe(func(st secret.Status) { told <- st })
	if st := secret.Probe(); st.Level != secret.LevelOrdinary || st.Err == nil {
		t.Fatalf("the level after an earlier refusal is %v, %v", st.Level, st.Err)
	}
	select {
	case <-told:
	case <-time.After(time.Second):
		t.Fatal("the observer was not told")
	}
	if v := secret.New(make([]byte, 32)); v.Level() != secret.LevelOrdinary {
		t.Fatalf("a value made after the refusal is %v", v.Level())
	}
}

func reportedRefusal(t *testing.T) {
	const phrase = "abandon ability able about above absent"
	journal := &lockedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(journal, nil)))

	first := secret.New([]byte(phrase))
	told := make(chan secret.Status, 4)
	secret.Observe(func(st secret.Status) { told <- st })
	noMoreLocks(t)

	second := secret.New([]byte(phrase))
	memguard.NewEnclave([]byte(phrase))
	memguard.NewEnclave([]byte(phrase))

	var st secret.Status
	select {
	case st = <-told:
	case <-time.After(time.Second):
		t.Fatal("the observer was not told")
	}
	if st.Level != secret.LevelOrdinary || st.Err == nil || strings.Contains(st.Err.Error(), "abandon") {
		t.Fatalf("status %v, %v", st.Level, st.Err)
	}
	// the node writes this error into its journal with the memory-protection event
	if msg := st.Err.Error(); strings.Contains(msg, "0x") || !strings.Contains(msg, " bytes") {
		t.Fatalf("the refusal names more or less than the size and the reason: %q", msg)
	}
	deadline := time.Now().Add(time.Second)
	for secret.Probe().Level != secret.LevelOrdinary {
		if time.Now().After(deadline) {
			t.Fatal("the level was not lowered")
		}
		time.Sleep(5 * time.Millisecond)
	}
	third := secret.New([]byte(phrase))
	if third.Level() != secret.LevelOrdinary {
		t.Fatalf("a value made after the refusal is %v", third.Level())
	}
	for _, v := range []*secret.Value{first, second, third} {
		if err := v.Use(func(b []byte) error {
			if string(b) != phrase {
				return errors.New("the value changed")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		v.Destroy()
	}
	got := journal.String()
	if n := strings.Count(got, "блокировка памяти недоступна"); n != 1 {
		t.Fatalf("%d lines about the refusal: %q", n, got)
	}
	if strings.Contains(got, "abandon") || strings.Contains(got, "0x") {
		t.Fatalf("the log holds more than the fact: %q", got)
	}
}

// A refused memory lock must not hang the process: the call answers within two seconds.
func TestARefusedLockDoesNotHang(t *testing.T) {
	if name := os.Getenv(lockFailEnv); name != "" {
		os.Stdout.WriteString("ready\n")
		lockFailCases()[name](t)
		return
	}
	for name := range lockFailCases() {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestARefusedLockDoesNotHang$", "-test.v")
			cmd.Env = append(os.Environ(), lockFailEnv+"="+name)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			cmd.Stderr = cmd.Stdout
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			r := bufio.NewReader(out)
			for {
				line, err := r.ReadString('\n')
				if strings.HasPrefix(line, "ready") {
					break
				}
				if err != nil {
					t.Fatalf("the child did not start: %v", err)
				}
			}
			var rest strings.Builder
			done := make(chan error, 1)
			go func() {
				_, _ = io.Copy(&rest, r)
				done <- cmd.Wait()
			}()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("the child failed: %v\n%.1500s", err, rest.String())
				}
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				<-done
				t.Fatal("the process hangs after a refused lock")
			}
		})
	}
}
