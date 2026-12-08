package mobile

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/wlynxg/anet"
)

// Calls of two on the phone (E19-CALL-CORE-1): the backend of the desktop (pkg/api/v2api) over the call layer of
// this node. The page captures and plays; its media goes to the bridge in the core over the addresses of the device
// that the host reports. A phone is a leaf of a call tree. Who may ring is the contacts: a stranger's invitation is a
// message request and nothing more.
//
// The events carry identifiers and flags only, never a text, a link or an address.

var (
	errCallsOff = errors.New("Звонки сейчас недоступны")
	errInCall   = errors.New("Уже идёт звонок")
	errJoin     = errors.New("Не получилось войти в звонок")
	errCall     = errors.New("Не получилось выполнить действие в звонке")
	// errCameraOnly: a phone sends its camera and nothing else (no screen, no heavy preset)
	errCameraOnly = errors.New("С телефона можно показать только камеру")
)

// phoneCameraQualities are the presets of a phone's camera: 360p by default, 720p by the user's choice.
var phoneCameraQualities = []string{"360p30", "720p30"}

// startCalls builds the call layer over the runtime's call transport, which exists once the runtime has started.
func (i *instance) startCalls() {
	// pion cannot ask Android for the interfaces: the host's addresses answer it (third_party/anet)
	if cb := i.cb; cb != nil {
		anet.SetSource(func() []netip.Addr { return parseAddrs(cb.LocalAddrs()) })
	}
	c, err := app.NewCalls(app.CallsConfig{
		Host: i.rt, Signer: v2api.DeviceSigner(i.device), Self: types.PeerID(i.device.ID()),
		RelayCapacity: func() int { return 0 },
	})
	if err != nil {
		i.ev.emit(event(map[string]any{"source": "mobile", "kind": "calls.off"}))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.SetLifecycle(ctx) // a call lives no longer than the node
	b := v2api.NewCallBackend(c)
	b.SetSender(i.app)
	ev := i.ev
	b.SetupCallMediaCallbacks(func(s dto.CallMediaSlotDTO) {
		ev.emit(slotEvent(s))
	}, nil)
	b.SetupCallLinkCallback(func(up bool) {
		ev.emit(callEvent("call.link", "call:media_link", map[string]any{"up": up}))
	})
	b.SetupTopologyCallback(func(uint64, string) { ev.emit(rosterEvent(b.GetCallRoster())) })
	i.calls, i.callb = c, b
	i.app.SetInCall(c.Manager().Busy) // the history sync between own devices waits during a call
	i.callEnd = func() {
		_ = c.Stop() // the members are told while the transport still carries it
		cancel()
		anet.SetSource(nil)
	}
}

// stopCalls ends the call this node is in, before the node stops.
func (i *instance) stopCalls() {
	if i.callEnd != nil {
		i.callEnd()
		i.callEnd = nil
	}
}

// ring tells the page of an invitation of a contact: one that rings, or a missed one.
func (i *instance) ring(c v2api.IncomingCall) {
	name := "call:incoming"
	if c.Missed {
		name = "call:missed"
	}
	if c.Elsewhere {
		name = "call:elsewhere"
	}
	i.ev.emit(callEvent("call.invite", name, map[string]any{"callId": c.CallID, "coordinator": c.Coordinator,
		"from": c.From, "timestamp": c.Timestamp}))
}

func callEvent(kind, name string, data map[string]any) string {
	return event(map[string]any{"source": "call", "kind": kind, "event": name, "data": data})
}

func slotEvent(s dto.CallMediaSlotDTO) string {
	s = shownSlot(s)
	return callEvent("call.slot", "call:media_slot", map[string]any{"slot": s.Slot, "kind": s.Kind,
		"peer": s.Peer, "streamId": s.StreamID, "active": s.Active})
}

// The name of a stream is written by whoever coordinates the call or sends the stream: the page is given only
// one of the form a window makes ("screen_<time>", "camera_<time>").
var streamName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// shownSlot is a slot as the page is given it: with no name for a stream whose name is none.
func shownSlot(s dto.CallMediaSlotDTO) dto.CallMediaSlotDTO {
	if !streamName.MatchString(s.StreamID) {
		s.StreamID = ""
	}
	return s
}

// shownRoster is a roster as the page is given it.
func shownRoster(r dto.CallRosterDTO) dto.CallRosterDTO {
	var streams []string
	for _, id := range r.Streams {
		if streamName.MatchString(id) {
			streams = append(streams, id)
		}
	}
	r.Streams = streams
	return r
}

// rosterEvent leaves out what the others chose for their tiles: the phone does not show it.
func rosterEvent(r dto.CallRosterDTO) string {
	r = shownRoster(r)
	return callEvent("call.roster", "call:roster", map[string]any{"callId": r.CallID, "self": r.Self,
		"coordinator": r.Coordinator, "members": r.Members, "streams": r.Streams})
}

// callMethods are the names of a call of two, as the desktop's App has them.
func (i *instance) callMethods() map[string]any {
	on := func() (*v2api.CallBackend, error) {
		if i.callb == nil {
			return nil, errCallsOff
		}
		return i.callb, nil
	}
	do := func(f func(*v2api.CallBackend) error) error {
		b, err := on()
		if err != nil {
			return err
		}
		if f(b) != nil {
			return errCall // the call layer's errors are for the log, not for a person
		}
		return nil
	}
	offer := func(f func(*v2api.CallBackend) (string, error)) (sdp string, err error) {
		err = do(func(b *v2api.CallBackend) (err error) { sdp, err = f(b); return err })
		return sdp, err
	}
	m := map[string]any{
		"InviteToCall": func(peer string) (v2api.CallInvite, error) {
			b, err := on()
			if err != nil {
				return v2api.CallInvite{}, err
			}
			return b.InviteToCall(peer)
		},
		"CallTag": func(callID string) (string, error) { return app.CallTag(callID), nil },
		"DeclineCall": func(callID string) error {
			return do(func(b *v2api.CallBackend) error { return b.DeclineCall(callID) })
		},
		"JoinRoom": func(callID, coordinator string) (string, error) {
			b, err := on()
			if err != nil {
				return "", err
			}
			if _, in := b.GetCallManager().Snapshot(); in {
				return "", errInCall
			}
			sdp, err := b.JoinCall(callID, coordinator)
			if err != nil {
				return "", errJoin
			}
			return sdp, nil
		},
		"SubmitCallAnswer": func(sdp string) error {
			return do(func(b *v2api.CallBackend) error { return b.SubmitCallAnswer(sdp) })
		},
		"LeaveRoom": func() error { return do((*v2api.CallBackend).LeaveCall) },
		"GetCallSlots": func() ([]dto.CallMediaSlotDTO, error) {
			b, err := on()
			if err != nil {
				return nil, err
			}
			slots := b.GetCallSlots()
			for n := range slots {
				slots[n] = shownSlot(slots[n])
			}
			return slots, nil
		},
		"GetCallRoster": func() (dto.CallRosterDTO, error) {
			b, err := on()
			if err != nil {
				return dto.CallRosterDTO{}, err
			}
			return shownRoster(b.GetCallRoster()), nil
		},
		"RequestCallKeyframe": func(streamID string) (bool, error) {
			b, err := on()
			if err != nil {
				return false, err
			}
			return b.RequestCallKeyframe(streamID), nil
		},
		// the camera of a call of two (PHONE-VIDEO-CALL-1): the picture is captured and shown by the page, the
		// announcing and the watching are the core's; nothing but a camera at a phone's preset starts
		"GetStreamQualities": func() ([]dto.StreamQualityDTO, error) {
			b, err := on()
			if err != nil {
				return nil, err
			}
			upload := b.UploadKbps()
			out := make([]dto.StreamQualityDTO, 0, len(phoneCameraQualities))
			for _, id := range phoneCameraQualities {
				q, err := tree.QualityByID(id)
				if err != nil {
					continue
				}
				out = append(out, dto.StreamQualityDTO{ID: q.ID, Label: q.Label, Width: q.Width, Height: q.Height,
					FPS: q.FPS, BitrateKbps: q.BitrateKbps, Codec: q.Codec, Fits: q.FitsUpload(upload)})
			}
			return out, nil
		},
		"StartStream": func(streamID, mediaType, qualityID string) error {
			if mediaType != "camera" || !slices.Contains(phoneCameraQualities, qualityID) {
				return errCameraOnly
			}
			return do(func(b *v2api.CallBackend) error {
				q, err := tree.QualityByID(qualityID)
				if err != nil {
					return err
				}
				if !q.FitsUpload(b.UploadKbps()) {
					_ = b.SetUploadCapacity(q.BitrateKbps) // the user's choice of a preset above the declared upload
				}
				return b.GetCallManager().StartStream(streamID, mediaType, q)
			})
		},
		"StopScreenShare": func(streamID string) error {
			return do(func(b *v2api.CallBackend) error { return b.GetCallManager().StopScreenShare(streamID) })
		},
		"WatchStream": func(streamID string) error {
			return do(func(b *v2api.CallBackend) error { return b.GetCallManager().WatchStream(streamID) })
		},
		"UnwatchStream": func(streamID string) error {
			return do(func(b *v2api.CallBackend) error { return b.GetCallManager().UnwatchStream(streamID) })
		},
		"RestartCallBridge": func() (string, error) { return offer((*v2api.CallBackend).RestartCallBridge) },
		"RebuildCallBridge": func() (string, error) { return offer((*v2api.CallBackend).RebuildCallBridge) },
	}
	maps.Copy(m, i.groupCallMethods())
	return m
}

// groupCallMethods are the names of the calls of a group and of its voice rooms (PHONE-GROUP-CALL-1): the
// group's side of a call (who rings, who is in, the keep-alive, the end) is the core's; the media is the same
// path as a call of two (JoinRoom). The door of a room, the stage, whispers, dice and reactions stay closed.
func (i *instance) groupCallMethods() map[string]any {
	ctx := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), groupCallWait)
	}
	info := func(c app.GroupCallInfo, err error) (v2api.GroupCall, error) {
		if err != nil {
			return v2api.GroupCall{}, userError(err)
		}
		return v2api.GroupCallFrom(c), nil
	}
	only := func(f func(context.Context) error) error {
		c, cancel := ctx()
		defer cancel()
		return userError(f(c))
	}
	return map[string]any{
		"StartGroupCall": func(group string) (v2api.GroupCall, error) {
			c, cancel := ctx()
			defer cancel()
			return info(i.app.StartGroupCall(c, group))
		},
		"StartRoomCall": func(group, room string) (v2api.GroupCall, error) {
			c, cancel := ctx()
			defer cancel()
			return info(i.app.StartRoomCall(c, group, room))
		},
		"ActiveGroupCall": func(group string) *v2api.GroupCall {
			c, ok := i.app.ActiveGroupCall(group, "")
			if !ok {
				return nil // the window reads null as "nobody calls"
			}
			g := v2api.GroupCallFrom(c)
			return &g
		},
		"KeepGroupCallAlive": func(group, callID, coordinator string) error {
			return only(func(c context.Context) error { return i.app.KeepGroupCallAlive(c, group, "", callID, coordinator) })
		},
		"KeepRoomCallAlive": func(group, room, callID, coordinator string) error {
			return only(func(c context.Context) error { return i.app.KeepGroupCallAlive(c, group, room, callID, coordinator) })
		},
		"EndGroupCall": func(group, callID string) error {
			return only(func(c context.Context) error { return i.app.EndGroupCall(c, group, "", callID) })
		},
		"EndRoomCall": func(group, room, callID string) error {
			return only(func(c context.Context) error { return i.app.EndGroupCall(c, group, room, callID) })
		},
		"LeaveRoomCall": func(group, room, callID string) error {
			return only(func(c context.Context) error { return i.app.LeaveRoomCall(c, group, room, callID) })
		},
	}
}

// groupCallWait bounds one call of the group's side: it writes to the log and tells the members.
const groupCallWait = 20 * time.Second
