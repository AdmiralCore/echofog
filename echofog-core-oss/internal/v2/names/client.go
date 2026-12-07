package names

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/store"
)

var (
	// ErrNoNames: the signed list names no name server, there are no names features.
	ErrNoNames = errors.New("names: no name server in the list")
	// ErrUnavailable: no usable answer. It says nothing about the name.
	ErrUnavailable = errors.New("names: the server did not answer")
	// ErrNotFound: there is no record to use for the name.
	ErrNotFound = errors.New("names: not found")
	// ErrServerUnknown: the signed list has no card of the name server's device, so it cannot be dialed.
	ErrServerUnknown = errors.New("names-server-unknown")
)

// ServerLine is one `#names` line of the signed list.
type ServerLine struct {
	Key     keys.AKey
	Device  [32]byte
	Primary bool
}

// Net opens a names/1 stream to a name server: a session of its own, under a throwaway identity,
// through a relay and never directly (names.md §6). close ends the session.
type Net interface {
	Open(ctx context.Context, device [32]byte) (st Stream, close func(), err error)
}

// ClientConfig is what the node gives the client.
type ClientConfig struct {
	Net     Net
	KV      store.KV
	Now     func() time.Time
	Servers func() []ServerLine
	IsRelay func([32]byte) bool
}

// Client is the names/1 client.
type Client struct{ cfg ClientConfig }

// Wish is what the account wants its name to be.
type Wish struct {
	Name              string
	Findable, Release bool
	Reach             string
}

// Person is who an accepted record names.
type Person struct {
	Name    string
	Account keys.AKey
	Reach   string
	Server  keys.AKey
	Checked time.Time
	Issued  uint64
}

// Mark is what is kept beside a contact added by name.
type Mark struct {
	Name      string
	Account   keys.AKey
	Server    keys.AKey
	Checked   time.Time
	Confirmed bool
}

// CheckResult is what a check of a contact's name found.
type CheckResult int

const (
	CheckSkipped CheckResult = iota
	CheckSame
	CheckMoved
	CheckGone
)

func NewClient(cfg ClientConfig) *Client { return &Client{cfg: cfg} }

func ParseList(string) []ServerLine { return nil }
func (c *Client) Send(context.Context, *keys.Signer, Wish) (Answer, error) {
	return Answer{}, ErrUnavailable
}
func (c *Client) Lookup(context.Context, string) (Person, error) { return Person{}, ErrUnavailable }
func (c *Client) Search(context.Context, string) ([]string, bool, error) {
	return nil, false, ErrUnavailable
}
func (c *Client) remember(string, uint64) error                        { return nil }
func (c *Client) Pin([32]byte, Person) error                           { return nil }
func (c *Client) Mark([32]byte) (Mark, bool)                           { return Mark{}, false }
func (c *Client) Check(context.Context, [32]byte) (CheckResult, error) { return CheckSkipped, nil }
func (c *Client) Weekly() bool                                         { return false }
func (c *Client) SetWeekly(bool) error                                 { return nil }
func RenewalDue(time.Time, time.Time, time.Time) bool                  { return false }
