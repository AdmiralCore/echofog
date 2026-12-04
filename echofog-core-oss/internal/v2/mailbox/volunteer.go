package mailbox

import (
	"time"
)

// What a volunteer's mail server may take when its owner names no other caps.
const (
	DefaultVolunteerDisk    = 200 << 20
	DefaultVolunteerTraffic = 1 << 30
)

// VolunteerLimits are the limits of a volunteer's mail server: below an anchor's, with the disk it
// may take and the traffic of a day set by its owner. A cap of 0 or less is the default one.
// Private and public mail are counted apart, so each gets half of the disk.
func VolunteerLimits(disk, trafficPerDay int64) Limits {
	if disk < 2 {
		disk = DefaultVolunteerDisk
	}
	if trafficPerDay <= 0 {
		trafficPerDay = DefaultVolunteerTraffic
	}
	l := DefaultLimits()
	l.PrivateItems, l.PrivateBytes = 300, 5<<20
	l.PublicItems, l.PublicBytes = 50, 1<<20
	l.TotalItems, l.TotalBytes = 20000, disk/2
	l.DedupeItems = 20000
	l.QueuesPerNode = 32
	l.QuotaItemsPerDay, l.QuotaBytesPerDay = 2000, 20<<20
	l.MaxWaiters, l.NewSessionsPerSecond = 128, 20
	l.TrafficBytesPerDay = trafficPerDay
	return l
}

// SetDraining turns the end of the mail role on or off. A draining relay takes no new queue and
// forwards nothing; the queues it holds keep taking and giving mail until they expire.
func (s *Server) SetDraining(on bool) { s.draining.Store(on) }

// trafficKey holds the bytes of mail one day has cost.
func trafficKey(now time.Time) []byte {
	return quotaKey("w", nil, uint64(now.Unix()/86400))
}

// trafficAllowsLocked says that n more bytes fit into the day's cap. A damaged counter fits nothing.
func (s *Server) trafficAllowsLocked(now time.Time, n uint64) bool {
	if s.lim.TrafficBytesPerDay <= 0 {
		return true
	}
	c, err := s.readQuotaLocked(trafficKey(now))
	return err == nil && c.Bytes+n <= uint64(s.lim.TrafficBytesPerDay)
}

// trafficAddLocked counts n bytes against the day. The mail is taken or given already, so a
// counter that cannot be written is only logged.
func (s *Server) trafficAddLocked(now time.Time, n uint64) {
	if s.lim.TrafficBytesPerDay <= 0 || n == 0 {
		return
	}
	key := trafficKey(now)
	c, err := s.readQuotaLocked(key)
	if err == nil {
		c.Items++
		c.Bytes += n
		err = s.cfg.Store.PutTTL(key, encodeCounter(c), 2*24*time.Hour)
	}
	if err != nil {
		s.log.Warn("mailbox: traffic counter", "err", err)
	}
}
