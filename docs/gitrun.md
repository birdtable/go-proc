# gitrun: the rules every verb is held to, and what each refuses

The reference for [`gitrun`](../gitrun). The package doc on
[pkg.go.dev](https://pkg.go.dev/github.com/birdtable/go-proc/gitrun) has the API.

## One set of rules

Every verb is held to the same rules: a caller's Verb, and gitrun's own (the version read and the
promisor read Ready makes), go through the same checks before anything starts and run the same way
once they pass. There is no second path to git inside the package.

A Verb without Writes runs only a subcommand that, with the options the table names refused,
writes nothing and runs no hook. This is a list of what is allowed, not of what is refused: every
other subcommand on gitrun's list (init, fetch, config, hash-object, read-tree, update-index,
write-tree, commit-tree, update-ref, tag) needs Writes, so one gitrun's list gains is held to
Writes until it is shown to read.

| Subcommand | Why it writes nothing without Writes |
|---|---|
| version | prints git's version and build options, and reads no repository |
| rev-parse | prints names, object ids and paths it works out; no option of it writes |
| rev-list | prints commits and objects; its one option that writes a file, `--output`, is refused |
| merge-base | prints common ancestors; `--fork-point` reads the reflog, never writes it |
| ls-tree | prints a tree's entries; no option of it writes |
| ls-files | prints the index's entries; under `--no-optional-locks`, in every run's prefix, it writes no refreshed index back |
| cat-file | prints objects; `--textconv` and `--filters`, which run a program the repository's configuration names, are refused |
| for-each-ref | prints refs as its `--format` says; no option of it writes |

git's long options may be cut short (`--out` is `--output`, `--text` is `--textconv`), so a
refused option is refused whole, cut short to more than `--`, or with `=`, and a slot whose fixed
text a value could complete to one is refused too. config is not on the list: git takes its action
anywhere among its arguments, so `config -z a.b c --get` sets `a.b`, and no check of where its
options stand tells a read from a write. A caller's config needs Writes; gitrun's own promisor read
runs without it as the one closed config verb, matched word for word.

Each run is:

- the git at the path given to New, or the one WithCheck answers, never one found on PATH;
- `--no-replace-objects -c core.commitGraph=false --no-optional-locks -c core.fsmonitor=false
  -c advice.graftFileDeprecated=false` first, which no verb can take back, with `--no-lazy-fetch`
  before them on a verb that reads objects, on git 2.44 or later;
- `-c core.hooksPath=<Input.Hooks>` after the prefix on a Writes verb, so no hook in the
  repository's .git/hooks, in a folder its own core.hooksPath names, or of the account's runs;
- in an environment of gitenv.Env over the system's own part (proc.SystemEnv), with
  GIT_GRAFT_FILE the null device and LC_ALL=C, then the home: WithHome's folder, or Input.Home
  under gitenv.NoHome for a NoHome verb; GIT_CONFIG_GLOBAL the null device for a NoAccount verb;
  GIT_INDEX_FILE for an Index verb; then Input.Env;
- through proc.Run, in a process tree of its own that is killed whole when the run ends, with a
  deadline (10 s, or what WithDeadline sets, and twelve times it for a Long verb), stdout capped at
  the verb's Max and stderr at 4 KiB.

What git printed past a cap is ErrPastCap, never the output cut short; a run past its deadline is
ErrDeadline; an exit other than 0 is an *Exited, whose text quotes git's stderr.

## The bands

Ready, and every verb that reads objects, first read `git version` once for each git path:

| git | What runs |
|---|---|
| before 2.38 | nothing that reads objects: NotReady, TooOld |
| 2.38 to 2.43 | the repository's configuration is read for a promisor remote; one named is NotReady, PartialClone, and none runs the verb with no `--no-lazy-fetch`, which these gits do not have |
| 2.44 and later | the verb, with `--no-lazy-fetch` first, so a partial clone fetches no missing object |

A verb that reads no object runs on any git.

## Guards

Each refusal starts no process: its test runs a stand-in git that logs every start and finds the
log empty, or nothing seen by WithOnRun.

| Guard | Test | The break | The red line |
|---|---|---|---|
| New refuses a git path that is empty, relative, unclean, not UTF-8, or holds a control character or an = (ErrProgram) | TestNewRefusesAProgramPathItWillNotStart | checkProgram takes a relative path | `New("git"): <nil>, want ErrProgram` |
| New refuses a deadline out of (0, 10 s], a nil check (ErrValue) and a home that is no absolute, clean path (ErrBadPath) | TestNewRefusesAnOptionOutOfItsRange | WithDeadline takes 0 | `WithDeadline(0): <nil>, want ErrValue` |
| A Verb whose name, cap, words before the subcommand, -c key, subcommand, words after it or slots break Verb's rules is ErrUnknownVerb, started nothing | TestEveryVerbGitrunDoesNotRunStartsNothing | `-c core.hooksPath=x` is let through | `<case>: <nil>, want ErrUnknownVerb` and the log names the start |
| A Verb without Writes whose subcommand is off the read list, a config other than gitrun's own word for word (`config -z a.b c --get` among them), rev-list with `--output`, or cat-file with `--textconv` or `--filters`, whole, cut short or with `=`, is ErrUnknownVerb, started nothing; each read runs without Writes, and each refused verb runs with it | TestAVerbThatCanWriteRunsOnlyWithWrites | readOnly takes every config | `"config -z a.b c --get" without Writes: <nil>, want ErrUnknownVerb`, and the log names the start |
| An Input the verb's flags do not take or need and lack, and an Input.Env entry that is malformed, given twice or names GIT_*, a home, NETRC or LC_ALL, is ErrSlots | TestAnInputTheVerbDoesNotTakeStartsNothing | checkEnv lets GIT_DIR through | `<case>: <nil>, want ErrSlots` |
| A value of another kind, the zero Value, a count of values other than the slots', is ErrSlots; a written value empty, with a NUL, or with a leading - at a Slot is ErrValue; a folder that is no absolute, clean path is ErrBadPath | TestAValueOutsideItsSlotStartsNothing | fill skips the leading - check | `<case>: <nil>, want ErrValue` |
| A caller's check that errs, or answers a path New refuses, starts nothing | TestACheckThatFailsOrAnswersNoPathStartsNothing | program skips checkProgram on the answer | `a relative answer: <nil>, want ErrProgram` |
| A value is checked again at its slot | TestAValueIsCheckedAgainAtItsSlot | fill trusts Value.ok | `<nil>, want ErrSlots` |
| Each kind takes only its own texts | TestEachKindTakesOnlyItsOwnTexts | checkRev takes `-x` | `Rev "-x": <nil>, want ErrBadRev` |
| Before 2.38 a verb that reads objects is NotReady; 2.38 to 2.43 with a promisor is NotReady | TestEachBandRunsWhatItsVersionAllows | ready returns nil for bandOld | `2.37: <nil>, want NotReady TooOld` |
| A version git does not print, or a version or promisor read that fails, is Failed, and no verb that reads objects runs | TestAVersionGitDoesNotPrintIsFailed, TestAPromisorReadThatFailsIsFailed | parseVersion takes `2.47` | `<line>: <nil>, want *Failed` |
| A hung git ends at the deadline | TestAHungGitEndsAtTheDeadline | the Timeout is not passed to proc | the test times out |
| Output past a cap is ErrPastCap | TestAGitThatPrintsPastItsCapFails | result returns the cut stdout | `stdout past the cap: 1024 bytes, <nil>` |
| git's stderr is quoted in an error | TestAnExitIsExitedWithGitsWordsQuoted | Exited.Error prints %s | `the error carries git's words as "...\x1b..."` |
| The prefix comes first, hooksPath on a write | TestTheArgvIsThePrefixThenTheVerb | prefix drops --no-replace-objects | `git was run with [...], want [...]` |
| Under Writes, a real git runs no hook in the repository's .git/hooks or in a folder its own core.hooksPath names, for update-ref, tag, fetch, read-tree and update-index; with Input.Hooks the hooks' own folder, each does run | TestUnderWritesNoHookOfTheRepositoryRuns | argv drops core.hooksPath | `update-ref, hooks in .git/hooks, ...: a hook ran true, want false` |
| The environment is bare whatever the caller's holds | TestTheEnvironmentIsBare | env passes os.Environ | `GIT_DIR reached git` |
| A nil stored in an exported error changes no refusal | TestANilStoredInEachErrRefusesStill | a refusal returns ErrX, not errX | `refusal <n> with nil in its variable` |
| The tree cache holds at most 64 listings | TestTheCacheHoldsAtMostItsSize | put never evicts | `the tree cache holds 128 values` |
| A Git is safe for concurrent use | TestRunAndReadyAreSafeForConcurrentUse, under -race | the band is read outside mu | `WARNING: DATA RACE` |
