package mobile

import "errors"

var errNotImplemented = errors.New("mobile: not implemented")

// Call runs one command of the app layer and returns its result as JSON.
func Call(command, argsJSON string) (string, error) { return "", errNotImplemented }

// NetworkChanged tells the core that the device's network changed.
func NetworkChanged() error { return errNotImplemented }

// Background tells the core the app's lifecycle state: foreground, limited or suspended.
func Background(state string) error { return errNotImplemented }

// NewMnemonic returns a new recovery phrase of 12 words.
func NewMnemonic() (string, error) { return "", errNotImplemented }
