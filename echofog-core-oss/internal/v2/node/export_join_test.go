package node

import "github.com/echofog/echofog-core/internal/v2/session"

// Test seams of JOIN-POLICY-SPEC-1 (draft docs/protocol/v2/drafts/join-policy.md).
var (
	// ObserveAddr feeds one OBSERVED_ADDR report to the runtime's observer.
	ObserveAddr = func(r *Runtime, ob session.Observation) session.Verdict { return r.observer.Observe(ob) }
	// RepairOptOf is what a repair of the session would dial with.
	RepairOptOf = func(r *Runtime, sid [16]byte) DialOpt { return r.repairOptFor(sid) }
)
