package node

import "context"

// BeginDialRun starts one pass over candidates. It returns the context to dial under and the
// function that ends the pass.
func (r *Runtime) BeginDialRun(ctx context.Context) (context.Context, func()) {
	return ctx, func() {}
}
