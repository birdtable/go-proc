//go:build !darwin && !linux

package awake

import "context"

// fakeStart is this system's own start, whatever the mode: Windows runs no helper, and its power
// request needs no session.
func fakeStart(string) func(context.Context, int) (*holding, error) {
	return start
}

// fakeName is "": no helper runs here.
func fakeName() string {
	return ""
}
