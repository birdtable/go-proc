package memory

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"time"

	"golang.org/x/sys/unix"
)

// read reads the sysctls by the system call, as sysctl(8) does, with no program run. A hw.memsize
// that cannot be read, or is 0, is an error.
func read() (Reading, error) {
	total, err := sysctlUint("hw.memsize")
	if err != nil {
		return Reading{}, err
	}
	if total == 0 {
		return Reading{}, errors.New("sysctl hw.memsize gives 0")
	}
	r := Reading{Total: total}
	if v, err := available(); err != nil {
		r.unread("Available", err)
	} else {
		r.Available = &v
	}
	if v, err := swapUsed(); err != nil {
		r.unread("SwapUsed", err)
	} else {
		r.SwapUsed = &v
	}
	if v, err := sysctlUint("kern.memorystatus_vm_pressure_level"); err != nil {
		r.unread("Pressure", err)
	} else if v > math.MaxInt32 {
		r.unread("Pressure", fmt.Errorf("sysctl kern.memorystatus_vm_pressure_level gives %#x", v))
	} else {
		r.Pressure = Pressure{Known: true, Level: int(v)}
	}
	if b, err := unix.SysctlRaw("kern.boottime"); err != nil {
		r.unread("Boot", fmt.Errorf("sysctl kern.boottime: %w", err))
	} else if t, err := decodeBoot(b); err != nil {
		r.unread("Boot", err)
	} else {
		r.Boot = t
	}
	return r, nil
}

// pageCounts is how many page counts make up Available.
const pageCounts = 4

// available is the pages a program can take without the machine swapping, as vm_stat names
// them, free, speculative, purgeable and file-backed, added up and multiplied by hw.pagesize.
func available() (uint64, error) {
	size, err := sysctlUint("hw.pagesize")
	if err != nil {
		return 0, err
	}
	var counts [pageCounts]uint64
	for i, name := range [pageCounts]string{"vm.page_free_count", "vm.page_speculative_count", "vm.page_purgeable_count", "vm.page_pageable_external_count"} {
		if counts[i], err = sysctlUint(name); err != nil {
			return 0, err
		}
	}
	return availableBytes(counts, size)
}

// availableBytes is the sum of the page counts times the page size, refused where it overflows.
func availableBytes(counts [pageCounts]uint64, size uint64) (uint64, error) {
	var pages, carry uint64
	for _, c := range counts {
		pages, carry = bits.Add64(pages, c, 0)
		if carry != 0 {
			return 0, fmt.Errorf("the page counts %v overflow", counts)
		}
	}
	hi, b := bits.Mul64(pages, size)
	if hi != 0 {
		return 0, fmt.Errorf("%d pages of %d bytes overflow", pages, size)
	}
	return b, nil
}

// swapUsed is vm.swapusage's used.
func swapUsed() (uint64, error) {
	b, err := unix.SysctlRaw("vm.swapusage")
	if err != nil {
		return 0, fmt.Errorf("sysctl vm.swapusage: %w", err)
	}
	return decodeSwap(b)
}

// sysctlUint reads the sysctl name, an unsigned integer of four or eight bytes as the kernel
// gives it: vm.page_purgeable_count and hw.pagesize are eight bytes, the other page counts four.
func sysctlUint(name string) (uint64, error) {
	b, err := unix.SysctlRaw(name)
	if err != nil {
		return 0, fmt.Errorf("sysctl %s: %w", name, err)
	}
	return decodeUint(name, b)
}

// decodeUint reads b, a native-endian unsigned integer of four or eight bytes; any other length is
// refused.
func decodeUint(name string, b []byte) (uint64, error) {
	switch len(b) {
	case 4:
		return uint64(binary.NativeEndian.Uint32(b)), nil
	case 8:
		return binary.NativeEndian.Uint64(b), nil
	}
	return 0, fmt.Errorf("sysctl %s gives %d bytes, not the 4 or 8 of an integer", name, len(b))
}

// xswUsageSize is the size of the kernel's struct xsw_usage: the uint64 total, avail and used, a
// uint32 page size and a boolean_t of whether swap is encrypted.
const xswUsageSize = 32

// decodeSwap reads a struct xsw_usage's used, at offset 16. A used above the total, at offset 0, is
// refused.
func decodeSwap(b []byte) (uint64, error) {
	if len(b) != xswUsageSize {
		return 0, fmt.Errorf("vm.swapusage gives %d bytes, not the %d of struct xsw_usage", len(b), xswUsageSize)
	}
	total, used := binary.NativeEndian.Uint64(b[0:]), binary.NativeEndian.Uint64(b[16:])
	if used > total {
		return 0, fmt.Errorf("vm.swapusage gives a used of %d bytes above its total of %d", used, total)
	}
	return used, nil
}

// timevalSize is the size of the kernel's struct timeval on the 64-bit systems macOS runs on: an
// int64 tv_sec, an int32 tv_usec and four bytes of padding.
const timevalSize = 16

// decodeBoot reads kern.boottime's struct timeval. A second count not above zero, or microseconds
// outside a second, are refused.
func decodeBoot(b []byte) (time.Time, error) {
	if len(b) != timevalSize {
		return time.Time{}, fmt.Errorf("kern.boottime gives %d bytes, not the %d of struct timeval", len(b), timevalSize)
	}
	// Read unsigned, a negative tv_sec or tv_usec is above math.MaxInt64 or 1e6, and refused.
	sec, usec := binary.NativeEndian.Uint64(b[0:]), binary.NativeEndian.Uint32(b[8:])
	if sec == 0 || sec > math.MaxInt64 || usec >= 1e6 {
		return time.Time{}, fmt.Errorf("kern.boottime gives { sec = %#x, usec = %#x }", sec, usec)
	}
	return time.Unix(int64(sec), int64(usec)*1e3), nil
}
