package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// target stands for the object whose methods the screens call.
type target struct{ calls int }

func (g *target) Send(r ref, text string, limit int) (map[string]any, error) {
	g.calls++
	return map[string]any{"kind": r.Kind, "id": r.ID, "text": text, "limit": limit}, nil
}
func (g *target) Version() string           { g.calls++; return "v" }
func (g *target) Touch()                    { g.calls++ }
func (g *target) Fail() error               { g.calls++; return errors.New("it failed") }
func (g *target) Half() (string, error)     { g.calls++; return "partial", errors.New("half done") }
func (g *target) Boom(secret string)        { g.calls++; panic("boom with " + secret) }
func (g *target) When(at time.Time) error   { g.calls++; return nil }
func (g *target) Unencodable() (any, error) { g.calls++; return make(chan int), nil }
func (g *target) Phrase() (string, error)   { g.calls++; return "the recovery phrase", nil }
func (g *target) Wait(ctx context.Context, tag string) (string, error) {
	g.calls++
	<-ctx.Done()
	return "", ctx.Err()
}

func table(t *testing.T, g *target) *Table {
	t.Helper()
	tb, err := New(map[string]any{
		"Send": g.Send, "Version": g.Version, "Touch": g.Touch, "Fail": g.Fail, "Half": g.Half,
		"Boom": g.Boom, "When": g.When, "Unencodable": g.Unencodable, "Wait": g.Wait,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return tb
}

func TestPositionalArgumentsAndResult(t *testing.T) {
	g := &target{}
	out, err := table(t, g).Call(context.Background(), "Send", []byte(` [{"kind":"dm","id":"a"}, "hi", 5] `))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"id":"a","kind":"dm","limit":5,"text":"hi"}`; string(out) != want {
		t.Fatalf("result = %s, want %s", out, want)
	}
}

func TestResultShapes(t *testing.T) {
	tb := table(t, &target{})
	for name, want := range map[string]string{"Version": `"v"`, "Touch": `null`} {
		out, err := tb.Call(context.Background(), name, []byte(`[]`))
		if err != nil || string(out) != want {
			t.Errorf("%s = %s, %v; want %s", name, out, err, want)
		}
	}
	for name, want := range map[string]string{"Fail": "it failed", "Half": "half done"} {
		out, err := tb.Call(context.Background(), name, []byte(`[]`))
		if err == nil || err.Error() != want || out != nil {
			t.Errorf("%s = %s, %v; want the method's error %q and no result", name, out, err, want)
		}
	}
	if out, err := tb.Call(context.Background(), "Unencodable", []byte(`[]`)); err == nil {
		t.Errorf("an unencodable result gave %s and no error", out)
	}
}

// A method that exists on the object but is not listed is not reachable.
func TestOnlyListedNamesRun(t *testing.T) {
	g := &target{}
	tb := table(t, g)
	for _, name := range []string{"Phrase", "send", "", "Send ", "Call"} {
		out, err := tb.Call(context.Background(), name, []byte(`[]`))
		if !errors.Is(err, ErrNotAllowed) || out != nil {
			t.Errorf("Call(%q) = %s, %v; want ErrNotAllowed", name, out, err)
		}
	}
	var none *Table
	if _, err := none.Call(context.Background(), "Version", []byte(`[]`)); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("a nil table: %v; want ErrNotAllowed", err)
	}
	if g.calls != 0 {
		t.Fatalf("%d methods ran", g.calls)
	}
}

func TestBadArgumentsDoNotRunTheMethod(t *testing.T) {
	g := &target{}
	tb := table(t, g)
	const ok = `{"kind":"dm","id":"a"}`
	for what, args := range map[string]string{
		"too few":       `[` + ok + `,"hi"]`,
		"too many":      `[` + ok + `,"hi",1,2]`,
		"wrong type":    `[` + ok + `,"hi","five"]`,
		"unknown field": `[{"kind":"dm","id":"a","extra":1},"hi",1]`,
		"not an array":  `{"kind":"dm"}`,
		"not JSON":      `[`,
		"trailing data": `[` + ok + `,"hi",1] []`,
		"empty":         ``,
		"too large":     `[` + ok + `,"` + strings.Repeat("a", MaxArgs) + `",1]`,
	} {
		out, err := tb.Call(context.Background(), "Send", []byte(args))
		if !errors.Is(err, ErrArguments) || out != nil {
			t.Errorf("%s: %s, %v; want ErrArguments", what, out, err)
		}
	}
	if g.calls != 0 {
		t.Fatalf("%d methods ran with bad arguments", g.calls)
	}
}

// The error of a bad argument does not repeat the argument: it may be a key or a message.
func TestArgumentErrorsDoNotEchoTheValue(t *testing.T) {
	tb := table(t, &target{})
	_, err := tb.Call(context.Background(), "When", []byte(`["hunter2-secret"]`))
	if !errors.Is(err, ErrArguments) {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("the error repeats the argument: %v", err)
	}
}

func TestPanicBecomesAnErrorWithoutItsValue(t *testing.T) {
	out, err := table(t, &target{}).Call(context.Background(), "Boom", []byte(`["hunter2-secret"]`))
	if !errors.Is(err, ErrPanic) || out != nil {
		t.Fatalf("Boom = %s, %v; want ErrPanic", out, err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("the error repeats the panic value: %v", err)
	}
}

// A leading context is filled by the bridge and takes no argument of the page.
func TestContextIsGivenByTheBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := table(t, &target{}).Call(ctx, "Wait", []byte(`["x"]`))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait = %v, want the deadline of the call", err)
	}
}

// A mistake in the list is found when it is built, not when a screen calls.
func TestNewRefusesWhatThePageCannotCall(t *testing.T) {
	var nilFunc func()
	for what, fn := range map[string]any{
		"nil":                nil,
		"nil func":           nilFunc,
		"not a func":         "Send",
		"callback":           func(func()) {},
		"channel":            func(chan int) {},
		"channel result":     func() <-chan int { return nil },
		"func result":        func() func() { return nil },
		"variadic":           func(...string) {},
		"late context":       func(string, context.Context) {},
		"two values":         func() (int, int) { return 0, 0 },
		"error not last":     func() (error, int) { return nil, 0 },
		"three results":      func() (int, int, error) { return 0, 0, nil },
		"interface argument": func(error) {},
	} {
		if _, err := New(map[string]any{"X": fn}); err == nil {
			t.Errorf("New accepted %s", what)
		}
	}
	if _, err := New(map[string]any{"": func() {}}); err == nil {
		t.Error("New accepted an empty name")
	}
}

// The table does not follow later changes of the map it was built from.
func TestTableIsFixedAtNew(t *testing.T) {
	m := map[string]any{"A": func() {}}
	tb, err := New(m)
	if err != nil {
		t.Fatal(err)
	}
	m["B"] = func() {}
	if _, err := tb.Call(context.Background(), "B", []byte(`[]`)); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("a name added after New: %v", err)
	}
}

type panicking struct{}

func (*panicking) UnmarshalJSON(b []byte) error { panic("boom with " + string(b)) }

// A panic while an argument is decoded is a panic of the call: it must not end the process.
func TestPanicWhileDecodingAnArgumentBecomesAnError(t *testing.T) {
	tb, err := New(map[string]any{"X": func(panicking) {}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := tb.Call(context.Background(), "X", []byte(`["hunter2-secret"]`))
	if !errors.Is(err, ErrPanic) || out != nil {
		t.Fatalf("Call = %s, %v; want ErrPanic", out, err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("the error repeats the argument: %v", err)
	}
}

type chain struct {
	Next *chain `json:"next"`
}

type withSkipped struct {
	Name string `json:"name"`
	Hook func() `json:"-"`
	hook func()
}

// A function or channel anywhere inside an argument cannot be given by the page either: "null" or
// "{}" would hand the method a nil one.
func TestNewLooksInsideArgumentTypes(t *testing.T) {
	for what, fn := range map[string]any{
		"pointer to func":       func(*func()) {},
		"slice of channels":     func([]chan int) {},
		"array of funcs":        func([2]func()) {},
		"map of channels":       func(map[string]chan int) {},
		"func field":            func(struct{ F func() }) {},
		"nested channel field":  func([]struct{ In struct{ C chan int } }) {},
		"slice of interfaces":   func([]error) {},
		"field of an interface": func(struct{ E error }) {},
	} {
		if _, err := New(map[string]any{"X": fn}); err == nil {
			t.Errorf("New accepted %s", what)
		}
	}
	for what, fn := range map[string]any{
		"recursive type": func(chain) {},
		"time":           func(time.Time) {},
		"any":            func(any, map[string]any, []any) {},
		"skipped fields": func(withSkipped) {},
		"raw message":    func(json.RawMessage) {},
	} {
		if _, err := New(map[string]any{"X": fn}); err != nil {
			t.Errorf("New refused %s: %v", what, err)
		}
	}
}

// A long array is refused at the first argument too many: it is not unpacked first.
func TestTooManyArgumentsAreNotUnpacked(t *testing.T) {
	tb := table(t, &target{})
	args := []byte("[" + strings.Repeat("0,", 200_000) + "0]")
	var err error
	allocs := testing.AllocsPerRun(1, func() { _, err = tb.Call(context.Background(), "Touch", args) })
	if !errors.Is(err, ErrArguments) {
		t.Fatalf("err = %v, want ErrArguments", err)
	}
	if allocs > 1000 {
		t.Fatalf("%.0f allocations to refuse a long array", allocs)
	}
}

// The name comes from the page: a refusal does not copy a huge one back.
func TestRefusalDoesNotRepeatAHugeName(t *testing.T) {
	var none *Table
	for _, tb := range []*Table{table(t, &target{}), none} {
		_, err := tb.Call(context.Background(), strings.Repeat("n", 1<<20), []byte(`[]`))
		if !errors.Is(err, ErrNotAllowed) {
			t.Fatalf("not ErrNotAllowed: %.100v", err)
		}
		if n := len(err.Error()); n > 200 {
			t.Fatalf("an error of %d bytes", n)
		}
	}
}

type panicsOnEncode struct{}

func (panicsOnEncode) MarshalJSON() ([]byte, error) { panic("boom on encode") }

func TestPanicWhileEncodingTheResultBecomesAnError(t *testing.T) {
	tb, err := New(map[string]any{"X": func() panicsOnEncode { return panicsOnEncode{} }})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := tb.Call(context.Background(), "X", []byte(`[]`)); !errors.Is(err, ErrPanic) || out != nil {
		t.Fatalf("Call = %s, %v; want ErrPanic", out, err)
	}
}

func TestTwoErrorsAreNotAResult(t *testing.T) {
	if _, err := New(map[string]any{"X": func() (error, error) { return nil, nil }}); err == nil {
		t.Fatal("New accepted two errors")
	}
}

// "null" is no argument list, not even an empty one.
func TestNullIsNotAnArgumentList(t *testing.T) {
	g := &target{}
	if _, err := table(t, g).Call(context.Background(), "Touch", []byte(`null`)); !errors.Is(err, ErrArguments) {
		t.Fatalf("err = %v, want ErrArguments", err)
	}
	if g.calls != 0 {
		t.Fatal("the method ran")
	}
}
