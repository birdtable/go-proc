package secondconsumer_test

import (
	"context"
	"fmt"
	"time"

	"github.com/birdtable/go-proc/proc"
	"github.com/birdtable/go-proc/service"
)

// Install a program as the user's service on Linux, macOS or Windows, ask the system about it,
// and remove it, with proc running the system's tool. The README's service quick start is this
// body; it is compiled, not run, as it would install a service on the machine that runs it.
func Example_service() {
	ctx := context.Background()
	tools := map[string]string{"systemctl": "/usr/bin/systemctl", "launchctl": "/bin/launchctl",
		"schtasks": `C:\Windows\System32\schtasks.exe`} // proc looks nothing up in PATH
	run := func(ctx context.Context, argv []string) ([]byte, int, error) { // a service.Runner
		res, err := proc.Run(ctx, proc.Cmd{Path: tools[argv[0]], Args: argv[1:], Timeout: time.Minute,
			MaxOutput: 1 << 20, Env: proc.Bare("XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS")})
		if err != nil {
			return res.Stdout, res.Code, fmt.Errorf("%s: %w", argv[0], err)
		}
		return res.Stdout, res.Code, nil
	}

	p, err := service.Description{
		Name:    "app",
		Argv:    []string{"/usr/local/bin/app", "serve"},
		Restart: service.RestartOnFailure, // on Windows, only when it could not be started
	}.Plan() // a systemd unit, a launchd plist or a scheduled task: this system's
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := service.Install(ctx, p, run); err != nil {
		fmt.Println(err)
		return
	}
	st, err := service.Query(ctx, p, run)
	fmt.Println(st.Installed, st.Enabled, err)
	fmt.Println(service.Remove(ctx, p, run))
}
