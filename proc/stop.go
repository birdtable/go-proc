package proc

import (
	"context"
	"os"
	"os/signal"
)

// StopContext gives a copy of parent that ends when this process is asked to stop: on Unix by
// SIGINT (the terminal's Ctrl+C), SIGTERM or SIGHUP (its hangup); on Windows by os.Interrupt (Ctrl+C
// or Ctrl+Break) or syscall.SIGTERM, which Go raises for the console's close, logoff and shutdown
// events. It ends too when parent ends or stop is called. SIGQUIT is left out, so Ctrl+\ still
// gives Go's stack dump. A signal this process ignores when StopContext is called, as nohup ignores
// SIGHUP, is left out too and stays ignored. On Windows the tests show Ctrl+Break; the close,
// logoff and shutdown events, which CI cannot raise, are not shown.
//
// Until stop is called, a stop signal ends the context and nothing else. Call stop once the
// context has ended, as with signal.NotifyContext: stop gives each signal back its default, so a
// second Ctrl+C ends the process. A Foreground running meanwhile is given each signal as well,
// and passes it on to its tree, since Go hands a signal to every Notify.
func StopContext(parent context.Context) (ctx context.Context, stop context.CancelFunc) {
	sigs := heeded(stopSignals())
	if len(sigs) == 0 {
		// signal.NotifyContext with no signal is notified of every one, SIGQUIT and the ignored
		// among them.
		return context.WithCancel(parent)
	}
	return signal.NotifyContext(parent, sigs...)
}

// heeded is each signal of sigs that this process does not ignore now. It is read before any
// Notify, since a Notify ends the ignore.
func heeded(sigs []os.Signal) []os.Signal {
	var out []os.Signal
	for _, s := range sigs {
		if !signal.Ignored(s) {
			out = append(out, s)
		}
	}
	return out
}
