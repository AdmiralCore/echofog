package app

// HistoryPull asks another device of the account for the direct chats this one lacks.
func (a *App) HistoryPull() {}

// The limits of the history one device hands another (variables: a test shrinks them).
var (
	histMaxEvents  = 5000
	histBatchBytes = 40 << 10
)
