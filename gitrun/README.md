# gitrun

git run at a path you give, with every verb held to the same rules.

[![Go Reference](https://pkg.go.dev/badge/github.com/birdtable/go-proc/gitrun.svg)](https://pkg.go.dev/github.com/birdtable/go-proc/gitrun)

A program that runs git on a repository it does not own has to stop git from reading replace refs,
the commit-graph, hooks, a file system monitor, the person's `.netrc`, a lazy fetch from a
promisor remote, a man viewer, an editor, a signature program, an alternate-refs command or auto
maintenance the repository names, and a bare
repository found in a folder, and from waiting on a lock or printing without end. `gitrun` does that once, for
every verb: a `Verb` is fixed words and typed slots, a value of yours enters the argv only as a
`Value` of the slot's `Kind`, and each run goes through [`proc`](../proc) in a tree of its own,
with a deadline and a cap. It builds on [`gitenv`](../gitenv) for the environment.

```
go get github.com/birdtable/go-proc/gitrun
```

```go
g, err := gitrun.New("/usr/bin/git")
if err != nil {
	return err
}
rev, err := gitrun.Rev().Value("main")
if err != nil {
	return err
}
verb := gitrun.Verb{
	Name: "rev-parse",
	Args: []gitrun.Arg{gitrun.Word("rev-parse"), gitrun.Word("--verify"), gitrun.Slot(gitrun.Rev())},
	Max:  4096,
}
out, err := g.Run(ctx, repo, verb, gitrun.Input{}, rev)
```

## What's inside

- `New(path, opts...)`: a `Git` at one path, with `WithCheck`, `WithHome`, `WithDeadline` and
  `WithOnRun`.
- `Verb`, `Word`, `Slot` and `Joined`: what one run does, and the rules `Run` refuses a verb by.
  A `Bare` verb is you saying the folder is a bare repository, which git then reads as one under
  `safe.bareRepository=explicit`.
- `Rev`, `OID`, `Path`, `TagName` and `NewKind`: the kinds of a slot, and the `Value` each makes.
- `Run(ctx, dir, verb, in, vals...)`: one run, refused before it starts when anything breaks a rule.
- `Ready(ctx, root)`: whether this git reads objects in `root` without a lazy fetch, as `NotReady`
  with a `Fix` when it does not.
- `Entry`, `Tag`, `Message` and `Identity`: what the readers answer for a tree or the index, a
  tag, a commit's message and the person's identity, each read only as git prints it, and
  `ErrHidden` for a message that cannot be read whole.
- `Resolve`, `Base`, `Commits`, `Messages`, `Entries`, `Files`, `Blob`, `Blobs`, `Tags`, `Who`,
  `Merging` and `WorkObjects`: a repository read through gitrun's own verbs, each answering all it
  read or an error and nothing, with `Missing`, `NoBase` and `NotReady` for what it cannot answer.

## Know the limits

A verb of yours runs only git's own commands from a fixed list. Without `Writes` it runs only
those that write nothing and run no hook, a closed list of reads; every other needs `Writes`,
which points `core.hooksPath` at an empty folder of yours and turns off every hook event, so no
hook in the repository's hooks folder runs. git 2.54 and later also run a hook a configuration
names, and no setting takes one back, so there a `Writes` verb first reads the configuration as
its run would, and one that names any `hook.<name>.command` or `hook.<name>.event` is
`NotReady`, `HookConfig`, and starts nothing. `WorkObjects`, which fires no hook, runs without it.
`Run` refuses an option that moves the repository, `--help` and its kin, and a `-c` on any key off
a short list, which takes none of the keys gitrun pins, `gc.auto` and `maintenance.auto` among them.
cat-file's `--textconv` and tag's `--trailer`, which run a program the repository names, are
refused with `Writes` or without. No run reaches a remote but one with `Writes` that names its transports. A `Writes`
verb still runs the clean and smudge filters the repository's attributes name where git runs them
(ls-files -m, update-index, read-tree -u), and a verb with `Transports` the transport's program;
read a repository you do not own through a clone you made. `WorkObjects` hashes a file of the
work tree as its bytes are, with no filter, so it answers what `git add` would store only where no
filter applies.
[docs/gitrun.md](../docs/gitrun.md) has the rules, the bands of git versions and every refusal
with its test.

## Systems

Linux, macOS and Windows, wherever `proc` runs a program.

## Reference

Every exported name is documented at
[pkg.go.dev/github.com/birdtable/go-proc/gitrun](https://pkg.go.dev/github.com/birdtable/go-proc/gitrun).
