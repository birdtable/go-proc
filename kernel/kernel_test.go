package kernel

import (
	"strings"
	"testing"
)

// TestWSLIsAKernelMicrosoftBuilt: a kernel is WSL's when "microsoft" appears, in any case, in its
// release or its version, as Microsoft builds every WSL kernel: WSL1's 4.4.0-19041-Microsoft and
// WSL2's -microsoft-standard-WSL2 release are, and so is a version that names Microsoft in mixed
// case; a distribution's own kernel is not, nor is a kernel the system gave no name.
//
// What it costs when this fails: a caller takes a Linux machine for WSL, or WSL for Linux, and
// reaches for a Windows path that is not there or misses the one that is.
func TestWSLIsAKernelMicrosoftBuilt(t *testing.T) {
	t.Parallel()
	rows := []struct {
		claim string
		k     Kernel
		want  bool
	}{
		{"WSL1", Kernel{Release: "4.4.0-19041-Microsoft", Version: "#1237-Microsoft Sat Sep 11 14:32:00 PST 2021"}, true},
		{"WSL2", Kernel{Release: "5.15.167.4-microsoft-standard-WSL2", Version: "#1 SMP Tue Nov 5 00:21:55 UTC 2024"}, true},
		{"a mixed-case Microsoft in the version alone", Kernel{Release: "6.6.36.6", Version: "#1 SMP MicroSoft Corp Build"}, true},
		{"a distribution's own kernel", Kernel{Release: "6.8.0-49-generic", Version: "#49-Ubuntu SMP PREEMPT_DYNAMIC Mon Nov  4 02:06:24 UTC 2024"}, false},
		{"macOS's kernel", Kernel{Release: "24.1.0", Version: "Darwin Kernel Version 24.1.0: Thu Oct 10 21:02:45 PDT 2024; root:xnu-11215.41.3~2/RELEASE_ARM64_T6041"}, false},
		{"a kernel with no name", Kernel{}, false},
	}
	for _, r := range rows {
		if got := microsoft(r.k); got != r.want {
			t.Errorf("%s: %+v is WSL's: %v, want %v", r.claim, r.k, got, r.want)
		}
	}
	if len(rows) < 6 {
		t.Fatalf("ran %d rows", len(rows))
	}
}

// TestReadNamesARelease: Read gives a non-empty release on every system it reads, with no NUL and
// no space at either end, and a version with none either.
//
// What it costs when this fails: a caller compares an empty release, or one padded with the NULs of
// the kernel's fixed-size field, and every check of the version is false.
func TestReadNamesARelease(t *testing.T) {
	t.Parallel()
	k, err := Read()
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if k.Release == "" {
		t.Errorf("Read's release is empty: %+v", k)
	}
	for _, s := range []string{k.Release, k.Version} {
		if strings.ContainsRune(s, 0) || strings.TrimSpace(s) != s {
			t.Errorf("Read gave %q, with a NUL or a space at an end", s)
		}
	}
}
