// Package names implements names/1 (docs/protocol/v2/names.md): the directory @name → account
// key on a name server. The package knows nothing about the runtime: the node supplies the store,
// the names key, the clock and the signed list, and registers Handle over the service registry.
package names

import "github.com/echofog/echofog-core/internal/v2/service"

// Version is the names/1 service version.
const Version uint64 = 1

// Frame types (names.md §5).
const (
	TypeHello uint64 = 0x40 + iota
	TypePuzzle
	TypeClaim
	TypeResult
	TypeLookup
	TypeRecord
	TypeSearch
	TypeFound
)

// Purposes of HELLO.
const (
	PurposeClaim  uint32 = 1
	PurposeSearch uint32 = 2
	PurposeLookup uint32 = 3
)

// Statuses of an answer (names.md §5).
const (
	StatusOK uint32 = iota
	StatusTaken
	StatusReserved
	StatusBadName
	StatusTooSoon
	StatusPuzzle
	StatusRate
	StatusStale
	StatusInvalid
	StatusQueued
)

// KindOfficial is the kind of a name of this service.
const KindOfficial uint32 = 1

// Spec is the service as it is registered: its frames and their maxima.
func Spec() service.Spec {
	return service.Spec{ID: service.Names, Name: "names", Versions: map[uint64]service.Version{Version: {Types: []service.FrameType{
		{Type: TypeHello, Name: "HELLO", Max: 16}, {Type: TypePuzzle, Name: "PUZZLE", Max: 64},
		{Type: TypeClaim, Name: "CLAIM", Max: 18432}, {Type: TypeResult, Name: "RESULT", Max: 19456},
		{Type: TypeLookup, Name: "LOOKUP", Max: 96}, {Type: TypeRecord, Name: "RECORD", Max: 19456},
		{Type: TypeSearch, Name: "SEARCH", Max: 96}, {Type: TypeFound, Name: "FOUND", Max: 1024},
	}}}}
}
