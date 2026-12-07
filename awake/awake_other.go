//go:build !darwin && !linux && !windows

package awake

// start is errNoWay: this system has no hold here.
func start(int) (*holding, error) {
	return nil, errNoWay
}
