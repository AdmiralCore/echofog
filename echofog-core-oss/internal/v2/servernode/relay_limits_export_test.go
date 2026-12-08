package servernode

import "reflect"

// RelayCircuitLimits are the limits the server's relay was built with: for one session and in all.
func RelayCircuitLimits(s *Server) (perSession, total int) {
	l := reflect.ValueOf(s.rt).Elem().FieldByName("relaySrv").Elem().FieldByName("cfg").FieldByName("Limits")
	return int(l.FieldByName("PerSession").Int()), int(l.FieldByName("Total").Int())
}
