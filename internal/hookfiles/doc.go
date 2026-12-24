// Package hookfiles holds go-proc's hooks folder to the one hook it has, which is hatch's shim byte for
// byte, and to pre-push-tier, a file no hook runs any more, until it is deleted.
// task hooks arms a clone with hatch hook arm: it copies origin/main's hooks/ into the clone's git dir
// and points core.hooksPath there, so git runs main's hooks, never a checked-out branch's. Arm copies the
// folder whole, so a hook added to hooks/ on main, a post-checkout, post-merge, post-rewrite or pre-commit
// among them, would run in every clone armed after it lands. So the tests list the folder as the
// checkout has it and want exactly pre-push and pre-push-tier, regular files: any other entry, a
// dotfile, a folder or a link among them, is red, and so is either of the two that is not a regular
// file or is gone.
//
// pre-push is what hatch hook shim prints, held by its SHA-256. It runs the hatch that the checkout's own
// tools/hatch.mod pins, and refuses a pin that is not origin/main's unless it is an upgrade the public
// checksum database vouches for. So what a push checks changes by moving the pin, and the file changes
// only when hatch's shim does, with the sum here. How the shim behaves is hatch's to test.
//
// go test ./... runs the tests on CI, which keeps a pull request that adds a hook, or changes the shim,
// off main. They make no checkout safe in a clone that was never armed, or one whose core.hooksPath still
// names the tracked hooks/: there git runs the checked-out tree's hooks, and the same pull request can
// change or delete these tests and be green. So a branch's hooks/ diff, and its tools/hatch.mod and
// tools/hatch.sum, are read before it is checked out, merged or rebased.
//
// Not held here, and held by review: what the pinned hatch checks at a push, and tools/hatch.mod and
// tools/hatch.sum, which pick that hatch; and a Taskfile whose hooks task arms from another ref or
// folder, which takes effect only when task hooks runs on that tree, and running task there runs that
// tree's code anyway. A file in hooks/ that the checkout has but git does not track, such as an editor's,
// is red here as well: arm reads the ref's commit, but a clone that runs the tracked folder would run it
// just the same.
//
// It has no code of its own; its tests read the module's tree.
package hookfiles
