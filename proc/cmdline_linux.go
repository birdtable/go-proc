package proc

import (
	"errors"
	"strconv"
	"strings"
)

// cmdlines is Cmdlines: each process's cmdline below the proc mount procOwn checks, from one listing
// of it (pidsBelow). A cmdline that is refused, gone or empty, as a kernel thread's and a zombie's
// are, is left out.
func cmdlines() (list []Cmdline, err error) {
	r, err := procOwn(procFS{dir: procMount})
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, r.close()) }()
	pids, err := pidsBelow(r)
	if err != nil {
		return nil, err
	}
	list = make([]Cmdline, 0, len(pids))
	for _, pid := range pids {
		b, err := r.read(r.fd, strconv.Itoa(pid)+"/cmdline")
		if err != nil || len(b) == 0 {
			continue
		}
		list = append(list, Cmdline{Pid: pid, Argv: splitCmdline(string(b))})
	}
	return list, nil
}

// splitCmdline is the arguments of a cmdline that is not empty: each ended by a NUL, so the one NUL
// that ends the last is dropped, and an empty last argument, ended by its own, is kept.
func splitCmdline(b string) []string {
	return strings.Split(strings.TrimSuffix(b, "\x00"), "\x00")
}
