package mobile

import (
	"errors"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/lan"
)

type deadConn struct{ lan.Conn }

func (deadConn) Close() error { return nil }

type deadTransport struct {
	lan.Transport
	err error
}

func (d *deadTransport) Open(lan.IfaceInfo) (lan.Conn, error) {
	if d.err != nil {
		return nil, d.err
	}
	return deadConn{}, nil
}

// The host holds the multicast lock only while the core has a socket of nearby contacts open.
func TestNearbyTellsTheHostWhileASocketIsOpen(t *testing.T) {
	var told []bool
	inner := &deadTransport{err: errors.New("no")}
	tr := &listening{Transport: inner, tell: func(open bool) { told = append(told, open) }}

	if _, err := tr.Open(lan.IfaceInfo{}); err == nil || len(told) != 0 {
		t.Fatalf("a socket that did not open: %v, %v", err, told)
	}
	inner.err = nil
	one, err := tr.Open(lan.IfaceInfo{})
	if err != nil {
		t.Fatal(err)
	}
	two, err := tr.Open(lan.IfaceInfo{})
	if err != nil {
		t.Fatal(err)
	}
	_ = one.Close()
	_ = one.Close()
	if !slices.Equal(told, []bool{true}) {
		t.Fatalf("one socket is still open: %v", told)
	}
	_ = two.Close()
	if !slices.Equal(told, []bool{true, false}) {
		t.Fatalf("the last socket is closed: %v", told)
	}
}
