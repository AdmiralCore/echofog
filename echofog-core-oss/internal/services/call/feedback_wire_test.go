package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/stretchr/testify/assert"
)

// A viewer's first loss goes up the tree with the rest of its report, held to a share.
func TestFeedbackCarriesTheFirstLoss(t *testing.T) {
	in := signaling.ViewerFeedback{Level: 1, Kbps: 900, Loss: 0.25, DelayMs: 40, FirstLoss: 0.5}
	assert.Equal(t, in, wireReport(reportOf(in, time.Now())))
	in.FirstLoss = 7
	assert.Equal(t, float32(1), wireReport(reportOf(in, time.Now())).FirstLoss)
	in.FirstLoss = -1
	assert.Zero(t, wireReport(reportOf(in, time.Now())).FirstLoss)
}
