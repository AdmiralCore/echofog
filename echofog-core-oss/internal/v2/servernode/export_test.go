package servernode

import "github.com/echofog/echofog-core/internal/v2/node"

// ListenerSource is the i-th listener of the profile as the server hands it to the runtime, without
// the counting around it.
func ListenerSource(s *Server, i int) node.ListenerSource { return s.sources[i].(countingSource).src }
