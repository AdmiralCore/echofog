package node

import "github.com/echofog/echofog-core/internal/services/call"

// streamStatsDTO is the statistics of a stream as the app reads them; noPath is the media the call
// transport had no path for.
func streamStatsDTO(d call.StreamDiag, noPath uint64) StreamStatsDTO { return StreamStatsDTO{} }
