package app

// SafetyCode is the safety code of two accounts.
func SafetyCode(a, b [32]byte) string { return "" }

// Safety is the safety code of me and the contact, and whether the user marked it as compared.
func (a *App) Safety(node string) (code string, verified bool, err error) { return "", false, nil }

// SetVerified keeps or takes away the user's mark that the safety code of the contact was compared.
func (a *App) SetVerified(node string, on bool) error { return nil }
