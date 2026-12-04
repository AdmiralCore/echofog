package v2api

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// mutedMessenger is an app layer with one group in which this account is in a timeout until `until`.
type mutedMessenger struct {
	Messenger
	until int64
}

func (m mutedMessenger) Conversations() ([]app.ConvEntry, error) {
	return []app.ConvEntry{{Ref: app.ChatRef{Kind: app.KindGroup, ID: "g"}, Kind: app.KindGroup}}, nil
}

func (m mutedMessenger) Groups() ([]app.GroupInfo, error) { return []app.GroupInfo{{ID: "g"}}, nil }

func (m mutedMessenger) GroupRights(string, string) (convlog.Rights, error) {
	return convlog.Rights{Member: true}, nil // a timeout has taken the rights to write
}

func (m mutedMessenger) GroupJoinRequests(string) ([]app.JoinRequest, error) { return nil, nil }

func (m mutedMessenger) GroupTimeoutUntil(string) (int64, error) { return m.until, nil }

// The screen learns until when this account may not write, as the protocol-1 backend told it.
func TestAGroupRowSaysUntilWhenITimeOut(t *testing.T) {
	const until = int64(1_900_000_000)
	rows, err := NewMsgBackend(mutedMessenger{until: until}).Conversations()
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, until, rows[0].Can.MutedUntil)
	require.False(t, rows[0].Can.Send)

	rows, err = NewMsgBackend(mutedMessenger{}).Conversations()
	require.NoError(t, err)
	require.Zero(t, rows[0].Can.MutedUntil, "no timeout, no end")
}
