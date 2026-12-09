package proc

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
)

// stopModes runs the helper modes of StopContext, and says whether mode is one:
//
//   - stop-ctx: makes StopContext's context, writes "up", and writes "ended" once the context
//     ends, then exits 0.
//   - stop-release: makes StopContext's context, calls its stop, writes "up", and holds.
//   - stop-ignored: ignores each of stopSignals, makes StopContext's context, and writes, for each
//     signal, a line of the signal and whether it is still ignored.
//
// Each line is ended by a newline.
func stopModes(mode string, args []string) (int, bool) {
	if len(args) != 0 {
		return 0, false
	}
	switch mode {
	case "stop-ctx":
		ctx, stop := StopContext(context.Background())
		defer stop()
		if code := wrote(fmt.Fprintln(os.Stdout, "up")); code != 0 {
			return code, true
		}
		<-ctx.Done()
		return wrote(fmt.Fprintln(os.Stdout, "ended")), true
	case "stop-release":
		_, stop := StopContext(context.Background())
		stop()
		if code := wrote(fmt.Fprintln(os.Stdout, "up")); code != 0 {
			return code, true
		}
		return then("hold"), true
	case "stop-ignored":
		signal.Ignore(stopSignals()...)
		_, stop := StopContext(context.Background())
		defer stop()
		var b strings.Builder
		for _, s := range stopSignals() {
			fmt.Fprintf(&b, "%v: %t\n", s, signal.Ignored(s))
		}
		return wrote(os.Stdout.WriteString(b.String())), true
	}
	return 0, false
}
