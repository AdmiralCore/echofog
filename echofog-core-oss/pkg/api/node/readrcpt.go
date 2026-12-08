package node

import (
	"errors"

	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// The "send read receipts" setting (READ-RCPT-1). Only the protocol 2 app layer keeps it.

// ErrNoReadReceipts is returned when the app layer that keeps the setting is not there (or this is protocol 1).
var ErrNoReadReceipts = errors.New("read receipts are not available")

type readReceiptsApp interface {
	ReadReceipts() bool
	SetReadReceipts(on bool) error
}

func (n *NodeApi) readReceiptsApp() (readReceiptsApp, error) {
	if b, ok := n.backends.file.(*v2api.MsgBackend); ok && b != nil {
		if s, ok := b.App().(readReceiptsApp); ok {
			return s, nil
		}
	}
	return nil, ErrNoReadReceipts
}

// ReadReceipts reports whether read receipts are sent and shown in direct chats.
func (n *NodeApi) ReadReceipts() (bool, error) {
	s, err := n.readReceiptsApp()
	if err != nil {
		return false, err
	}
	return s.ReadReceipts(), nil
}

// SetReadReceipts turns sending and showing of read receipts on or off.
func (n *NodeApi) SetReadReceipts(on bool) error {
	s, err := n.readReceiptsApp()
	if err != nil {
		return err
	}
	return s.SetReadReceipts(on)
}
