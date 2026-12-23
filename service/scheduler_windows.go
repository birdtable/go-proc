package service

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a service's state, asked with read access alone, is x/sys's call alone
)

// schedulerRuns says whether the Task Scheduler service, Schedule, runs, as the system's service
// manager gives its state. It asks to connect and to read the state, and for no other right, so no
// elevation is needed. A system with no such service is false.
func schedulerRuns() (runs bool, err error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, fmt.Errorf("the system's service manager could not be opened: %w", err)
	}
	defer func() { err = errors.Join(err, windows.CloseServiceHandle(manager)) }()
	name, err := windows.UTF16PtrFromString("Schedule")
	if err != nil {
		return false, fmt.Errorf("the service's name could not be given: %w", err)
	}
	schedule, err := windows.OpenService(manager, name, windows.SERVICE_QUERY_STATUS)
	switch {
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("the service could not be opened: %w", err)
	}
	defer func() { err = errors.Join(err, windows.CloseServiceHandle(schedule)) }()
	var status windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(schedule, &status); err != nil {
		return false, fmt.Errorf("the service's state could not be read: %w", err)
	}
	return status.CurrentState == windows.SERVICE_RUNNING, nil
}
