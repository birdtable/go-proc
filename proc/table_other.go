//go:build !darwin && !linux && !windows

package proc

// tableHere is false: x/sys reads no process table of this system for StartOf and Table, as
// leader_other.go says, and Footprint gives no figure here (memoryReads).
const (
	tableHere     = false
	footprintHere = FootprintKind("")
)

// startOf reads nothing here: StartOf refuses first.
func startOf(int) (Born, error) { return Born{}, errNoTable }

// table reads nothing here: Table refuses first.
func table() (map[int]Proc, error) { return nil, errNoTable }

// tableNear reads nothing here: SelfAndChildren refuses first.
func tableNear(int) (map[int]Proc, error) { return nil, errNoTable }
