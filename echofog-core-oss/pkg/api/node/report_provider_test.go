package node

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The report for publication does not say the provider: the user adds it themselves.
func TestThePublicReportSaysNoProvider(t *testing.T) {
	full := "app: 0.3.0\ncountry: PL  provider: Example.Net Ltd (AS64500)\nvpn: off\n"
	got := publicReportText(full, "Example.Net Ltd (AS64500)")
	assert.Equal(t, "app: 0.3.0\ncountry: PL\nvpn: off\n", got)
}
