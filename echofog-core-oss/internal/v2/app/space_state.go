package app

import "errors"

// ErrBanned reports a join to a group this node was banned from: a link does not bring it in again.
var ErrBanned = errors.New("app: banned from the group")
