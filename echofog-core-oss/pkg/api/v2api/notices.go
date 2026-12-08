package v2api

import (
	"sync"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// Notices keeps the app layer the notices come from and the UI's handler of them.
type Notices struct {
	mu     sync.Mutex
	app    AppLayer
	cancel func()
	fn     func(kind, text string, update *UpdateNotice)
}

// attach subscribes to the app's notices, dropping the subscription of an earlier app.
func (v *Notices) Attach(a AppLayer) {
	v.mu.Lock()
	if v.cancel != nil {
		v.cancel()
	}
	v.app = a
	v.mu.Unlock()
	cancel := a.Subscribe(v.deliver)
	v.mu.Lock()
	v.cancel = cancel
	v.mu.Unlock()
}

func (v *Notices) deliver(n app.Notice) {
	v.mu.Lock()
	fn := v.fn
	v.mu.Unlock()
	if fn != nil {
		fn(string(n.Kind), n.Text, updateNotice(n.Update))
	}
}

func updateNotice(u *app.UpdateView) *UpdateNotice {
	if u == nil {
		return nil
	}
	return &UpdateNotice{Version: u.Version, NotesURL: u.NotesURL, Important: u.Important, Components: append([]string(nil), u.Components...)}
}

// Update is the newest release the signed manifest offers, or nil.
func (v *Notices) Update() *UpdateNotice {
	v.mu.Lock()
	a := v.app
	v.mu.Unlock()
	if a == nil {
		return nil
	}
	return updateNotice(a.LastUpdate())
}

// OnNotice registers the UI's handler of runtime notices (kind, Russian text, the update if the notice is
// one). One handler is kept. The handler runs on the runtime's goroutine and must not block.
func (v *Notices) OnNotice(fn func(kind, text string, update *UpdateNotice)) {
	v.mu.Lock()
	v.fn = fn
	v.mu.Unlock()
}
