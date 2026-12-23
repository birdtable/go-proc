//go:build !unix

package proc

// narrowUmask does nothing: there is no umask here.
func narrowUmask() {}
