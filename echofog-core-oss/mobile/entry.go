package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// What a first run needs to get into the network: the country the route policy decides by, and the
// entry nodes the user names by their lines. Without a country the policy keeps QUIC off (wire.md, the
// unknown row), and a phone has no GeoIP data to find it by itself. The list of entry nodes, the
// country and the keeper are the desktop's own service (pkg/api/v2api); the phone gives it a host that
// keeps the user's choices in the sealed store, and the rule that it wants a session with its entry
// node (docs/design/android-client.md §2.3): the mailbox, the contacts' way in and every delivery
// start at that node.

const (
	mobileNS   = "v2/mobile"
	countryKey = "country"
	entriesKey = "entries"
)

// The pauses between dials that bring nothing double from the first to the longest. With a session
// the keeper waits for its end. A session that ends sooner than keeperStable after the keeper saw it
// did not last: the next dial waits for the pause, so that a node that drops every session is not
// dialed without end.
const (
	keeperLongest = 5 * time.Minute
	keeperStable  = 10 * time.Second
	redialTimeout = 30 * time.Second
)

// keeperFirst is the first pause. keeperWatch is how often the keeper looks when nothing woke it:
// a fallback for what no event tells, such as a session told to go away. A test sets them far off.
// keeperWatches is told when the keeper begins to wait for the end of a session (tests).
var (
	keeperFirst   = 2 * time.Second
	keeperWatch   = 15 * time.Second
	keeperWatches = func() {}
)

// phoneHost keeps the user's choices in the sealed store of the phone.
type phoneHost struct{ kv store.KV }

func (h phoneHost) Country() (string, error) {
	raw, err := h.kv.Get([]byte(countryKey))
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("mobile: country: %w", err)
	}
	return string(raw), nil
}

func (h phoneHost) KeepCountry(choice string) error {
	if err := h.kv.Put([]byte(countryKey), []byte(choice)); err != nil {
		return fmt.Errorf("mobile: country: %w", err)
	}
	return nil
}

var _ v2api.EntryHost = phoneHost{}

// officialList is the signed list the build embeds, empty in an OSS build.
var officialList = bootstrap.BuiltinRaw

// openEntries is the entry list of the phone: the lines the user named, kept in the sealed store, and
// the signed list of the build, with its updates and the built-in entries turned off in official.
func openEntries(kv, official store.KV, now func() time.Time) *bootstrap.Manager {
	var saved []string
	if raw, err := kv.Get([]byte(entriesKey)); err == nil {
		_ = json.Unmarshal(raw, &saved)
	}
	return bootstrap.OpenManager(bootstrap.ManagerConfig{
		Builtin: officialList(), Keys: bootstrap.ListKeys, ReleaseKeys: bootstrap.ReleaseKeys, KV: official,
		Custom: saved, Now: now,
		SaveCustom: func(lines []string) error {
			raw, err := json.Marshal(lines)
			if err != nil {
				return err
			}
			return kv.Put([]byte(entriesKey), raw)
		},
	})
}

// entryDevice is the device an entry names; a bare address names none, and joins nothing.
func entryDevice(e bootstrap.Entry) (node.DeviceID, bool) {
	switch {
	case e.Kind == bootstrap.KindDevice:
		return node.DeviceID(e.Device), true
	case e.Kind == bootstrap.KindCard && e.Card != nil:
		return node.DeviceID(e.Card.DeviceID), true
	}
	return node.DeviceID{}, false
}

// sessionWith reports whether a live session with the device exists. Status is no answer: the
// runtime's table keeps an ended session until it sweeps or replaces it.
func (i *instance) sessionWith(dev node.DeviceID) bool {
	_, ok := i.rt.SessionEnd(dev)
	return ok
}

// startKeeper runs the keeper until close. A suspended node is left alone (FetchOnce dials for itself).
func (i *instance) startKeeper() {
	i.keeper = v2api.NewKeeper(i.entry.KeeperConfig(nil, func(v2api.LinkStatus) { i.ev.emit(linkEvent()) }, v2api.KeeperOptions{
		EntrySession: true,
		Probe:        v2api.AlwaysUp{}, // a phone cannot read its interfaces: the app tells of a change
		Interval:     keeperWatch,
		Timeout:      redialTimeout,
		MinBackoff:   keeperFirst,
		MaxBackoff:   keeperLongest,
		Stable:       keeperStable,
		Watching:     func() { keeperWatches() },
	}))
	i.keeper.Start(context.Background())
	keeper := i.keeper
	i.cancels = append(i.cancels, keeper.Stop) // before the store closes
}

// wakeKeeper makes the keeper look again at once, through its pause.
func (i *instance) wakeKeeper() { i.keeper.Wake() }

// chosenCountry is the kept choice: "" (automatic), "none" or two lower-case letters.
func (i *instance) chosenCountry() (string, error) {
	return phoneHost{i.store.Store(mobileNS)}.Country()
}

var errCountry = errors.New("mobile: a country is two Latin letters, none or empty")

// setCountry takes a two-letter code, "none" (do not say) or "" (automatic), keeps it and applies it.
func (i *instance) setCountry(choice string) error {
	choice = strings.ToLower(strings.TrimSpace(choice))
	letters := len(choice) == 2 && strings.Trim(choice, "abcdefghijklmnopqrstuvwxyz") == ""
	if choice != "" && choice != node.CountryNone && !letters {
		return errCountry
	}
	return i.entry.SetCountry(choice)
}

// joinEntry dials one entry line, as a line the user names, and keeps it once it has joined. No
// error repeats the line.
func (i *instance) joinEntry(ctx context.Context, line string) (bool, error) {
	entries, err := bootstrap.Parse(strings.TrimSpace(line), i.rt.Clock().Now())
	if err != nil || len(entries) != 1 {
		return false, errors.New("mobile: this is not one entry line")
	}
	if bootstrap.New(i.rt, entries, i.rt.Clock().Now).Run(ctx).Joined != 1 {
		return false, nil
	}
	if _, err := i.boot.AddCustom(line); err != nil {
		return true, fmt.Errorf("mobile: the entry was not kept: %w", err)
	}
	i.wakeKeeper() // it waits for the end of this session from now on
	return true, nil
}

func init() {
	commands["set_country"] = func(_ context.Context, i *instance, raw []byte) (any, error) {
		var a struct {
			Country string `json:"country"`
		}
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		if err := i.setCountry(a.Country); err != nil {
			return nil, err
		}
		cc, src := i.rt.OwnCountry()
		return map[string]string{"country": cc, "source": string(src)}, nil
	}
	commands["entry_join"] = func(ctx context.Context, i *instance, raw []byte) (any, error) {
		var a struct {
			Entry string `json:"entry"`
		}
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		joined, err := i.joinEntry(ctx, a.Entry)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"joined": joined}, nil
	}
}
