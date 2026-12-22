//go:build live

package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// systemPlan is a System plan for a made-up unit, in the first of SystemFolders, whose program runs
// as an identity its body names: on Linux and macOS /bin/sleep 600 as the account nobody, which the
// install does not start on macOS; on Windows a task with a boot trigger whose program, as SYSTEM,
// writes whoami into out. It skips the test, with the reason, where the caller is not root or
// elevated: the live job's System step runs it so, and counts a skip there as red.
func systemPlan(t *testing.T, out string) Plan {
	t.Helper()
	if !admin() {
		t.Skipf("the caller is not root or elevated, and a System unit is installed by one alone")
	}
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(b)
	folders, err := SystemFolders()
	if err != nil {
		t.Fatalf("the System folders: %v", err)
	}
	switch here().goos {
	case "linux":
		name := "app-" + id + ".service"
		return Plan{Name: name, Scope: System, Files: []File{{Path: filepath.Join(folders[1], name), Body: "[Service]\nUser=nobody\nExecStart=/bin/sleep 600\n\n[Install]\nWantedBy=multi-user.target\n"}}}
	case "darwin":
		p := launchdPlan("com.example.app."+id, folders[0], "/bin/sleep", "600", false)
		p.Scope = System
		p.Files[0].Body = strings.Replace(p.Files[0].Body, "</dict>", "<key>UserName</key><string>nobody</string>\n</dict>", 1)
		return p
	}
	return Plan{Name: "app-" + id, Scope: System, Files: []File{{UTF16: true, Body: `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<RegistrationInfo><SecurityDescriptor>` + systemTaskSD + `</SecurityDescriptor></RegistrationInfo>
<Triggers><BootTrigger><Enabled>true</Enabled></BootTrigger></Triggers>
<Principals><Principal id="Author"><UserId>S-1-5-18</UserId></Principal></Principals>
<Settings><Enabled>true</Enabled><ExecutionTimeLimit>PT15M</ExecutionTimeLimit></Settings>
<Actions Context="Author"><Exec><Command>cmd.exe</Command><Arguments>/c whoami &gt; ` + Quote("windows", out) + `</Arguments></Exec></Actions>
</Task>
`}}}
}

// TestAMadeUpSystemUnitRunsAsTheIdentityItsBodyNames: built with -tags live and run as root or
// elevated, a made-up System unit is not held before; installed, it is held and enabled; started,
// its program runs as the identity its body names (nobody on Linux and macOS, as ps lists its pid,
// and SYSTEM on Windows, as whoami writes); set not to start at boot, and to start at it again, it
// reads so, on Linux and macOS with the same pid after each; and removed, it is held no more, its program has ended
// and its file is gone. It is removed after the test whatever the test found.
//
// The pid is the system's own launcher first, as root, which takes the account and then becomes the
// unit's program, so ps gives the user and the program in one read, and the user is judged at the
// first read whose program is the unit's own: root there is red at once.
//
// What it costs when this fails: a unit meant for the computer is installed in a user's manager, or
// its program runs as root where its body named another account, or a removal leaves it running.
func TestAMadeUpSystemUnitRunsAsTheIdentityItsBodyNames(t *testing.T) {
	t.Parallel()
	out := filepath.Join(t.TempDir(), "who.txt")
	p, run := systemPlan(t, out), realTool()
	if st, err := Query(t.Context(), p, run); err != nil || st.Installed {
		t.Fatalf("before the install the tool answers %+v, %v; want nothing installed", st, err)
	}
	t.Cleanup(func() {
		if err := Remove(context.WithoutCancel(t.Context()), p, run); err != nil {
			t.Errorf("the made-up unit %s could not be removed after the test: %v", p.Name, err)
		}
	})
	if err := Install(t.Context(), p, run); err != nil {
		t.Fatalf("the install of %s: %v", p.Name, err)
	}
	if st, err := Query(t.Context(), p, run); err != nil || !st.Installed || !st.Enabled {
		t.Fatalf("after the install the tool answers %+v, %v; want installed and enabled", st, err)
	}
	if here().goos == "windows" {
		dacl, sids, user := taskDACL(t, run, p.Name)
		for _, sid := range sids {
			if sid != "S-1-5-32-544" && sid != "S-1-5-18" {
				t.Errorf("the installed task's DACL %s grants %s (the caller's user is %s), want the Administrators group and SYSTEM alone, so no user's token that is not elevated may run, end or delete the computer's task", dacl, sid, user)
			}
		}
		t.Logf("the installed task's DACL is %s, of %q; the caller's user is %s", dacl, sids, user)
	}
	if err := Start(t.Context(), p, run); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	pid, last := 0, "no pid"
	for {
		if here().goos == "windows" {
			if b, err := os.ReadFile(out); err == nil && len(bytes.TrimSpace(b)) > 0 {
				if who := strings.ToLower(string(bytes.TrimSpace(b))); who != `nt authority\system` {
					t.Errorf("the task's program ran as %q, want nt authority\\system", who)
				}
				break
			}
		} else if d, err := Detail(t.Context(), p, run); err != nil {
			t.Fatalf("Detail: %v", err)
		} else if d.Phase == PhaseRunning && d.PID > 0 {
			pid = d.PID
			b, code, err := run(t.Context(), []string{"ps", "-o", "user=", "-o", "ucomm=", "-p", strconv.Itoa(pid)})
			who := strings.Fields(string(b))
			if err != nil || code != 0 || len(who) < 2 {
				t.Errorf("ps -o user= -o ucomm= -p %d: %q, exit %d, %v; want a user and a program", pid, b, code, err)
				break
			}
			if who[1] == "sleep" {
				if who[0] != "nobody" {
					t.Errorf("the unit's program, sleep, runs as %q with pid %d, want nobody, the account its body names", who[0], pid)
				}
				break
			}
			last = fmt.Sprintf("pid %d, %q", pid, who)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the started unit %s did not run its own program in 30 seconds; last read: %s", p.Name, last)
		}
		<-tick.C
	}
	for _, c := range []struct {
		call    string
		do      func(context.Context, Plan, Runner) error
		enabled bool
	}{{"Disable", Disable, false}, {"Enable", Enable, true}} {
		if err := c.do(t.Context(), p, run); err != nil {
			t.Errorf("%s: %v", c.call, err)
		}
		if d, err := Detail(t.Context(), p, run); err != nil || !d.Installed || d.Enabled != c.enabled || d.PID != pid {
			t.Errorf("after %s Detail reads %+v, %v; want installed, enabled %t and the pid %d", c.call, d, err, c.enabled, pid)
		}
	}
	if err := Remove(t.Context(), p, run); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if st, err := Query(t.Context(), p, run); err != nil || st.Installed {
		t.Errorf("after Remove the tool answers %+v, %v; want nothing installed", st, err)
	}
	if pid > 0 && running(t, run, pid) {
		t.Errorf("after Remove the unit's program %d is still listed", pid)
	}
	if _, err := os.Stat(p.Files[0].Path); p.Files[0].Path != "" && !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unit's file is there after Remove: %v", err)
	}
}

// taskDACL is the DACL Task Scheduler holds for the task name in its root folder, as SDDL, the SID
// of each of its ACEs, and the caller's user SID, as PowerShell reads them through the Task
// Scheduler's COM objects. The SIDs are resolved, as SDDL names some by an alias (LA for the
// built-in Administrator account) that a match of the caller's SID would not find.
func taskDACL(t *testing.T, run Runner, name string) (dacl string, sids []string, user string) {
	t.Helper()
	b, code, err := run(t.Context(), []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`$s = New-Object -ComObject Schedule.Service; $s.Connect(); $d = $s.GetFolder('\').GetTask('` + name + `').GetSecurityDescriptor(4); $d; ((New-Object Security.AccessControl.RawSecurityDescriptor $d).DiscretionaryAcl | ForEach-Object { $_.SecurityIdentifier.Value }) -join ','; [Security.Principal.WindowsIdentity]::GetCurrent().User.Value`})
	f := strings.Fields(string(b))
	if err != nil || code != 0 || len(f) != 3 || !strings.HasPrefix(f[0], "D:") || !strings.HasPrefix(f[1], "S-1-") || !strings.HasPrefix(f[2], "S-1-5-") {
		t.Fatalf("the task %s's DACL, its SIDs and the caller's user: %q, exit %d, %v", name, b, code, err)
	}
	return f[0], strings.Split(f[1], ","), f[2]
}
