//go:build unix

package proc

import "syscall" //nolint:depguard // arch.ports.23: the umask, and the lock a fork holds, which package os does not give

// narrowUmask adds by to the mask. It reads the mask by setting 0777, which gives no right in the moment
// it stands, where by would widen a stricter mask. ForkLock, which Go holds for each fork, is held over
// the two calls: a child forked between them would keep 0777 for good, and a second narrowUmask there
// would read 0777 as the old mask and leave it set.
func narrowUmask(by int) error {
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	old := syscall.Umask(0o777) //nolint:forbidigo // supply.intake.6: the ban is on a umask set around a socket's bind; proc is the platform library that narrows the process's own, for good
	syscall.Umask(old | by)     //nolint:forbidigo // supply.intake.6: as above
	return nil
}
