//go:build !windows || !arm64

package secondconsumer_test

// systemSet is what the system sets in every program's environment: nothing, here.
var systemSet []string //nolint:gochecknoglobals // a fixed list, as the system sets it
