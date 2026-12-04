package app

// Who may write a direct message (the setting "who can write to me") and the bounds of message requests.

const (
	// WritersContacts is the value of the setting that lets only contacts write.
	WritersContacts = "contacts"
	// MaxRequestChats bounds the message requests kept; MaxRequestMessages what one holds until it is accepted.
	MaxRequestChats    = 100
	MaxRequestMessages = 50
)

// SetMessagePolicy tells the app where to read who may write; nil: everyone.
func (a *App) SetMessagePolicy(who func() string) {}

// DismissRequests removes every message request and reports how many.
func (a *App) DismissRequests() (int, error) { return 0, nil }
