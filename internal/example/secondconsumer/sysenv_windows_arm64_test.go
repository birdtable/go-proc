package secondconsumer_test

// systemSet is what Windows on Arm64 sets in every program's environment, over any value the
// consumer gives: PROCESSOR_ARCHITECTURE, ARM64 for an Arm64 program.
var systemSet = []string{"PROCESSOR_ARCHITECTURE=ARM64"} //nolint:gochecknoglobals // a fixed list, as the system sets it
