// Command activated is the program of service's live socket rows: it takes the socket the system
// passed it under the name its first argument gives, by go-socket's listen.Activated, as a caller's
// program does, and answers each connection with that name and a line end until it is ended. A
// socket it was not passed ends it with exit 1 and the reason on its standard error.
//
// A second argument has it do otherwise: once answers one connection and exits 0, hold runs until it is
// ended and takes no connection, and quit exits 3 at once and takes none. In each it first writes the
// line started to its standard error, so its log counts how often it ran.
//
// It is a module of its own, as tools/gate is, so that go-socket and what it requires stay out of
// go-proc's go.mod; the live rows build it with testkit.Build.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/birdtable/go-socket/listen"
)

func main() {
	mode := ""
	switch len(os.Args) {
	case 2:
	case 3:
		mode = os.Args[2]
	default:
		fmt.Fprintln(os.Stderr, "activated takes the name the socket is passed under, and then once, hold, quit or nothing")
		os.Exit(2)
	}
	fmt.Fprintln(os.Stderr, "started")
	name := os.Args[1]
	ls, err := listen.Activated(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	switch mode {
	case "quit":
		os.Exit(3)
	case "hold":
		for {
			time.Sleep(time.Hour)
		}
	}
	for {
		c, err := ls[0].Accept()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_, err = fmt.Fprintln(c, name)
		if cerr := c.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		if mode == "once" {
			return
		}
	}
}
