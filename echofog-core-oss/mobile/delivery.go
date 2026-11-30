package mobile

import (
	"context"
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// Stubs: the tests come first.

const newMessageEvent = ""

var (
	fetchMailbox = func(ctx context.Context, rt *node.Runtime) error { return rt.FetchMailbox(ctx) }
	wakeMailbox  = func(rt *node.Runtime) { rt.WakeMailbox() }
)

func announces(app.ConvChange, func(convlog.Message) string) bool { return false }

func (i *instance) onChat(c app.ConvChange, _ func(convlog.Message) string) { i.ev.emit(chatEvent(c)) }

// FetchOnce is not written yet.
func FetchOnce(timeoutSeconds int) error { return errors.New("not written") }
