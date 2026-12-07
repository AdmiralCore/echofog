package mobile

import "github.com/echofog/echofog-core/pkg/api/v2api"

type codedError struct {
	text string
	err  error
}

func (e *codedError) Error() string { return e.text }
func (e *codedError) Unwrap() error { return e.err }

// coded puts the code of a failure before its text: the window turns it into its own words.
func coded(err error) error {
	if err == nil {
		return nil
	}
	if text := v2api.CodedMessage(err.Error()); text != err.Error() {
		return &codedError{text: text, err: err}
	}
	return err
}
