package chat

import "log/slog"

// ShortID is the start of an identifier, 8 hex digits.
func ShortID(b []byte) string { return "" }

// Journal writes one line of the delivery journal.
func Journal(log *slog.Logger, event string, attrs ...any) {}
