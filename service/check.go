package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/birdtable/go-proc/internal/systemd"
)

// ErrNotRunning is Check's plain no: this system has a manager the package drives, and it is not
// running here, as systemd is not this system's init, or the scope's own manager did not answer. An
// answer that could not be read never matches it.
var ErrNotRunning = errors.New("this system's service manager is not running here")

// errNotRunning is ErrNotRunning as built, which the package's own errors wrap, so a program that
// stores another value in the exported name changes no answer.
var errNotRunning = ErrNotRunning

// Check says whether the manager a plan of scope s goes to is running here and answered, and changes
// nothing: nil is yes. An error that matches ErrNotRunning is a plain no, and says what was seen.
// ErrAbsent is a system with no manager the package drives. A scope that is neither User nor System,
// or a nil run, is refused with ErrUsage. Any other error is an answer that could not be read, with
// the system's or the tool's own text, and is not a no. It needs neither root nor elevation for either
// scope, and a yes does not say that the caller may install there: a System plan is still root's or an
// elevated caller's alone.
//
// On Linux System asks whether systemd is this system's init, by the folder /run/systemd/system, and
// starts no program. User asks that first, then runs systemctl --user show -p Version. systemctl
// exits 1 for every manager it did not reach, whatever the cause, so the no is that exit with no
// socket of the user's manager (systemd/private) in XDG_RUNTIME_DIR or /run/user/<uid>. With a socket
// there it could not be read: so is a caller with no XDG_RUNTIME_DIR while its manager runs, and a
// manager that died and left its socket. The socket is looked for by this process's XDG_RUNTIME_DIR, so
// where run gives systemctl another folder, a manager there that refuses or died may get a plain no.
//
// On macOS User runs launchctl print-disabled gui/<uid>, and the no is launchd having no login
// session of the account. Root has no such session, and launchd answers it with another error, so for
// root User could not be read. System is nil with nothing asked, as launchd is the first process of
// every macOS. On Windows either scope asks the system's service manager whether the Task Scheduler
// service runs, and starts no program.
//
// Where the cause is known the error's text ends in what a person can do about it, as setting
// XDG_RUNTIME_DIR or logging in. The text is for that person, and is not to be parsed.
//
// It says nothing of WSL's settings: kernel.WSL says whether this is WSL.
func Check(ctx context.Context, s Scope, run Runner) error {
	return managerRuns(ctx, here(), s, run)
}

func managerRuns(ctx context.Context, h host, s Scope, run Runner) error {
	switch {
	case managerOf(h.goos) == ManagerNone:
		return errAbsent
	case s != User && s != System:
		return refuse("the scope is %d, which is neither User nor System", s)
	case run == nil:
		return refuse("the runner is nil, so no tool can be run")
	}
	switch h.goos {
	case "linux":
		return systemdRuns(ctx, h, s, run)
	case "darwin":
		if s == System {
			return nil // launchd is the first process: with none, nothing runs to ask
		}
		return sessionRuns(ctx, h, run)
	}
	switch on, err := h.scheduler(); {
	case err != nil:
		return fmt.Errorf("whether the Task Scheduler service runs could not be read: %w", err)
	case !on:
		return fmt.Errorf("%w: the Task Scheduler service (Schedule) is not running", errNotRunning)
	}
	return nil
}

// systemdRuns is Check on Linux.
func systemdRuns(ctx context.Context, h host, s Scope, run Runner) error {
	switch on, err := h.booted(); {
	case err != nil:
		return fmt.Errorf("whether systemd is this system's init could not be read: %w", err)
	case !on:
		return fmt.Errorf("%w: systemd is not this system's init (%s is no folder)", errNotRunning, systemd.Folder)
	case s == System:
		return nil
	}
	argv := []string{systemctl, "--user", "show", "-p", "Version"}
	out, code, err := ran(ctx, run, argv, 1) // a manager it did not reach, whatever the cause
	if err != nil {
		return err
	}
	if code == 0 {
		for line := range strings.Lines(string(out)) {
			if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Version="); ok && v != "" {
				return nil
			}
		}
		return fmt.Errorf("%s exited 0 and gave no Version: %s", strings.Join(argv, " "), bytes.TrimSpace(out))
	}
	said := fmt.Sprintf("%s exited 1: %s", strings.Join(argv, " "), bytes.TrimSpace(out))
	var unseen error
	for i, socket := range h.private {
		switch _, err := os.Lstat(socket); {
		case err == nil:
			remedy := ""
			if i == len(h.private)-1 { // the account's own, and none seen where XDG_RUNTIME_DIR says
				remedy = h.runtimeRemedy()
			}
			return fmt.Errorf("whether the user's systemd manager runs could not be read, as its socket %s is there: %s%s", socket, said, remedy)
		case !errors.Is(err, fs.ErrNotExist) && unseen == nil:
			unseen = err
		}
	}
	if unseen != nil {
		return fmt.Errorf("whether the user's systemd manager runs could not be read: %s; its socket: %w", said, unseen)
	}
	return fmt.Errorf("%w: the user's systemd manager did not answer and has no socket at %s: %s; it runs once the account of uid %d logs in, or with no login after loginctl enable-linger with that account's name",
		errNotRunning, strings.Join(h.private, " or "), said, h.uid)
}

// runtimeRemedy is what to do, for the end of an error, where the socket of the user's manager is in
// the account's own folder and systemctl was not sent there: XDG_RUNTIME_DIR is not set, or is another
// folder. It is "" where the variable is that folder, as the cause is not known then.
func (h host) runtimeRemedy() string {
	is := "not set"
	switch {
	case len(h.private) > 1:
		is = h.runtime
	case h.runtime != "":
		return ""
	}
	own := filepath.Dir(filepath.Dir(h.private[len(h.private)-1]))
	return fmt.Sprintf("; XDG_RUNTIME_DIR is %s in this process: set it to %s, where that socket is", is, own)
}

// noSession is what launchctl exits with for gui/<uid> of an account with no login session, saying
// "Could not find domain for user gui". It is launchctl's own number, which no document of Apple's
// gives: it was seen on macOS 27.2.1, for the uid of an account that is not logged in and for one no
// account has. For uid 0 the same call exits 125.
const noSession = 112

// rootsDomain is that exit for uid 0. For another account its cause is not known.
const rootsDomain = 125

// sessionRuns is Check of User on macOS: whether launchd has the account's login session.
func sessionRuns(ctx context.Context, h host, run Runner) error {
	domain := "gui/" + strconv.Itoa(h.uid)
	argv, also := []string{launchctl, "print-disabled", domain}, []int{noSession}
	if h.uid == 0 {
		also = append(also, rootsDomain)
	}
	out, code, err := ran(ctx, run, argv, also...)
	switch {
	case err != nil:
		return err
	case code == rootsDomain:
		return fmt.Errorf("%s exited %d: %s; root has no login session: run this as the account that is logged in, not as root", strings.Join(argv, " "), code, bytes.TrimSpace(out))
	case code != 0:
		return fmt.Errorf("%w: launchd has no login session %s: %s; it has one once that account logs in at this Mac's screen", errNotRunning, domain, bytes.TrimSpace(out))
	}
	return nil
}
