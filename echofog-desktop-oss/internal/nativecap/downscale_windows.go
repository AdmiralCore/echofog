//go:build windows

package nativecap

import (
	"errors"
	"unsafe"
)

// scaler resizes BGRA pictures on the GPU into a BGRA texture of its size.
type scaler struct{}

func newScaler(d *device, kind scaleKind, outW, outH uint32) (*scaler, error) {
	return nil, errors.New("not implemented")
}

func (s *scaler) scale(src unsafe.Pointer, w, h uint32) (unsafe.Pointer, error) {
	return nil, errors.New("not implemented")
}

func (s *scaler) close() {}
