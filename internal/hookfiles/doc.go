// Package hookfiles holds go-proc's hooks folder to the one hook it has. task hooks arms a clone with
// hatch hook arm: it copies origin/main's hooks/ into the clone's git dir, with the hatch that
// origin/main's tools/hatch.mod and tools/hatch.sum pin beside them, and points core.hooksPath there,
// so git runs main's hooks, never a checked-out branch's. Arm copies the folder whole, so a hook added
// to hooks/ on main, a post-checkout, post-merge, post-rewrite or pre-commit among them, would run in
// every clone armed after it lands. So the tests list the folder as the checkout has it and want
// exactly pre-push, a regular file: any other entry, a dotfile, a folder or a link among them, is red,
// and so is a pre-push that is not a regular file or is gone. go test ./... runs them on CI, which
// keeps a pull request that adds a hook off main. They make no checkout safe in a clone that was never
// armed, or one whose core.hooksPath still names the tracked hooks/: there git runs the checked-out
// tree's hooks, and the same pull request can change or delete these tests and be green. So a
// branch's hooks/ diff, and its tools/hatch.mod and tools/hatch.sum, are read before it is checked
// out, merged or rebased.
//
// Not held here, and held by review: what pre-push itself runs, which is the armed hatch's leak and
// fmt, and tools/hatch.mod and tools/hatch.sum, which pick that hatch at the next arm; and a Taskfile
// whose hooks task arms from another ref or folder, which takes effect only when task hooks runs on
// that tree, and running task there runs that tree's code anyway. A file in hooks/ that the checkout
// has but git does not track, such as an editor's, is red here as well: arm reads the ref's commit, but
// a clone that runs the tracked folder would run it just the same.
//
// It has no code of its own; its tests read the module's tree.
package hookfiles
