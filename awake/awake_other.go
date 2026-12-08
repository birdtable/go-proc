//go:build !darwin && !linux && !windows

package awake

import "context"

// start is errNoWay: this system has no hold here.
func start(context.Context, int) (*holding, error) {
	return nil, errNoWay
}
