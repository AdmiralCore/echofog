package node

import (
	"errors"

	"github.com/echofog/echofog-core/pkg/api/v2api"
)

type (
	UpdateNotice    = v2api.UpdateNotice
	ErrorScreenInfo = v2api.ErrorScreenInfo
	v2Notices       = Notices // moves to v2api with v2_notices.go
)

// V2Update is the newest release the signed manifest offers, or nil.
func (n *NodeApi) V2Update() *UpdateNotice { return n.v2n.Update() }

// OnV2Notice registers the UI's handler of runtime notices (kind, Russian text, the update if
// the notice is one). Call it before or after AttachV2; one handler is kept. The handler runs on
// the runtime's goroutine and must not block.
func (n *NodeApi) OnV2Notice(fn func(kind, text string, update *UpdateNotice)) { n.v2n.OnNotice(fn) }

// ErrorScreenOf says which full-screen error an error of this facade has.
func ErrorScreenOf(err error) (ErrorScreenInfo, bool) {
	var e *v2UserError
	if !errors.As(err, &e) || e.Screen == nil {
		return ErrorScreenInfo{}, false
	}
	return ErrorScreenInfo{Code: e.Screen.Code, Title: e.Screen.Title, Text: e.Screen.Text}, true
}
