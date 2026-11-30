package load

import "testing"

// TestCountCPUsReadsTheKernelsList: countCPUs counts the numbers and ranges of a kernel CPU list,
// and refuses an empty list, a part that is neither, a range that runs backwards, and a count past
// maxCPUs.
//
// What it costs when this fails: a machine whose CPUs online have a gap, as one with a CPU taken
// offline has, reads as fewer or more than it holds, or a list the kernel writes another way
// reads as a count.
func TestCountCPUsReadsTheKernelsList(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		list string
		want int
		ok   bool
	}{
		{"0\n", 1, true},
		{"0-3\n", 4, true},
		{"0-3,5,7-8\n", 7, true},
		{"0-65535\n", 65536, true},
		{"0-15", 16, true},
		{"", 0, false},
		{"\n", 0, false},
		{"0-3,\n", 0, false},
		{"3-0\n", 0, false},
		{"0-\n", 0, false},
		{"a\n", 0, false},
		{" 0-3\n", 0, false},
		{"0-3\n\n", 0, false},
		{"0-65536\n", 0, false},
		{"0-65535,0\n", 0, false},
	} {
		got, err := countCPUs(tc.list)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("countCPUs(%q) = %d, %v; want %d, ok %v", tc.list, got, err, tc.want, tc.ok)
		}
	}
}
