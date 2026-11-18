package node

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
)

func hx(b byte) string { d := dev32(b); return hex.EncodeToString(d[:]) }

func dev32(b byte) [32]byte {
	var d [32]byte
	for i := range d {
		d[i] = b
	}
	return d
}

// The screen's members are call peers in hex; the roster carries them in base64url: the DTO converts, and names the devices of an account.
func TestStageReachesTheScreenInTheFormOfItsMembers(t *testing.T) {
	d := dev32(7)
	v := app.StageView{Mode: "stage", Epoch: 3, Speakers: []string{base64.RawURLEncoding.EncodeToString(d[:]), "not-a-peer"}, Host: true, Speaker: true,
		Hands:   []string{hx(1)},
		Without: []string{hx(2)}, Unsigned: true,
		Devices: map[string][]string{hx(1): {hx(1), hx(9)}}}
	got := stageDTO(v)
	if got.Mode != "stage" || got.Epoch != 3 || !got.Host || !got.Speaker || !got.Unsigned {
		t.Fatalf("%+v", got)
	}
	if len(got.Speakers) != 1 || got.Speakers[0] != hex.EncodeToString(d[:]) {
		t.Fatalf("speakers %v: want the one well-formed peer in hex", got.Speakers)
	}
	if len(got.Hands) != 1 || got.Hands[0].Account != hx(1) || len(got.Hands[0].Devices) != 2 {
		t.Fatalf("hands %+v", got.Hands)
	}
	if len(got.Without) != 1 || got.Without[0].Account != hx(2) {
		t.Fatalf("without %+v", got.Without)
	}
}

// The events of a stage reach the screen: the mode, the epoch, the speakers (hex) and a hand.
func TestStageEventsReachTheScreen(t *testing.T) {
	d := dev32(5)
	ev := stageGroupEvent(app.GroupEvent{Kind: "callstage", Group: "g", Room: "r", CallID: "c", Phase: "roster", Mode: "stage", Epoch: 4, Speakers: []string{base64.RawURLEncoding.EncodeToString(d[:])}})
	if ev.Mode != "stage" || ev.Epoch != 4 || len(ev.Speakers) != 1 || ev.Speakers[0] != hex.EncodeToString(d[:]) {
		t.Fatalf("%+v", ev)
	}
	h := stageGroupEvent(app.GroupEvent{Kind: "callhand", From: "abc", Up: true})
	if !h.Up || h.From != "abc" {
		t.Fatalf("%+v", h)
	}
	y := stageGroupEvent(app.GroupEvent{Kind: "callyou", Group: "g", Room: "r", CallID: "c", Phase: "given"})
	if y.Kind != "callyou" || y.Phase != "given" || y.GroupID != "g" {
		t.Fatalf("%+v", y)
	}
	if !stageEventKind("callyou") {
		t.Fatal("the member whose state changed is told")
	}
	if !stageEventKind("callstage") || !stageEventKind("callhand") || stageEventKind("callx") {
		t.Fatal("the kinds the screen is told of")
	}
}

// ---- the API the screen calls, through the facade (STAGE-UI-1, return 1) ------------------------------------------------------

// fakeStageCalls stands for the app's call layer: it answers the stage API and records what it was asked.
type fakeStageCalls struct {
	v2GroupCalls // the rest of the call layer is not used here
	log          []string
	view         app.StageView
	known        bool
	fail         error
}

func (f *fakeStageCalls) StageInfo(g, r string) (app.StageView, bool) {
	f.log = append(f.log, "info "+g+" "+r)
	return f.view, f.known
}
func (f *fakeStageCalls) StageSetMode(_ context.Context, g, r, c string, on bool) error {
	f.log = append(f.log, fmt.Sprintf("mode %s %s %s %v", g, r, c, on))
	return f.fail
}
func (f *fakeStageCalls) StageGive(_ context.Context, g, r, c, p string) error {
	f.log = append(f.log, "give "+g+" "+r+" "+c+" "+p)
	return f.fail
}
func (f *fakeStageCalls) StageTake(_ context.Context, g, r, c, p string) error {
	f.log = append(f.log, "take "+g+" "+r+" "+c+" "+p)
	return f.fail
}
func (f *fakeStageCalls) StageHand(_ context.Context, g, r, c string, up bool) error {
	f.log = append(f.log, fmt.Sprintf("hand %s %s %s %v", g, r, c, up))
	return f.fail
}

func stageApi(t *testing.T, f *fakeStageCalls) *NodeApi {
	api := newFacadeNode(t, config.ProtocolV2)
	api.backends.call = &v2CallBackend{gc: f}
	return api
}

// the screen names a member by the hex a call member has; the app takes the base64url of the same 32 bytes, and give is give, take is take
func TestTheScreenGivesAndTakesTheWordByTheRightCallWithTheRightPeer(t *testing.T) {
	d := dev32(7)
	b64 := base64.RawURLEncoding.EncodeToString(d[:])
	f := &fakeStageCalls{}
	api := stageApi(t, f)
	require.NoError(t, api.StageGive("g", "r", "c", hx(7)))
	require.NoError(t, api.StageTake("g", "r", "c", hx(7)))
	assert.Equal(t, []string{"give g r c " + b64, "take g r c " + b64}, f.log, "give reaches StageGive and take StageTake, with the peer in base64url")
}

func TestAMalformedPeerIsRefusedBeforeTheCallLayerHearsOfIt(t *testing.T) {
	f := &fakeStageCalls{}
	api := stageApi(t, f)
	for _, bad := range []string{"", "zz", hx(7)[:62], hx(7) + "00", base64.RawURLEncoding.EncodeToString(make([]byte, 32))} {
		require.Error(t, api.StageGive("g", "r", "c", bad), bad)
		require.Error(t, api.StageTake("g", "r", "c", bad), bad)
	}
	assert.Empty(t, f.log, "nothing reached the call layer")
}

func TestTheScreenStartsTheStageAndRaisesAHandThroughTheFacade(t *testing.T) {
	f := &fakeStageCalls{}
	api := stageApi(t, f)
	require.NoError(t, api.StageSetMode("g", "r", "c", true))
	require.NoError(t, api.StageSetMode("g", "r", "c", false))
	require.NoError(t, api.StageHand("g", "r", "c", true))
	require.NoError(t, api.StageHand("g", "r", "c", false))
	assert.Equal(t, []string{"mode g r c true", "mode g r c false", "hand g r c true", "hand g r c false"}, f.log)
}

func TestTheRefusalOfTheCallLayerReachesTheScreen(t *testing.T) {
	f := &fakeStageCalls{fail: app.ErrNoStage}
	api := stageApi(t, f)
	require.Error(t, api.StageSetMode("g", "r", "c", true))
	require.Error(t, api.StageHand("g", "r", "c", true))
	require.Error(t, api.StageGive("g", "r", "c", hx(7)))
	require.Error(t, api.StageTake("g", "r", "c", hx(7)))
}

func TestWithoutACallLayerTheStageIsOffNotACrash(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.backends.call = &v2CallBackend{}
	_, err := api.StageInfo("g", "r")
	require.Error(t, err)
	require.Error(t, api.StageHand("g", "r", "c", true))
}

func TestStageInfoIsTheDTOOfTheViewAndNilWithoutACall(t *testing.T) {
	d := dev32(5)
	f := &fakeStageCalls{known: true, view: app.StageView{Mode: "stage", Epoch: 2, Host: true, Speaker: true,
		Speakers: []string{base64.RawURLEncoding.EncodeToString(d[:])}, Hosts: []string{hx(1)},
		Devices: map[string][]string{hx(1): {hx(1), hx(9)}}}}
	api := stageApi(t, f)
	got, err := api.StageInfo("g", "r")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, []string{hx(5)}, got.Speakers)
	require.Len(t, got.Hosts, 1, "the hosts reach the screen: it cannot tell a host's tile from a listener's without them")
	assert.Equal(t, StageMemberDTO{Account: hx(1), Devices: []string{hx(1), hx(9)}}, got.Hosts[0])
	f.known = false
	got, err = api.StageInfo("g", "r")
	require.NoError(t, err)
	assert.Nil(t, got, "no call: nil, not an empty stage")
}

// the events of a stage go to the screen through the one handler of the group events; the others are as they were
func TestTheGroupEventHandlerTellsTheScreenOfAStage(t *testing.T) {
	var got []GroupEvent
	h := (&v2MsgBackend{}).groupEventHandler(func(e GroupEvent) { got = append(got, e) })
	d := dev32(5)
	h(app.GroupEvent{Kind: "callstage", Group: "g", Room: "r", CallID: "c", Mode: "stage", Epoch: 3, Speakers: []string{base64.RawURLEncoding.EncodeToString(d[:])}})
	h(app.GroupEvent{Kind: "callhand", Group: "g", From: "abc", Up: true})
	h(app.GroupEvent{Kind: "callyou", Group: "g", Phase: "given"})
	h(app.GroupEvent{Kind: "callwhatever", Group: "g"})
	h(app.GroupEvent{Kind: "calldice", Group: "g", Title: "T", Phase: "open"})
	require.Len(t, got, 4, "three stage events and the one that was there before; an unknown kind is not told")
	assert.Equal(t, "callstage", got[0].Kind)
	assert.Equal(t, []string{hx(5)}, got[0].Speakers)
	assert.True(t, got[1].Up)
	assert.Equal(t, "given", got[2].Phase)
	assert.Equal(t, "calldice", got[3].Kind, "the other kinds still pass")
}
