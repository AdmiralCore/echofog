package node

import "github.com/echofog/echofog-core/internal/v2/app"

// CallTag is what a log line holds of a call, whose ID is a secret: the window takes it from here, so that its lines
// meet the core's.
func CallTag(callID string) string { return app.CallTag(callID) }
