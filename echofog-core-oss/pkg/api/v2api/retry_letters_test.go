package v2api

import (
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

type countingConvs struct {
	*convsync.Engine
	n *atomic.Int32
}

func (c countingConvs) RetryLetters() { c.n.Add(1) }

// 1033 (accept): the node tells the handler of the letters of members that a card of an anchor came. The handler the
// stack is composed with must pass that on to the conversation engine of the app.
func TestACardThatCameReachesTheEngineThroughTheComposedHandler(t *testing.T) {
	h := newHost(t, nil)
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var n atomic.Int32
	cfg := h.cfg.App
	cfg.Runtime, cfg.Links, cfg.Clock = c.Runtime, c.Links, c.Runtime.Clock()
	cfg.Convs, cfg.Groups = countingConvs{c.Convs, &n}, c.Book
	a, err := app.New(cfg)
	if err != nil {
		t.Fatalf("app: %v", err)
	}
	retrier, ok := any(lazyMembers{func() *app.App { return a }}).(interface{ RetryLetters() })
	if !ok {
		t.Fatal("the handler the node is given cannot be told that a card came")
	}
	retrier.RetryLetters()
	if n.Load() != 1 {
		t.Fatalf("the engine was told %d times", n.Load())
	}
	any(lazyMembers{func() *app.App { return nil }}).(interface{ RetryLetters() }).RetryLetters() // before the app is there
}
