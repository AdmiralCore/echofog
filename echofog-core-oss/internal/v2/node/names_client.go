package node

import (
	"context"
	"errors"

	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// OpenNames opens a names/1 stream to the name server of card.
func (r *Runtime) OpenNames(context.Context, *objects.Card) (names.Stream, func(), error) {
	return nil, nil, errors.New("node: not built")
}
