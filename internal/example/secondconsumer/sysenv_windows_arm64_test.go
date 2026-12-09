package secondconsumer_test

// systemSet is what Windows on Arm64 sets in the environment of every program of its own
// architecture, over any value the consumer gives: PROCESSOR_ARCHITECTURE=ARM64.
var systemSet = []string{"PROCESSOR_ARCHITECTURE=ARM64"} //nolint:gochecknoglobals // a fixed list, as the system sets it
