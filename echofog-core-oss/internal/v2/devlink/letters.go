package devlink

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

// The two ends of a Channel over personal letters (MULTIDEVICE-2B-1). The main device writes to the guest node of the new
// device with letters of chat/2; the guest node takes the letters it receives in an Inbox. A blob goes out in chunks, one
// letter each, because a letter is short; the Inbox puts a blob together once every chunk is there.

const (
	letterTag  = "fogl1"
	chunkChars = 3000 // base64 characters in a letter
	// MaxBlob bounds a blob of the channel; a copy of the account that would make the package larger is left out.
	MaxBlob = 512 << 10
)

// ErrTooLarge reports a blob over MaxBlob.
var ErrTooLarge = errors.New("devlink: too large for a letter channel")

// Outbox is the channel of the main device: Put sends letters, Get finds nothing (the guest does not write back).
type Outbox struct {
	// Send writes one letter (the text of a personal message) to the guest node.
	Send func(text string) error
}

// IsLetter reports whether a text is a letter of this channel: such a text is a service letter, never an ordinary message.
func IsLetter(text string) bool { return strings.HasPrefix(text, letterTag+"|") }

// Put sends the blob as letters "fogl1|name|i/n|base64".
func (o *Outbox) Put(name string, blob []byte) error {
	if len(blob) > MaxBlob {
		return ErrTooLarge
	}
	enc := base64.RawStdEncoding.EncodeToString(blob)
	n := (len(enc) + chunkChars - 1) / chunkChars
	if n == 0 {
		n = 1
	}
	for i := 0; i < n; i++ {
		part := enc[min(i*chunkChars, len(enc)):min((i+1)*chunkChars, len(enc))]
		if err := o.Send(fmt.Sprintf("%s|%s|%d/%d|%s", letterTag, name, i, n, part)); err != nil {
			return err
		}
	}
	return nil
}

// Get is empty: the channel goes one way.
func (o *Outbox) Get(string) ([]byte, bool, error) { return nil, false, nil }

// Inbox is the channel of the guest node: it keeps the blobs the letters bring.
type Inbox struct {
	mu    sync.Mutex
	parts map[string]map[int]string
	total map[string]int
	done  map[string][]byte
}

// Take reads the text of a received letter; it reports whether it was a letter of this channel. Letters that are not, or are
// malformed, are ignored.
func (b *Inbox) Take(text string) bool {
	f := strings.SplitN(text, "|", 4)
	if len(f) != 4 || f[0] != letterTag || len(f[1]) == 0 || len(f[1]) > 64 {
		return false
	}
	ix := strings.SplitN(f[2], "/", 2)
	if len(ix) != 2 {
		return false
	}
	i, e1 := strconv.Atoi(ix[0])
	n, e2 := strconv.Atoi(ix[1])
	if e1 != nil || e2 != nil || n < 1 || n > MaxBlob/chunkChars*2+2 || i < 0 || i >= n || len(f[3]) > chunkChars {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.parts == nil {
		b.parts, b.total, b.done = map[string]map[int]string{}, map[string]int{}, map[string][]byte{}
	}
	name := f[1]
	if _, ok := b.done[name]; ok {
		return true // the first blob under a name stays: a later letter does not replace it
	}
	if t, ok := b.total[name]; ok && t != n {
		return false
	}
	if len(b.parts) >= 8 && b.parts[name] == nil {
		return false
	}
	b.total[name] = n
	if b.parts[name] == nil {
		b.parts[name] = map[int]string{}
	}
	b.parts[name][i] = f[3]
	if len(b.parts[name]) < n {
		return true
	}
	var sb strings.Builder
	for k := 0; k < n; k++ {
		sb.WriteString(b.parts[name][k])
	}
	raw, err := base64.RawStdEncoding.DecodeString(sb.String())
	if err != nil || len(raw) > MaxBlob {
		delete(b.parts, name)
		delete(b.total, name)
		return true
	}
	b.done[name] = raw
	delete(b.parts, name)
	return true
}

// Put is refused: the guest only receives.
func (b *Inbox) Put(string, []byte) error { return errors.New("devlink: the inbox only receives") }

// Get returns a blob whose letters are all there.
func (b *Inbox) Get(name string) ([]byte, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, ok := b.done[name]
	return raw, ok, nil
}
