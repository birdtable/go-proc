package memory

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/prometheus/procfs"
)

// procDir is the folder Read reads. It is fixed: no variable of the caller's environment, HOST_PROC
// among them, moves the read to another folder.
const procDir = "/proc"

// read reads procDir. Reclaimable is left unread, with errNoReclaimable's line.
func read() (Reading, error) {
	fs, err := procfs.NewFS(procDir)
	if err != nil {
		return Reading{}, err
	}
	r, err := fromProc(fs)
	if err != nil {
		return Reading{}, err
	}
	r.unread("Reclaimable", errNoReclaimable)
	return r, nil
}

// fromProc reads the meminfo, pressure/memory and stat files of fs: a meminfo that cannot be read
// or parsed, or holds no MemTotal, is an error, and any other figure fs does not give is left unset
// with a line in Unread.
func fromProc(fs procfs.FS) (Reading, error) {
	mi, err := fs.Meminfo()
	if err != nil {
		return Reading{}, err
	}
	if mi.MemTotalBytes == nil || *mi.MemTotalBytes == 0 {
		return Reading{}, errors.New("meminfo gives no MemTotal")
	}
	r := Reading{Total: *mi.MemTotalBytes}
	if mi.MemAvailableBytes == nil {
		r.unread("Available", errors.New("meminfo has no MemAvailable line"))
	} else {
		v := *mi.MemAvailableBytes
		r.Available = &v
	}
	r.inUseFromAvailable()
	switch total, free := mi.SwapTotalBytes, mi.SwapFreeBytes; {
	case total == nil || free == nil:
		r.unread("SwapUsed", errors.New("meminfo has no SwapTotal line or no SwapFree line"))
	case *free > *total:
		r.unread("SwapUsed", fmt.Errorf("meminfo gives a SwapFree of %d bytes above its SwapTotal of %d", *free, *total))
	default:
		v := *total - *free
		r.SwapUsed = &v
	}
	if p, err := pressure(fs); err != nil {
		r.unread("Pressure", err)
	} else {
		r.Pressure = p
	}
	if b, err := boot(fs); err != nil {
		r.unread("Boot", err)
	} else {
		r.Boot = b
	}
	return r, nil
}

// pressure is the some and full avg10 figures of fs's pressure/memory. A file with either line
// missing, or a figure that is not a percentage, is an error.
func pressure(fs procfs.FS) (Pressure, error) {
	st, err := fs.PSIStatsForResource("memory")
	if err != nil {
		return Pressure{}, err
	}
	if st.Some == nil || st.Full == nil {
		return Pressure{}, errors.New("pressure/memory has no some line or no full line")
	}
	for _, v := range []float64{st.Some.Avg10, st.Full.Avg10} {
		if math.IsNaN(v) || v < 0 || v > 100 {
			return Pressure{}, fmt.Errorf("pressure/memory gives an avg10 of %v", v)
		}
	}
	return Pressure{Known: true, Some10: st.Some.Avg10, Full10: st.Full.Avg10}, nil
}

// boot is the btime of fs's stat, the boot time in seconds since the epoch. A stat with no btime
// line, or one of 0, is an error.
func boot(fs procfs.FS) (time.Time, error) {
	st, err := fs.Stat()
	if err != nil {
		return time.Time{}, err
	}
	if st.BootTime == 0 || st.BootTime > math.MaxInt64 {
		return time.Time{}, fmt.Errorf("stat gives a btime of %d", st.BootTime)
	}
	return time.Unix(int64(st.BootTime), 0), nil
}
