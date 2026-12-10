// Package workflows holds CI's workflows to what they skip and what they pass. A pull request's run
// skips every job but scope when the pull request changes only the changelog (CHANGELOG.md and
// .changes/); its verdict passes that skip (birdtable/ci's verdict
// action, by test.yml's may-skip). The live rows run on every code change: their extra-check
// entry is paths ["**"], wider than the service/, sandbox/, keep/ and awake/ gate the old job had. So scope's diff step decides which jobs prove a change, and a path
// it does not print is a change no job tests. The verdict is the check main's rules require, and the
// release tier takes a green run at a commit's tree as the suite's proof for the tag.
//
// On Linux and macOS the tests take a step's script from .github/workflows as it is, and run it as
// Actions runs a bash step:
//   - scope's diff step, in a git repository made for each row, against a commit that makes that
//     row's change: a change to the changelog alone skips the jobs, and a code file renamed into
//     .changes/, or a file of service/ renamed out of it, runs them, as git's rename detection
//     would otherwise print only the new name; so do a list of names past what a pipe holds and a
//     name git would quote.
//   - the release tier's on-main step: a commit off main is refused.
//
// go test ./... runs them on CI.
//
// Not held here, and held by review: what the jobs do when they run.
//
// It has no code of its own; its tests read the module's tree and run its workflows' steps.
package workflows
