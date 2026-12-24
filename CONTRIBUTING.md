# Contributing

Thanks for helping. Issues and pull requests are both welcome.

## Issues

- **A bug:** say the go-proc version, the Go version, the system, and give the shortest program
  that shows it.
- **A feature:** say what you're trying to do, not only the API you'd like. A need can often be
  met another way.
- **A security problem:** please don't open an issue. See [SECURITY.md](SECURITY.md).

## Running the tests

You need Go (the version in `go.mod`). Every other tool is pinned in `tools/<tool>.mod` and built
by `go tool` on first use, so nothing is installed on your machine.

```sh
git clone https://github.com/birdtable/go-proc && cd go-proc
go tool -modfile=tools/task.mod task hooks      # arms the clone with main's git hooks
go tool -modfile=tools/task.mod task ci         # every check CI runs but the tests
go tool -modfile=tools/task.mod task test       # the whole suite, with the race detector
```

`go tool -modfile=tools/task.mod task` lists every task. What runs where:

- `pre-commit` runs on each commit: formatting, vet, lint and the fastest tests.
- `pre-push` runs on each push, in a few seconds, and builds, vets, lints and tests nothing: it is
  `hatch leak`, which checks what the push would publish, and `gofmt -l`, held to 10 seconds in all.
  leak refuses a change under `hooks/` other than to hatch's own shim (unless `HATCH_ALLOW_HOOKS=1`
  is set for that push), text the shared public-text patterns refuse, names from a private list, and
  secrets. The private list is a file named by `GRAGAS_NAMES_FILE`, and with that unset the push is
  refused, so a push from outside the maintainers' machines goes without `task hooks`, and CI holds
  the pull request. `hooks/pre-push` is hatch's shim, byte for byte, and a test holds it so: it runs
  the hatch that the checkout's `tools/hatch.mod` pins, so what a push checks changes by moving the
  pin. It refuses a pin that differs from `main`'s, unless it is an upgrade to a newer release that
  the public checksum database vouches for.
- CI runs for every pull request: `task test`, the whole suite with the race detector, on Linux,
  macOS and Windows; and on Linux, for linux, darwin and windows by `GOOS`, govulncheck and
  `task ci`, every other check: the build and lint for every system, the layer rows, `task api`,
  which holds the exported names to `api/`, `task size`, `task notice-check`, which holds `NOTICE`
  to the modules of the build, the secret scan, the module, licence and changelog checks, and the
  Taskfile's and the workflows' own checks. The tests are the one job on a Mac. A pull request
  lands with every job green.
- `release` runs `task ci`, `task test` and govulncheck on one machine, before a tag.

On Linux `task ci` and the release tier also run `proc`'s tests in a user and pid namespace of their own
(`task namespace`). That needs `unshare` (from util-linux), `tini`, and a kernel that lets your
user make a user namespace.

## Pull requests

- Keep a pull request to one change, and say in its description what it changes and why.
- Run `task ci` and `task test` before you open a pull request, or let CI run them: CI's checks
  are the ones a pull request lands on.
- `task hooks` is `hatch hook arm`: it copies `main`'s `hooks/` into the clone's git dir and points
  git there, so no branch's own hooks run in that clone. Nothing tells you when the copy is behind, so
  run `task hooks` again after `main`'s `hooks/` or `tools/hatch.mod` changes. A clone that runs the
  tracked `hooks/` instead runs the checked-out tree's: there, read a branch's `hooks/` and
  `tools/hatch.*` diff before you check it out, or read it on GitHub.
- A change a user would notice gets a changelog entry: `go tool -modfile=tools/changie.mod changie new`.
- A new exported name needs a doc comment and a test, and a refusal needs a test that it refuses.
- Every exported default must be safe, documented and overridable: a value only a caller can know
  comes from the caller.
- Write commit messages as a short summary line, then a blank line and the why.

By contributing, you agree that your contribution is licensed under the
[Apache License 2.0](LICENSE).
