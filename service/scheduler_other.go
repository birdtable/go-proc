//go:build !windows

package service

// schedulerRuns is asked on Windows alone: no other system has a Task Scheduler.
func schedulerRuns() (bool, error) { return false, errAbsent }
