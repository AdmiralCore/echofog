// Package bridge is the generic call of the binding: the screens of the app name a method and give
// its arguments as a JSON array, the way the desktop frontend calls its Wails binding.
//
// Only what a Table lists can be called. The list is a map of names to function values, so a name
// that is not in it reaches nothing, whatever the object behind the listed functions offers. No
// method is looked up by name on an object, which also lets the linker drop the unused ones.
package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// MaxArgs bounds the argument array of one call.
const MaxArgs = 4 << 20

var (
	// ErrNotAllowed is the refusal of a name that is not listed.
	ErrNotAllowed = errors.New("bridge: the method is not allowed")
	// ErrArguments is the refusal of arguments that do not fit the method; it was not called.
	ErrArguments = errors.New("bridge: bad arguments")
	// ErrPanic stands for a method that panicked.
	ErrPanic = errors.New("bridge: the method failed")
)

var (
	ctxType   = reflect.TypeOf((*context.Context)(nil)).Elem()
	errorType = reflect.TypeOf((*error)(nil)).Elem()
)

// Table is the allow list. It does not change after New, so calls may run at the same time.
type Table struct{ methods map[string]method }

type method struct {
	fn         reflect.Value
	takesCtx   bool
	args       []reflect.Type // the arguments the page gives, without the context
	value, err bool           // what the function returns
}

// New builds a table of the listed functions. A function may take a context first, then values JSON
// can decode; it returns nothing, a value, an error, or a value and an error.
func New(methods map[string]any) (*Table, error) {
	t := &Table{methods: make(map[string]method, len(methods))}
	for name, fn := range methods {
		if name == "" {
			return nil, errors.New("bridge: a method without a name")
		}
		m, err := inspect(fn)
		if err != nil {
			return nil, fmt.Errorf("bridge: %s: %w", name, err)
		}
		t.methods[name] = m
	}
	return t, nil
}

func inspect(fn any) (method, error) {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func || v.IsNil() {
		return method{}, errors.New("not a function")
	}
	ft := v.Type()
	if ft.IsVariadic() {
		return method{}, errors.New("a variadic function")
	}
	m := method{fn: v}
	for i := 0; i < ft.NumIn(); i++ {
		p := ft.In(i)
		switch {
		case p == ctxType && i == 0:
			m.takesCtx = true
		case !plain(p) || (p.Kind() == reflect.Interface && p.NumMethod() > 0):
			return method{}, fmt.Errorf("the page cannot give an argument of type %s", p)
		default:
			m.args = append(m.args, p)
		}
	}
	n := ft.NumOut()
	if n > 0 && ft.Out(n-1) == errorType {
		m.err = true
		n--
	}
	if n > 1 || (n == 1 && (!plain(ft.Out(0)) || ft.Out(0) == errorType)) {
		return method{}, fmt.Errorf("unsupported results of %s", ft)
	}
	m.value = n == 1
	return m, nil
}

// plain reports whether JSON may hold a value of the type; a deeper function or channel fails when
// the value is encoded or decoded.
func plain(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return false
	}
	return true
}

// Call runs the listed method name with args, a JSON array of its arguments in order, and returns
// its result as JSON ("null" when it has none). A method's own error is returned unchanged and
// without a result. ctx is given to a method that takes one. A nil table allows nothing.
func (t *Table) Call(ctx context.Context, name string, args []byte) (out []byte, err error) {
	if t == nil {
		return nil, fmt.Errorf("%w: %q", ErrNotAllowed, name)
	}
	m, ok := t.methods[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrNotAllowed, name)
	}
	in, err := m.arguments(ctx, args)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %s", ErrArguments, name, err)
	}
	// A panic value may hold what the page sent: it is not repeated.
	defer func() {
		if recover() != nil {
			out, err = nil, fmt.Errorf("%w: %s", ErrPanic, name)
		}
	}()
	res := m.fn.Call(in)
	if m.err {
		if e := res[len(res)-1]; !e.IsNil() {
			return nil, e.Interface().(error)
		}
	}
	if !m.value {
		return []byte("null"), nil
	}
	b, err := json.Marshal(res[0].Interface())
	if err != nil {
		return nil, fmt.Errorf("bridge: %s: the result cannot be encoded", name)
	}
	return b, nil
}

// arguments decodes args for the method. Its errors never quote a value: an argument may be a
// message or a secret.
func (m method) arguments(ctx context.Context, args []byte) ([]reflect.Value, error) {
	if len(args) > MaxArgs {
		return nil, errors.New("too large")
	}
	var raw []json.RawMessage
	if trimmed := bytes.TrimSpace(args); len(trimmed) == 0 || trimmed[0] != '[' || json.Unmarshal(trimmed, &raw) != nil {
		return nil, errors.New("not a JSON array")
	}
	if len(raw) != len(m.args) {
		return nil, fmt.Errorf("%d given, %d are taken", len(raw), len(m.args))
	}
	in := make([]reflect.Value, 0, len(raw)+1)
	if m.takesCtx {
		in = append(in, reflect.ValueOf(ctx))
	}
	for i, p := range m.args {
		v := reflect.New(p)
		dec := json.NewDecoder(bytes.NewReader(raw[i]))
		dec.DisallowUnknownFields() // a misspelled field must not silently become a zero value
		if dec.Decode(v.Interface()) != nil {
			return nil, fmt.Errorf("argument %d does not fit %s", i+1, p)
		}
		in = append(in, v.Elem())
	}
	return in, nil
}
