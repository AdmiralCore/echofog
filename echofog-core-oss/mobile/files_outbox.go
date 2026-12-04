package mobile

import (
	"context"
	"path/filepath"
)

// outboxFile is the copy the host made to send from, named relative to the outbox.
func (i *instance) outboxFile(rel string) (string, error) { return filepath.Join(i.outbox, rel), nil }

// fileSend offers a copy in the outbox. It is the host's command: the page names no file.
func fileSend(_ context.Context, i *instance, raw []byte) (any, error) { return nil, nil }
