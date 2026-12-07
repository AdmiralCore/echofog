package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/ratelimit"
	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

// History between the devices of one account (MULTIDEVICE-SPEC-1 step 6, docs/protocol/v2/sync.md): a device asks
// another one of the signed list for what it lacks of a direct chat, one batch at a time. The request is a word of
// sync/1; the batch is a letter of its own, with a rate of its own. Groups come by their ordinary sync, files not at all.

// histBatchPrefix opens the metadata of a batch: the contact's node and the position it ends at.
const histBatchPrefix = "foghist1:"

// The limits of the history one device hands another (variables: a test shrinks them).
var (
	histMaxEvents  = 5000
	histBatchBytes = 40 << 10 // a letter of chat/2 holds 49 152 bytes
	// histRate and histBurst bound what a device hands out, in bytes a second and at once.
	histRate  = 1 << 20
	histBurst = 256 << 10
	// histAsks is how many requests a device may make at once; they come back at 10 a second.
	histAsks = 40
	// histWindow is how far back the history goes.
	histWindow = 90 * 24 * time.Hour
)

const (
	// histPace is the pause between a batch taken and the next request: under the 10 words a second a device takes,
	// and under 400 KB a second.
	histPace  = 110 * time.Millisecond
	histRetry = 30 * time.Second
	// histBackoff doublings of histRetry (32 minutes): a device that stays away is asked ever more rarely.
	histBackoff = 6
	// maxHistWord bounds a request. It holds the numbers of every lane of both sides of a chat (2 x 64, under 90
	// bytes each) and goes in one letter, which takes 49 152 bytes.
	maxHistWord = 16 << 10
	histLife    = time.Minute
	histKey     = "history/"
	maxHistPull = 512 // chats asked for at once
)

// ownDirect writes to one other device of this account (*chat.Service does).
type ownDirect interface {
	SendOwnTo(device [32]byte, m *chatpb.PersonalMessageProto, life time.Duration) bool
}

type histState struct {
	mu    sync.Mutex
	pulls map[[32]byte]*histPull      // by the contact's node
	out   *ratelimit.Keyed[[32]byte]  // bytes handed out, by device
	asks  *ratelimit.Keyed[[32]byte]  // requests, by device
	off   bool                        // the app stopped
	start func()                      // the first pull after Start
	busy  atomic.Pointer[func() bool] // SetInCall
}

type histPull struct {
	device [32]byte // the device asked
	next   int      // which of the other devices to ask when this one does not answer
	misses int      // requests since the last batch
	stop   func()   // the timer armed: the pause, or the wait for an answer
}

// SetInCall tells the app how to ask whether a call is going on: the calls are built after the app.
func (a *App) SetInCall(f func() bool) { a.hist.busy.Store(&f) }

// InCall says whether a call is going on, as far as the app was told.
func (a *App) InCall() bool { return a.inCall() }

func (a *App) inCall() bool {
	if f := a.hist.busy.Load(); f != nil && (*f)() {
		return true
	}
	return a.cfg.InCall != nil && a.cfg.InCall()
}

// otherOwnDevices are the other devices of the signed list.
func (a *App) otherOwnDevices() [][32]byte {
	rt, ok := a.cfg.Runtime.(deviceLister)
	if !ok {
		return nil
	}
	var out [][32]byte
	for _, d := range rt.AccountDevices() {
		if k, err := keys.Parse(d.Key); err == nil && !d.This {
			out = append(out, k.ID())
		}
	}
	return out
}

// HistoryPull asks another device of the account for what this one lacks of the direct chats. It goes on by itself,
// a batch at a time; the position reached is kept, so a later call asks only for what came after.
func (a *App) HistoryPull() {
	if _, ok := a.cfg.Chat.(ownDirect); !ok || a.cfg.Convs == nil || len(a.otherOwnDevices()) == 0 {
		return
	}
	list, err := a.Contacts()
	if err != nil {
		return
	}
	a.hist.mu.Lock()
	a.hist.off = false
	a.hist.mu.Unlock()
	for _, c := range list {
		if n, ok := nodeBytes(c.Node); ok && !c.Blocked && !a.ownNode(n) {
			a.histAsk(n)
		}
	}
}

// histStartAfter lets the devices find each other before the first request.
const histStartAfter = 10 * time.Second

func (a *App) startHistory() {
	a.hist.mu.Lock()
	defer a.hist.mu.Unlock()
	a.hist.off = false
	if len(a.otherOwnDevices()) > 0 {
		a.hist.start = a.readAfter(histStartAfter, a.HistoryPull)
	}
}

func (a *App) stopHistory() {
	a.hist.mu.Lock()
	defer a.hist.mu.Unlock()
	a.hist.off = true
	if a.hist.start != nil {
		a.hist.start()
		a.hist.start = nil
	}
	for _, p := range a.hist.pulls {
		if p.stop != nil {
			p.stop()
		}
	}
	a.hist.pulls = nil
}

// histArm replaces the timer of the pull of node.
func (a *App) histArm(node [32]byte, p *histPull, d time.Duration) {
	stop := a.readAfter(d, func() { a.histAsk(node) })
	a.hist.mu.Lock()
	old := p.stop
	p.stop = stop
	a.hist.mu.Unlock()
	if old != nil {
		old()
	}
}

// histAsk asks for the next batch of the chat with node; with no answer in time it asks the next device.
func (a *App) histAsk(node [32]byte) {
	s, ok := a.cfg.Chat.(ownDirect)
	devs := a.otherOwnDevices()
	if !ok || len(devs) == 0 {
		return
	}
	a.hist.mu.Lock()
	if a.hist.off {
		a.hist.mu.Unlock()
		return
	}
	if a.hist.pulls == nil {
		a.hist.pulls = map[[32]byte]*histPull{}
	}
	p := a.hist.pulls[node]
	if p == nil {
		if len(a.hist.pulls) >= maxHistPull {
			a.hist.mu.Unlock()
			return
		}
		p = &histPull{}
		a.hist.pulls[node] = p
	}
	a.hist.mu.Unlock()
	if a.inCall() {
		a.histArm(node, p, histRetry)
		return
	}
	c, err := a.histConv(context.Background(), node)
	if err != nil {
		return
	}
	cv, err := a.convs()
	if err != nil {
		return
	}
	m := syncMsg{K: "hist", ID: hex.EncodeToString(node[:]), Have: map[string]uint64{}}
	for _, h := range cv.Log().Want(c).GetWant().GetHave() {
		if h.GetSeq() > 0 {
			m.Have[convlog.WriterKey(h.GetAuthor(), h.GetLane())] = h.GetSeq()
		}
	}
	if v, err := a.cfg.Store.Get([]byte(histKey + m.ID)); err == nil {
		m.Cursor = string(v)
	}
	raw, err := json.Marshal(m)
	if err == nil && len(raw) > maxHistWord {
		// never silent: without the numbers some events come again, and are known by then
		m.Have = nil
		raw, err = json.Marshal(m)
	}
	if err != nil {
		return
	}
	a.hist.mu.Lock()
	p.device = devs[p.next%len(devs)]
	p.next++
	dev, wait := p.device, histRetry<<min(p.misses, histBackoff)
	p.misses++
	a.hist.mu.Unlock()
	// the retry first: the answer may come before SendOwnTo returns, and arms the pause in its place
	a.histArm(node, p, wait)
	s.SendOwnTo(dev, &chatpb.PersonalMessageProto{Metadata: syncPrefix + string(raw)}, histLife)
}

// histConv is the direct chat of the account with node.
func (a *App) histConv(ctx context.Context, node [32]byte) (convlog.Conv, error) {
	return a.resolve(ctx, ChatRef{Kind: "dm", ID: hex.EncodeToString(node[:])}, false)
}

func histCursor(s string) (uint64, convlog.EventID) {
	var id convlog.EventID
	lam, rest, ok := strings.Cut(s, "-")
	b, err := hex.DecodeString(rest)
	n, nerr := strconv.ParseUint(lam, 10, 64)
	if !ok || err != nil || nerr != nil || len(b) != len(id) {
		return 0, convlog.EventID{}
	}
	copy(id[:], b)
	return n, id
}

// histServe hands the asking device (already checked to be on the signed list) the next batch of one direct chat.
func (a *App) histServe(ctx context.Context, device [32]byte, m syncMsg) {
	s, ok := a.cfg.Chat.(ownDirect)
	node, nok := nodeBytes(m.ID)
	if !ok || !nok || a.ownNode(node) || a.inCall() {
		return
	}
	if !a.histAskAllowed(device) {
		return // the asker asks again
	}
	c, err := a.histConv(ctx, node)
	cv, cerr := a.convs()
	if err != nil || cerr != nil || c.Kind != convlog.KindDM {
		return
	}
	lam, after := histCursor(m.Cursor)
	var events [][]byte
	size, more, end := 0, false, m.Cursor
	for _, e := range cv.Log().Window(c, a.cfg.Clock.Now().Add(-histWindow).UnixMilli(), histMaxEvents, m.Have) {
		if !e.After(lam, after) || len(e.Raw) > chatpb.MaxLetterContent-1024 {
			continue
		}
		if len(events) > 0 && size+len(e.Raw)+8 > histBatchBytes {
			more = true
			break
		}
		events = append(events, e.Raw)
		size += len(e.Raw) + 8
		end = strconv.FormatUint(e.Lamport, 10) + "-" + hex.EncodeToString(e.ID[:])
	}
	body, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_Events{Events: &convlog.Events{
		Conv: c.ID[:], Events: events, More: more}}})
	if err != nil {
		return
	}
	a.hist.mu.Lock()
	if a.hist.out == nil {
		a.hist.out = ratelimit.NewKeyed[[32]byte](float64(histRate), float64(histBurst), 16)
	}
	limit := a.hist.out
	a.hist.mu.Unlock()
	if !limit.AllowAt(device, float64(len(body)), a.cfg.Clock.Now()) {
		return // the asker asks again
	}
	s.SendOwnTo(device, &chatpb.PersonalMessageProto{ConvSync: body, Metadata: histBatchPrefix + m.ID + ":" + end}, histLife)
}

func (a *App) histAskAllowed(device [32]byte) bool {
	a.hist.mu.Lock()
	if a.hist.asks == nil {
		a.hist.asks = ratelimit.NewKeyed[[32]byte](10, float64(histAsks), 16)
	}
	limit := a.hist.asks
	a.hist.mu.Unlock()
	return limit.AllowAt(device, 1, a.cfg.Clock.Now())
}

// histTake takes a batch this device asked for. An error only for what could not be written down.
func (a *App) histTake(ctx context.Context, device [32]byte, pm *chatpb.PersonalMessageProto) error {
	id, end, ok := strings.Cut(strings.TrimPrefix(pm.GetMetadata(), histBatchPrefix), ":")
	node, nok := nodeBytes(id)
	if !ok || !nok {
		return nil
	}
	a.hist.mu.Lock()
	p := a.hist.pulls[node]
	asked := p != nil && p.device == device
	a.hist.mu.Unlock()
	if !asked {
		return nil
	}
	s, err := convlog.DecodeSync(pm.GetConvSync())
	if err != nil {
		return nil
	}
	c, err := a.histConv(ctx, node)
	cv, cerr := a.convs()
	if err != nil || cerr != nil {
		return nil
	}
	if err := cv.Log().TakeHistory(c, s.GetEvents().GetEvents()); err != nil {
		return err // the position stays: the batch comes again
	}
	a.hist.mu.Lock()
	p.misses = 0
	a.hist.mu.Unlock()
	if lam, _ := histCursor(end); lam > 0 {
		if err := a.cfg.Store.Put([]byte(histKey+id), []byte(end)); err != nil {
			return err
		}
	}
	if s.GetEvents().GetMore() {
		a.histArm(node, p, histPace)
		return nil
	}
	a.hist.mu.Lock()
	stop := p.stop
	delete(a.hist.pulls, node)
	a.hist.mu.Unlock()
	if stop != nil {
		stop()
	}
	return nil
}
