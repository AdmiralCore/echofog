package node

import (
	"testing"

	"github.com/stretchr/testify/require"

	coreNode "github.com/echofog/echofog-core/internal/v2/node"
)

type fakeCountryRuntime struct {
	own, auto, suggested string
	src                  coreNode.CountrySource
	has                  bool
}

func (f fakeCountryRuntime) OwnCountry() (string, coreNode.CountrySource) { return f.own, f.src }
func (f fakeCountryRuntime) AutoCountry() (string, coreNode.CountrySource) {
	return f.auto, coreNode.CountryUnknown
}
func (f fakeCountryRuntime) SuggestedCountry() (string, bool) { return f.suggested, f.has }

// The country setting carries the suggestion of the node (the GeoIP country of the address one
// network reports), apart from what the node decided: it is never the country itself.
func TestCountryStatusCarriesTheSuggestion(t *testing.T) {
	var st CountryStatus
	fillCountry(&st, fakeCountryRuntime{src: coreNode.CountryUnknown, suggested: "UA", has: true})
	require.Equal(t, "UA", st.Suggested)
	require.Equal(t, "unknown", st.Source, "a suggestion does not decide the country")
	require.Empty(t, st.Detected)
	require.Empty(t, st.Auto)

	st = CountryStatus{}
	fillCountry(&st, fakeCountryRuntime{src: coreNode.CountryUnknown})
	require.Empty(t, st.Suggested, "nothing to suggest")

	st = CountryStatus{}
	fillCountry(&st, fakeCountryRuntime{own: "DE", auto: "DE", src: coreNode.CountryAuto})
	require.Equal(t, "DE", st.Detected)
	require.Equal(t, "DE", st.Auto)
}
