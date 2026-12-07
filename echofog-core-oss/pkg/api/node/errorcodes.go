package node

import "github.com/echofog/echofog-core/pkg/api/v2api"

// CodedMessage is how a failure crosses to the window: its code before its text, when it has one.
func CodedMessage(text string) string { return v2api.CodedMessage(text) }
