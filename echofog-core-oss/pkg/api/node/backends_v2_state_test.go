package node

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// stateFake adds the delivery states to the fake app layer.
type stateFake struct {
	*fakeMsg
	watch func(event, state string)
}

func (f *stateFake) WatchMessageState(fn func(event, state string)) (cancel func()) {
	f.watch = fn
	return func() { f.watch = nil }
}

// The desktop subscribes once at start-up, before the app layer is attached: it hears of the delivery of its
// messages all the same.
func TestV2MessageStatesReachASubscriberOfBeforeTheAttach(t *testing.T) {
	api, f := newMsgApi(t)
	s := &stateFake{fakeMsg: f}
	var got []MessageStateDTO
	api.OnMessageState(func(e MessageStateDTO) { got = append(got, e) })
	api.AttachV2Messenger(s)
	require.NotNil(t, s.watch, "nobody listens to the delivery states")
	s.watch("ev1", "delivered")
	require.Equal(t, []MessageStateDTO{{ID: "ev1", State: "delivered"}}, got)
	api.OnMessageState(nil)
	require.Nil(t, s.watch)
}
