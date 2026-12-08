package mobile

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// Who may write and call, as the desktop keeps it with its settings. The phone keeps the choice in its
// sealed store and the app asks for it on every direct message that comes in. A phone takes no calls
// yet; the choice about them is kept so that the page sends back what it was given.

const (
	privacyKey  = "privacy"
	whoEveryone = "everyone"
	whoNobody   = "nobody"
)

// privacyDTO has the shape of the desktop's GetPrivacy.
type privacyDTO struct {
	Messages string `json:"messages"`
	Calls    string `json:"calls"`
}

func (p privacyDTO) valid() bool {
	messages := p.Messages == whoEveryone || p.Messages == app.WritersContacts
	calls := p.Calls == whoEveryone || p.Calls == app.WritersContacts || p.Calls == whoNobody
	return messages && calls
}

var (
	// defaultPrivacy is the desktop's: anyone may send a request, contacts may call.
	defaultPrivacy = privacyDTO{Messages: whoEveryone, Calls: app.WritersContacts}
	// closedPrivacy is what holds while a kept choice cannot be read.
	closedPrivacy = privacyDTO{Messages: app.WritersContacts, Calls: app.WritersContacts}

	errPrivacy = errors.New("Не получилось сохранить: выберите одно из предложенных значений")
)

type privacySetting struct {
	kv  store.KV
	mu  sync.Mutex // one change at a time: the store and the cache stay equal
	now atomic.Pointer[privacyDTO]
}

func openPrivacy(kv store.KV) *privacySetting {
	s := &privacySetting{kv: kv}
	p := defaultPrivacy
	raw, err := kv.Get([]byte(privacyKey))
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		p = closedPrivacy
	default:
		var kept privacyDTO
		if json.Unmarshal(raw, &kept) != nil || !kept.valid() {
			kept = closedPrivacy
		}
		p = kept
	}
	s.now.Store(&p)
	return s
}

func (s *privacySetting) get() privacyDTO { return *s.now.Load() }

func (s *privacySetting) writers() string { return s.get().Messages }

func (s *privacySetting) set(p privacyDTO) error {
	if !p.valid() {
		return errPrivacy
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("mobile: privacy: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.kv.Put([]byte(privacyKey), raw); err != nil {
		return fmt.Errorf("mobile: privacy: %w", err)
	}
	s.now.Store(&p)
	return nil
}

// privacyMethods are the names of the privacy card.
func (i *instance) privacyMethods() map[string]any {
	return map[string]any{
		"GetPrivacy": i.privacy.get,
		"SetPrivacy": i.privacy.set,
	}
}
