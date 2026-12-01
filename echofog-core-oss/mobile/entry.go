package mobile

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// What a first run needs to get into the network: the country the route policy decides by, and one
// entry node named by its line. Without a country the policy keeps QUIC off (wire.md, the unknown
// row), and a phone has no GeoIP data to find it by itself.

const (
	mobileNS   = "v2/mobile"
	countryKey = "country"
)

// restoreCountry applies the country the user chose in an earlier run.
func (i *instance) restoreCountry() error {
	choice, err := i.chosenCountry()
	if err == nil && choice != "" {
		i.rt.SetCountry(choice)
	}
	return err
}

var errCountry = errors.New("mobile: a country is two Latin letters, none or empty")

// chosenCountry is the kept choice: "" (automatic), "none" or two lower-case letters.
func (i *instance) chosenCountry() (string, error) {
	raw, err := i.store.Store(mobileNS).Get([]byte(countryKey))
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("mobile: country: %w", err)
	}
	return string(raw), nil
}

// setCountry takes a two-letter code, "none" (do not say) or "" (automatic), keeps it and applies it.
func (i *instance) setCountry(choice string) error {
	choice = strings.ToLower(strings.TrimSpace(choice))
	letters := len(choice) == 2 && strings.Trim(choice, "abcdefghijklmnopqrstuvwxyz") == ""
	if choice != "" && choice != node.CountryNone && !letters {
		return errCountry
	}
	if err := i.store.Store(mobileNS).Put([]byte(countryKey), []byte(choice)); err != nil {
		return fmt.Errorf("mobile: country: %w", err)
	}
	i.rt.SetCountry(choice)
	return nil
}

// joinEntry dials one entry line, as a line the user names, and keeps it once it has joined
// (keeper.go). No error repeats the line.
func (i *instance) joinEntry(ctx context.Context, line string) (bool, error) {
	entries, err := bootstrap.Parse(strings.TrimSpace(line), i.rt.Clock().Now())
	if err != nil || len(entries) != 1 {
		return false, errors.New("mobile: this is not one entry line")
	}
	if bootstrap.New(i.rt, entries, i.rt.Clock().Now).Run(ctx).Joined != 1 {
		return false, nil
	}
	if err := i.keepEntry(line); err != nil {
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
