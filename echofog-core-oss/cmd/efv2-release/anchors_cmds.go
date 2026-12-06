package main

import (
	"errors"
	"io"
)

// cmdAnchors is `efv2-release anchors sign`: it signs the anchor list of a release.
func cmdAnchors(args []string, stdout io.Writer) error {
	return errors.New("anchors: not implemented")
}
