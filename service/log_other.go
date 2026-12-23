//go:build !unix

package service

// makeLog refuses every log but none: a Plan with Log is taken on Linux and macOS alone.
func makeLog(path string) error {
	if path == "" {
		return nil
	}
	return refuse("the log %s is made on Linux and macOS alone", path)
}

func logFree(path string) error { return makeLog(path) }
