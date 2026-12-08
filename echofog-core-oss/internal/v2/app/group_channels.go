package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// ---- channels ------------------------------------------------------------------------------------------------

func specOf(ch convlog.Channel) convlog.ChannelSpec {
	return convlog.ChannelSpec{ID: ch.ID, Name: ch.Name, Topic: ch.Topic, Parent: ch.Parent, Open: ch.Open, Voice: ch.Voice,
		ReadOnly: ch.ReadOnly, Broadcast: ch.Broadcast, Category: ch.Category, Position: ch.Position, SlowSecs: ch.SlowSecs, Overrides: ch.Overrides}
}

// GroupChannels lists the channels and categories of a group (not the main channel, not removed ones).
func (a *App) GroupChannels(id string) ([]convlog.Channel, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	var out []convlog.Channel
	for _, ch := range cv.Log().Channels(c) {
		if !ch.Removed && ch.ID != "" {
			out = append(out, ch)
		}
	}
	return out, nil
}

func (a *App) saveChannel(ctx context.Context, cv Convs, c convlog.Conv, s convlog.ChannelSpec) (convlog.Channel, error) {
	raw, _, err := cv.Log().AppendChannel(c, s)
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return convlog.Channel{}, ErrChannelRequest
		}
		return convlog.Channel{}, rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	ch, _ := cv.Log().ChannelOf(c, s.ID)
	return ch, nil
}

// GroupChannelSave makes or changes a channel or a category. A new one may come with no id at all:
// the core mints one, as the protocol-1 backend does, so a client never invents an identifier. A
// channel that exists keeps its id and its kind (a text channel stays text, a room a room), and a
// category is never a room and sits in no category.
func (a *App) GroupChannelSave(ctx context.Context, id string, s convlog.ChannelSpec) (convlog.Channel, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return convlog.Channel{}, err
	}
	if s.ID == "" {
		b := make([]byte, 6)
		if _, err := rand.Read(b); err != nil {
			return convlog.Channel{}, err
		}
		s.ID = "c" + hex.EncodeToString(b)
		next := int32(0) // one past the highest live position of its kind: after removals too
		for _, ch := range cv.Log().Channels(c) {
			if ch.ID != "" && !ch.Removed && sameKind(ch, convlog.Channel{Voice: s.Voice, Category: s.Category}) && ch.Position+1 > next {
				next = ch.Position + 1
			}
		}
		s.Position = next // a new one goes to the end of its kind
	} else if cur, ok := cv.Log().ChannelOf(c, s.ID); ok && !cur.Removed {
		s.Voice, s.Category = cur.Voice, cur.Category
	}
	if s.Category {
		s.Voice, s.Parent, s.ReadOnly, s.Broadcast, s.SlowSecs = false, "", false, false, 0
	}
	if !channelLineOK(s.Name) || !channelLineOK(s.Topic) {
		return convlog.Channel{}, ErrChannelRequest // refused before anything is written
	}
	return a.saveChannel(ctx, cv, c, s)
}

// channelLineOK: a channel name or topic is one line of text, with no line break and no control
// character (the window sends it so; the receiving side checks only its length and UTF-8).
func channelLineOK(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// GroupChannelRemove removes a channel or a category.
func (a *App) GroupChannelRemove(ctx context.Context, id, ch string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	cur, ok := cv.Log().ChannelOf(c, ch)
	if !ok || cur.Removed || ch == "" {
		return ErrRequest
	}
	s := specOf(cur)
	s.Remove = true
	_, err = a.saveChannel(ctx, cv, c, s)
	return err
}

func sameKind(x, y convlog.Channel) bool { return x.Voice == y.Voice && x.Category == y.Category }

// GroupChannelMove puts a channel at index among the channels of its kind.
func (a *App) GroupChannelMove(ctx context.Context, id, ch string, index int) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	cur, ok := cv.Log().ChannelOf(c, ch)
	if !ok || cur.Removed || ch == "" || index < 0 {
		return ErrRequest
	}
	var sibs []convlog.Channel
	for _, x := range cv.Log().Channels(c) {
		if x.ID != "" && x.ID != ch && !x.Removed && sameKind(x, cur) {
			sibs = append(sibs, x)
		}
	}
	sort.SliceStable(sibs, func(i, j int) bool {
		if sibs[i].Position != sibs[j].Position {
			return sibs[i].Position < sibs[j].Position
		}
		return sibs[i].Created < sibs[j].Created
	})
	if index > len(sibs) {
		index = len(sibs)
	}
	order := append(append(append([]convlog.Channel{}, sibs[:index]...), cur), sibs[index:]...)
	for i, x := range order {
		if int(x.Position) == i && x.ID != ch {
			continue
		}
		s := specOf(x)
		s.Position = int32(i)
		if _, err := a.saveChannel(ctx, cv, c, s); err != nil {
			return err
		}
	}
	return nil
}

// GroupChannelPlace puts a channel in a category ("" takes it out of any).
func (a *App) GroupChannelPlace(ctx context.Context, id, ch, parent string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	cur, ok := cv.Log().ChannelOf(c, ch)
	if !ok || cur.Removed || cur.Category {
		return ErrRequest
	}
	if parent != "" {
		p, ok := cv.Log().ChannelOf(c, parent)
		if !ok || p.Removed || !p.Category {
			return ErrRequest
		}
	}
	s := specOf(cur)
	s.Parent = parent
	_, err = a.saveChannel(ctx, cv, c, s)
	return err
}

// GroupCategoriesSetup makes a text and a voice category (once) and puts the channels that sit in
// none under the one of their kind. It returns the ids of the two categories.
func (a *App) GroupCategoriesSetup(ctx context.Context, id, text, voice string) ([]string, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	ids := []string{"cat-text", "cat-voice"}
	for i, name := range []string{text, voice} {
		if cur, ok := cv.Log().ChannelOf(c, ids[i]); ok && !cur.Removed {
			continue
		}
		if _, err := a.saveChannel(ctx, cv, c, convlog.ChannelSpec{ID: ids[i], Name: name, Category: true, Position: int32(i)}); err != nil {
			return nil, err
		}
	}
	for _, x := range cv.Log().Channels(c) {
		if x.ID == "" || x.Removed || x.Category || x.Parent != "" {
			continue
		}
		parent := ids[0]
		if x.Voice {
			parent = ids[1]
		}
		s := specOf(x)
		s.Parent = parent
		if _, err := a.saveChannel(ctx, cv, c, s); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// GroupMainChannel is the main channel's settings.
func (a *App) GroupMainChannel(id string) (convlog.Channel, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return convlog.Channel{}, err
	}
	return cv.Log().MainChannel(c), nil
}

// GroupMainChannelSave changes the main channel's settings (name, topic, slow mode, overrides).
func (a *App) GroupMainChannelSave(ctx context.Context, id string, s convlog.ChannelSpec) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	s.ID, s.Voice, s.Remove, s.Category = "", false, false, false
	_, err = a.saveChannel(ctx, cv, c, s)
	return err
}

// GroupPhoto sets the group's picture.
func (a *App) GroupPhoto(ctx context.Context, id string, photo []byte) error {
	if len(photo) > GroupPhotoMax {
		return ErrPhotoTooBig
	}
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	raw, _, err := cv.Log().AppendGroupPhoto(c, photo)
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return ErrRequest
		}
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// ChatThreads lists the messages of a chat that have comments, the most recently active first.
func (a *App) ChatThreads(ctx context.Context, ref ChatRef) ([]convlog.Message, error) {
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return nil, err
	}
	cv, _ := a.convs()
	return a.dress(cv.Log().Threads(c, ref.Channel, 0)), nil
}

// ChatThreadTitle names the thread under root.
func (a *App) ChatThreadTitle(ctx context.Context, ref ChatRef, root, title string) error {
	return a.chatOp(ctx, ref, root, func(l *convlog.Log, c convlog.Conv, t convlog.EventID) ([]byte, error) {
		raw, _, err := l.AppendThreadTitle(c, t, title)
		return raw, err
	})
}
