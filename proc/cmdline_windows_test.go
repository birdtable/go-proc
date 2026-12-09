package proc

import (
	"testing"
	"unicode/utf16"
	"unsafe"
)

// block is a fake ProcessCommandLineInformation block in a buffer of pointers, as lineOf allocates
// one: a UNICODE_STRING of length and max, its Buffer at buffer words past the block's start, then
// text in UTF-16 from the word after the header; and the byte count Windows would say it wrote.
func block(length, max uint16, buffer int, text string) ([]uintptr, uint32) {
	const word = unsafe.Sizeof(uintptr(0))
	head := 2 * word
	buf := make([]uintptr, 2+(2*len(text)+int(word)-1)/int(word)+1)
	buf[0] = uintptr(length) | uintptr(max)<<16
	buf[1] = uintptr(unsafe.Pointer(&buf[0])) + uintptr(buffer)*word                              //nolint:gosec // G103: a fake block's Buffer is an address within it, as Windows writes one
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[2])), len(text)), utf16.Encode([]rune(text))) //nolint:gosec // G103: the text is written within buf, past its header
	return buf, uint32(head) + uint32(max)
}

// TestCmdlineBlockWhoseLengthsDoNotHoldIsLeftOut: unicodeIn gives a fake block whose UNICODE_STRING
// lies within what was written, and String reads its text; a block whose Length is past its
// MaximumLength, either is odd, whose Buffer is not just after it, whose MaximumLength is past the
// bytes written, or whose bytes written are short of its header or past the buffer, is left out, with
// no panic.
//
// What it costs when this fails: a block Windows or a hook gave askew has String slice past it, a
// panic in Cmdlines, or a read of memory past the buffer taken as a command line.
func TestCmdlineBlockWhoseLengthsDoNotHoldIsLeftOut(t *testing.T) {
	t.Parallel()
	const word = int(unsafe.Sizeof(uintptr(0)))
	buf, n := block(8, 10, 2, "a bc")
	if u, ok := unicodeIn(buf, n); !ok || u.String() != "a bc" {
		t.Fatalf("unicodeIn of a block that holds: %t; want true, %q", ok, "a bc")
	}
	for _, c := range []struct {
		name   string
		length uint16
		max    uint16
		buffer int
		n      func(uint32, int) uint32
	}{
		{"Length past MaximumLength", 12, 10, 2, nil},
		{"Length past MaximumLength by all of it", 0xfffe, 2, 2, nil},
		{"odd Length", 7, 10, 2, nil},
		{"odd MaximumLength", 8, 9, 2, nil},
		{"Buffer at the header", 8, 10, 0, nil},
		{"Buffer a word past the text's start", 8, 10, 3, nil},
		{"MaximumLength past the bytes written", 8, 10, 2, func(n uint32, _ int) uint32 { return n - 2 }},
		{"bytes written short of the header", 0, 0, 2, func(_ uint32, _ int) uint32 { return 2 }},
		{"bytes written past the buffer", 8, 10, 2, func(_ uint32, words int) uint32 { return uint32(words*word) + 2 }},
	} {
		buf, n := block(c.length, c.max, c.buffer, "a bc")
		if c.n != nil {
			n = c.n(n, len(buf))
		}
		if _, ok := unicodeIn(buf, n); ok {
			t.Errorf("unicodeIn of a block with %s (Length %d, MaximumLength %d, %d bytes written): true; want it left out", c.name, c.length, c.max, n)
		}
	}
	if _, ok := unicodeIn(nil, 16); ok {
		t.Errorf("unicodeIn of no buffer: true; want false")
	}
}
