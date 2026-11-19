package app

// NoteStateForTest records that the chat/2 message msg carries the event, as the sending side does.
func NoteStateForTest(s *ChatStates, msg [16]byte, event string) { s.note(msg, event) }

// MaxTrackedStates is how many own events the tracker keeps, in memory and on disk.
const MaxTrackedStates = maxTracked

// InDownloadsForTest is the rule that decides which files the cache may remove.
func InDownloadsForTest(a *App, p string) bool { return a.inDownloads(p) }
