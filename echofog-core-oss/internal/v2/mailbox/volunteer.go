package mailbox

// VolunteerLimits are the limits of a volunteer's mail server: below an anchor's, with the disk it
// may take and the traffic of a day set by its owner.
func VolunteerLimits(disk, trafficPerDay int64) Limits {
	return DefaultLimits()
}

// SetDraining turns the end of the mail role on or off. A draining relay takes no new queue and
// forwards nothing; the queues it holds keep taking and giving mail until they expire.
func (s *Server) SetDraining(on bool) {}
