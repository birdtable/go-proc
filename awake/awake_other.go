//go:build !darwin && !linux && !windows

package awake

import "context"

// OutlivesCaller is whether a hold outlives a caller of Hold that exits before its pid ends,
// without a release. It is false here: Hold is refused with errors.ErrUnsupported, and no hold is
// made at all.
const OutlivesCaller = false

// start is errNoWay: this system has no hold here.
func start(context.Context, int) (*holding, error) {
	return nil, errNoWay
}
