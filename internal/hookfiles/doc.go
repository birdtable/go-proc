// Package hookfiles holds go-proc's hooks folder to the one hook it has. task hooks points a clone's
// core.hooksPath at the tracked hooks/, and git then runs each hook it finds there from the tree that
// is checked out, not from the clone's own .git/hooks. A branch that adds hooks/post-checkout,
// post-merge, post-rewrite or pre-commit would run its code in the clone of whoever checks it out,
// merges it or rebases it. So the tests list the folder as the checkout has it and want exactly
// pre-push, a regular file: any other entry, a dotfile, a folder or a link among them, is red, and so
// is a pre-push that is not a regular file or is gone. go test ./... runs them on CI, so a pull
// request that adds a hook is red there before anyone checks it out.
//
// Not held here, and held by review: what pre-push itself runs, which is the Taskfile of the tree
// it is pushed from; and a Taskfile whose hooks task points core.hooksPath at another folder, which
// takes effect only when task hooks runs on that tree, and running task there runs that tree's code
// anyway. A file in hooks/ that the checkout has but git does not track, such as an editor's, is red
// here as well: git would run it just the same.
//
// It has no code of its own; its tests read the module's tree.
package hookfiles
