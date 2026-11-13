package convlog

// WalkMessages calls fn for every message view of c, thread comments included. Only events the log
// accepted have a view, so an event from a stranger, a forged one or an unsigned imported line is
// never handed out. The order is unspecified; fn returning false stops the walk.
func (l *Log) WalkMessages(c Conv, fn func(Message) bool) {}
