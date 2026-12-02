package node

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeEntryHost keeps the choices in memory: the entry service must not need node.json.
type fakeEntryHost struct {
	country string
	err     error
}

func (f *fakeEntryHost) Country() (string, error) { return f.country, f.err }

func (f *fakeEntryHost) KeepCountry(choice string) error {
	if f.err != nil {
		return f.err
	}
	f.country = choice
	return nil
}

var _ v2EntryHost = (*fakeEntryHost)(nil)
var _ v2EntryHost = v2FileHost{}

// The country the user chose is kept by the host and applied to the runtime when there is one.
func TestTheEntryServiceKeepsTheCountryThroughItsHost(t *testing.T) {
	h := &fakeEntryHost{}
	e := &v2Entry{host: h}
	require.NoError(t, e.setCountry("DE"))
	require.Equal(t, "DE", h.country)

	h.err = errors.New("the disk is full")
	require.Error(t, e.setCountry("FR"))
	require.Equal(t, "DE", h.country, "a choice the host could not keep is not applied")
}

// A service that has no runtime and no list (a facade that has not started) dials nothing and says so.
func TestAnEntryServiceWithoutARuntimeDoesNothing(t *testing.T) {
	e := &v2Entry{host: &fakeEntryHost{}}
	require.False(t, e.hasRoute())
	joined, class := e.dialCards(context.Background())
	require.Zero(t, joined)
	require.Empty(t, class)
	joined, class = e.dialEntries(context.Background())
	require.Zero(t, joined)
	require.Empty(t, class)
	ok, err := e.check("noise3://192.0.2.10:4430")
	require.False(t, ok)
	require.ErrorIs(t, err, ErrV2NotBuilt)
	e.applyList([]byte("anything")) // nothing to apply to: no panic
}
