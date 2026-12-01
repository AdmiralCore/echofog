package app

import "errors"

// ErrBanned reports a join to a group this node was banned from: it may not come back by a link.
// (Stub: the red commit; the rule comes with the fix.)
var ErrBanned = errors.New("app: banned from the group")
