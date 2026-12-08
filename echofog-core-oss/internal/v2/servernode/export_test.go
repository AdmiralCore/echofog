package servernode

import "github.com/echofog/echofog-core/internal/v2/node"

// ListenerSource is the i-th listener of the profile as the server hands it to the runtime, without
// the counting around it.
func ListenerSource(s *Server, i int) node.ListenerSource { return s.sources[i].(countingSource).src }

// Counted is the source as the server hands it to the runtime, with no limits.
func Counted(src node.ListenerSource) node.ListenerSource {
	return countingSource{src: src, gate: newGate(nil, newTrafficMeter(), nil)}
}

// Runtime is the runtime of an open server.
func Runtime(s *Server) *node.Runtime { return s.rt }

// CardDevices is the device list the server puts into its cards.
func CardDevices(s *Server) []byte { return s.devices }
