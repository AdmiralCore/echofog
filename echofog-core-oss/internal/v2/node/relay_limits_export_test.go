package node

import "reflect"

// RelayCircuitsPerSession is the limit the node's relay was built with.
func RelayCircuitsPerSession(r *Runtime) int {
	return int(reflect.ValueOf(r.relaySrv).Elem().FieldByName("cfg").FieldByName("Limits").FieldByName("PerSession").Int())
}
