// Command activated is the program of service's live socket rows: it takes the socket the system
// passed it under the name its one argument gives, by go-socket's listen.Activated, as a caller's
// program does, and answers each connection with that name and a line end until it is ended. A
// socket it was not passed ends it with exit 1 and the reason on its standard error.
//
// It is a module of its own, as tools/gate is, so that go-socket and what it requires stay out of
// go-proc's go.mod; the live rows build it with testkit.Build.
package main

import (
	"fmt"
	"os"

	"github.com/birdtable/go-socket/listen"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "activated takes one argument, the name the socket is passed under")
		os.Exit(2)
	}
	name := os.Args[1]
	ls, err := listen.Activated(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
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
	}
}
