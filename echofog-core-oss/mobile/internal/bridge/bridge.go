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
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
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
	ctxType           = reflect.TypeOf((*context.Context)(nil)).Elem()
	errorType         = reflect.TypeOf((*error)(nil)).Elem()
	jsonDecodesItself = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	textDecodesItself = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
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
		case !decodable(p, map[reflect.Type]bool{}):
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

// decodable reports whether the page can give a value of the type: no function, channel or
// interface with methods anywhere inside it. Decoding would not fail on one: "null" or "{}" hands
// the method a nil one. seen ends the walk of a recursive type.
func decodable(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return true
	}
	seen[t] = true
	if pt := reflect.PointerTo(t); pt.Implements(jsonDecodesItself) || pt.Implements(textDecodesItself) {
		return true
	}
	switch t.Kind() {
	case reflect.Interface:
		return t.NumMethod() == 0
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return decodable(t.Elem(), seen)
	case reflect.Map:
		return decodable(t.Key(), seen) && decodable(t.Elem(), seen)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if (!f.IsExported() && !f.Anonymous) || f.Tag.Get("json") == "-" {
				continue // JSON does not set it
			}
			if !decodable(f.Type, seen) {
				return false
			}
		}
		return true
	}
	return plain(t)
}

// plain reports whether JSON may hold a value of the type itself. For a result that is enough: a
// function or channel deeper inside fails when the value is encoded.
func plain(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return false
	}
	return true
}

// Names returns the listed names, sorted.
func (t *Table) Names() []string {
	if t == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(t.methods))
}

// Call runs the listed method name with args, a JSON array of its arguments in order, and returns
// its result as JSON ("null" when it has none). A method's own error is returned unchanged and
// without a result. ctx is given to a method that takes one. A nil table allows nothing.
func (t *Table) Call(ctx context.Context, name string, args []byte) (out []byte, err error) {
	var m method
	ok := false
	if t != nil {
		m, ok = t.methods[name]
	}
	if !ok {
		return nil, fmt.Errorf("%w: %.64q", ErrNotAllowed, name) // the page chose the name: cut it
	}
	// Decoding, the method and encoding the result all run code of the listed types. A panic value
	// may hold what the page sent: it is not repeated.
	defer func() {
		if recover() != nil {
			out, err = nil, fmt.Errorf("%w: %s", ErrPanic, name)
		}
	}()
	in, err := m.arguments(ctx, args)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %s", ErrArguments, name, err)
	}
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
	raw, err := split(args, len(m.args))
	if err != nil {
		return nil, err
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

// split cuts the JSON array into exactly n values. It stops at the first value too many, so a long
// array costs no memory per element.
func split(args []byte, n int) ([]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || trimmed[0] != '[' || !json.Valid(trimmed) {
		return nil, errors.New("not a JSON array")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if _, err := dec.Token(); err != nil { // the opening bracket
		return nil, errors.New("not a JSON array")
	}
	raw := make([]json.RawMessage, 0, n)
	for dec.More() {
		if len(raw) == n {
			return nil, fmt.Errorf("more than %d arguments are given", n)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, errors.New("not a JSON array")
		}
		raw = append(raw, v)
	}
	if len(raw) != n {
		return nil, fmt.Errorf("%d given, %d are taken", len(raw), n)
	}
	return raw, nil
}
