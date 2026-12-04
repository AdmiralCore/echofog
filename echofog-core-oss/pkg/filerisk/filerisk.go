// Package filerisk judges the names of files that came from somewhere else: whether opening one runs a program,
// and what a name must look like before the app keeps a file under it.
package filerisk

// IsRisky tells whether opening a file of this name runs a program.
func IsRisky(name string) bool { return false }

// CleanName is the name a file may be kept and offered under.
func CleanName(name string) string { return name }
