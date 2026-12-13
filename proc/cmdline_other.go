//go:build !darwin && !linux && !windows

package proc

import "context"

// cmdlines reads nothing here: CmdlinesContext refuses first.
func cmdlines(context.Context) ([]Cmdline, error) { return nil, errNoTable }
