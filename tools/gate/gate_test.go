package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What it costs when this fails: a step given a word it does not know, or arguments it does not
// take, passes and checks nothing.
func TestRunRefusesAStepOrArgumentsItDoesNotKnow(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"nope"}, {"lint", "x"}, {"test-short"}, {"notice-check", "x"}, {"build", "x"}, {"lint-gate", "x"}, {"psx"}, {"no-c", "x"}, {"licenses", "x"}, {"namespace"}, {"namespace", "-nope", "./proc/"}, {"namespace", "-cached", "./proc/"}} {
		var out, errs bytes.Buffer
		if code := run(context.Background(), args, &out, &errs); code != 2 {
			t.Errorf("run(%q) exited %d, and want 2: %s%s", args, code, &out, &errs)
		}
	}
}

// failing is a stream whose every write fails, as a closed pipe's or a full disk's does.
type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errors.New("planted: the stream is closed") }

// What it costs when this fails: a step that held passes though a line it wrote, its verdict or its
// reason, was never written, so tools/gate's unchecked prints would let a lost line pass.
func TestALineTheGateCouldNotWriteTurnsItsExitRed(t *testing.T) {
	t.Parallel()
	all := map[string]step{
		"say": func(_ context.Context, _ []string, stdout, stderr io.Writer) error {
			fmt.Fprintln(stdout, "out")
			fmt.Fprintln(stderr, "err")
			return nil
		},
		"red":   func(context.Context, []string, io.Writer, io.Writer) error { return errRed },
		"usage": func(context.Context, []string, io.Writer, io.Writer) error { return errUsage },
	}
	for _, c := range []struct {
		name           string
		step           string
		stdout, stderr func(*bytes.Buffer) io.Writer
		want           int
		said           string
	}{
		{"both written", "say", buf, buf, 0, ""},
		{"stdout lost", "say", fail, buf, 1, "a line to stdout was not written"},
		{"stderr lost", "say", buf, fail, 1, ""},
		{"red stays red", "red", fail, fail, 1, ""},
		{"usage stays usage", "usage", fail, fail, 2, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var out, errs bytes.Buffer
			if code := runSteps(context.Background(), all, []string{c.step}, c.stdout(&out), c.stderr(&errs)); code != c.want {
				t.Errorf("runSteps exited %d, and want %d: %s%s", code, c.want, &out, &errs)
			}
			if !strings.Contains(errs.String(), c.said) {
				t.Errorf("stderr is %q, and want it to say %q", &errs, c.said)
			}
		})
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "stream"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if got := child(&kept{w: f}); got != io.Writer(f) {
		t.Errorf("child of a kept file is %T, and want the file itself", got)
	}
	var b bytes.Buffer
	if k := (&kept{w: &b}); child(k) != io.Writer(k) {
		t.Error("child of a kept buffer is not the kept writer")
	}
}

func buf(b *bytes.Buffer) io.Writer { return b }

func fail(*bytes.Buffer) io.Writer { return failing{} }

// What it costs when this fails: a test that skips passes task namespace, whatever its output says.
func TestSkippedNamesEveryTestThatSkipped(t *testing.T) {
	t.Parallel()
	json := strings.Join([]string{
		`{"Action":"output","Package":"p","Test":"TestSaid","Output":"    a_test.go:9: release tier: needs a namespace\n"}`,
		`{"Action":"skip","Package":"p","Test":"TestSaid"}`,
		`{"Action":"output","Package":"p","Test":"TestQuiet","Output":"    a_test.go:12: no tool\n"}`,
		`{"Action":"skip","Package":"p","Test":"TestQuiet"}`,
		`{"Action":"output","Package":"q","Test":"TestSaid","Output":"    q_test.go:3: other\n"}`,
		`{"Action":"skip","Package":"q","Test":"TestSaid"}`,
		`{"Action":"output","Package":"p","Test":"TestPass","Output":"    a_test.go:4: release tier: said, did not skip\n"}`,
		`{"Action":"pass","Package":"p","Test":"TestPass"}`,
		`{"Action":"skip","Package":"p"}`,
		``,
	}, "\n")
	evs, err := events(strings.NewReader(json))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := keys(skipped(evs)), []string{"p TestQuiet", "p TestSaid", "q TestSaid"}; !slices.Equal(got, want) {
		t.Errorf("all skips are %q, and want %q", got, want)
	}
	if _, err := events(strings.NewReader("{\"Action\":\"pass\"}\nnot json\n")); err == nil {
		t.Error("events read a line that is not an event, and want an error")
	}
}

func keys(ks []key) []string {
	var out []string
	for _, k := range ks {
		out = append(out, k.String())
	}
	return out
}

// What it costs when this fails: a package with C comes back under sandbox, or the step reads a list
// that is not the Linux build's, and passes.
func TestWithCNamesEachPackageWithACgoFileAndAListThatIsNotLinuxs(t *testing.T) {
	t.Parallel()
	const psx = "kernel.org/pub/linux/libs/security/libcap/psx psx.go psx_cgo.go"
	for _, c := range []struct {
		list string
		want []string
	}{
		{"errors\n" + linuxCalls + "\n", nil},
		{"errors\n" + psx + "\n" + linuxCalls + "\n", []string{psx}},
		{"net cgo_linux.go\n" + linuxCalls + "\n", []string{"net cgo_linux.go"}},
		{"errors\n", []string{"no " + linuxCalls + ", so the list is not the Linux build's"}},
		{"", []string{"no " + linuxCalls + ", so the list is not the Linux build's"}},
	} {
		if got := withC(c.list); !slices.Equal(got, c.want) {
			t.Errorf("withC(%q) is %q, and want %q", c.list, got, c.want)
		}
	}
}
