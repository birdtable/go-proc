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
| rev-list | prints commits and objects; `--output`, which writes a file, and `--show-signature`, which runs the repository's gpg program, are refused |
| merge-base | prints common ancestors; `--fork-point` reads the reflog, never writes it |
| ls-tree | prints a tree's entries; no option of it writes |
| ls-files | prints the index's entries; under `--no-optional-locks`, in every run's prefix, it writes no refreshed index back; `-m` and `--modified`, which run the clean filter the repository's attributes name, are refused |
| cat-file | prints objects; `--textconv` and `--filters`, which run a program the repository's configuration names, are refused |
| for-each-ref | prints refs as its `--format` says; no option of it writes |

git's long options may be cut short (`--out` is `--output`, `--text` is `--textconv`), so a
refused option is refused whole, cut short to more than `--`, or with `=`, and a slot whose fixed
text a value could complete to one is refused too. ls-files's `-m` is refused alone or in a cluster
(`-dm`), and so is a slot whose fixed text is one leading `-` a value could add `m` to. A format
that checks a signature, `%G` in rev-list's or `%(signature` or `%(*signature` in for-each-ref's, is refused in a word
or a slot's fixed text, and a value that writes one with its slot's fixed text is ErrValue. config is not on the list: git takes its action
anywhere among its arguments, so `config -z a.b c --get` sets `a.b`, and no check of where its
options stand tells a read from a write. A caller's config needs Writes; gitrun's own promisor read
runs without it as the one closed config verb, matched word for word.

On every verb, with or without Writes:

- a caller's `-c` takes only a key on a short list (user.name, user.email, commit.gpgSign,
  tag.gpgSign, tag.forceSignAnnotated, gc.auto, maintenance.auto, transfer.fsckObjects,
  fetch.fsckObjects), and a transport's keys (core.sshCommand, ssh.variant, credential.helper and
  the http keys Verb's doc names) only on a Transports verb; include.path, includeIf and every key
  gitrun pins are off it;
- `--help`, `-h`, `help`, `--man`, `--web` and `--info` after the subcommand are refused, whole,
  cut short or at a slot a value could complete to one, since git turns `--help` into
  `git help`, which starts the man viewer the repository's configuration names;
- a Verb takes a transport only when it is a fetch with Writes and names it in Transports (a
  lower-case letter, then letters, digits, `+`, `.` or `-`, at most 32, and never `ext`); no other
  run reaches a remote.

A Transports fetch runs none of the programs the repository's configuration could name for its
transport that gitrun can pin:

- `--upload-pack=git-upload-pack` after `fetch`, over `remote.<name>.uploadpack` and
  `remote.<url>.uploadpack` alike: a `-c` of the key would not win, since git takes the first
  uploadpack it is given, the repository's, so the pin is fetch's own option, and a caller's `-c`
  of a `remote.` key is refused;
- `-c credential.helper=`, which empties git's list of helpers, `-c core.sshCommand=ssh` and
  `-c core.askPass=<null device>`, before the verb's own `-c` pairs, so a caller that needs a
  helper or an ssh command names it with its own `-c`, after the reset;
- GIT_ASKPASS and SSH_ASKPASS the null device, under gitenv's GIT_TERMINAL_PROMPT=0, so a prompt
  for a user name or a password runs nothing and fails.
- GIT_PROXY_COMMAND empty, which git reads before any configuration and then takes no
  `core.gitProxy`, so a git:// fetch connects without the repository's proxy program (a `-c` of the
  key would lose, as with uploadpack).

It cannot pin `url.<base>.insteadOf` and `pushInsteadOf`, which rewrite the address, or
`credential.<url>.*`. A Transports verb is for a repository whose config the caller wrote, such as
gragas' own cache, never a tree from a pull request.

The format check is not the guard against a signature's program: the pins of the gpg programs
below are, and the check refuses the forms it can name.

Each run is:

- the git at the path given to New, or the one WithCheck answers, never one found on PATH;
- a Transports fetch's resets (above), then the verb's `-c` pairs, then `--no-replace-objects -c core.commitGraph=false --no-optional-locks
  -c core.fsmonitor=false -c advice.graftFileDeprecated=false -c protocol.allow=never
  -c safe.bareRepository=explicit`, then core.editor, sequence.editor, gpg.program,
  gpg.openpgp.program, gpg.x509.program, gpg.ssh.program and gpg.ssh.defaultKeyCommand the null
  device, after the pairs so no verb can take one back (git takes a key's last `-c`), with
  `--no-lazy-fetch` first on a verb that reads objects, on git 2.44 or later;
- `-c core.hooksPath=<Input.Hooks>` after the prefix on a Writes verb, so no hook in the
  repository's .git/hooks, in a folder its own core.hooksPath names, or of the account's runs;
- `--upload-pack=git-upload-pack` after the subcommand of a Transports fetch;
- in an environment of gitenv.Env over the system's own part (proc.SystemEnv), with
  GIT_GRAFT_FILE the null device, LC_ALL=C, GIT_ALLOW_PROTOCOL the verb's Transports joined by `:`
  or `-`, which names none, GIT_NO_LAZY_FETCH=1, and GIT_EDITOR and GIT_SEQUENCE_EDITOR the null
  device, and GIT_ASKPASS and SSH_ASKPASS the null device and GIT_PROXY_COMMAND empty on a Transports fetch, then the home: WithHome's folder, or Input.Home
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
| 2.38 to 2.43 | the repository's configuration is read for a promisor remote (extensions.partialClone, or a remote's promisor or partialclonefilter, which git takes for one alone); one named is NotReady, PartialClone, and none runs the verb with no `--no-lazy-fetch`, which these gits do not have |
| 2.44 and later | the verb, with `--no-lazy-fetch` first, so a partial clone fetches no missing object |

A verb that reads no object runs on any git. A lazy fetch is held off on every verb and every git
besides: GIT_ALLOW_PROTOCOL names no transport but a Transports verb's, and git puts it over every
protocol.* key, so neither a verb without Objects that reads a missing object nor a
remote-object-info line on cat-file's stdin reaches a remote; GIT_NO_LAZY_FETCH=1 says it again to
git 2.44 or later.

## The readers

What git prints for a repository it does not own is as untrusted as the repository: a tree can
name any path, and a commit any message. Each reader takes output only as git prints it, and
answers either all of it or an error and nothing:

| Output | Read as | Held to |
|---|---|---|
| ls-tree -z --long | `[]Entry` | a file, link or submodule each, its type its mode's; one object name length; a size of digits, no sign or leading zero, none for a submodule; each path after the one before in git's order, so none twice |
| ls-files -z with the format `%(objectmode) %(objectname) %(objectsize) %(stage)%x09%(path)` | `[]Entry`, and whether a path is unmerged | stage 0 to 3; each stage-0 path once; an unmerged path held as any other |
| for-each-ref | `[]Tag` | a ref under refs/tags/ whose name TagName takes, though git stores names it refuses (`-x`, `@`); each object name of the listing's length; a commit, or a tag of a commit, and nothing else (git 2.38 to 2.43 peel a tag one level, so a tag of a tag there is refused) |
| merge-base, rev-list, rev-parse | object names | each a line, of one length; a range's commit once |
| cat-file --batch, for commits | `[]Message` | each headed by the commit asked for, of the size its line gives; the message as stored: an encoding other than UTF-8 in its header, or a NUL in it, is ErrHidden, as git log would answer less |
| cat-file --batch, for blobs | `[][]byte` | each headed by the blob its listing names, of the listing's size; a missing one named |
| config -z, for user.name and user.email | `Identity` | the last of a key set twice; each half one line, its control characters and escape sequences taken out; a key not asked for refused |

A path any of them answers is relative and slash-separated, UTF-8, at most 4096 bytes, with no
empty, `.`, `..` or `.git` part in any case, and no control character or backslash.

## Guards

Each refusal of a run starts no process: its test runs a stand-in git that logs every start and
finds the log empty, or nothing seen by WithOnRun. Each refusal of a reader answers no value beside
its error.

| Guard | Test | The break | The red line |
|---|---|---|---|
| New refuses a git path that is empty, relative, unclean, not UTF-8, or holds a control character or an = (ErrProgram) | TestNewRefusesAProgramPathItWillNotStart | checkProgram takes a relative path | `New("git"): <nil>, want ErrProgram` |
| New refuses a deadline out of (0, 10 s], a nil check (ErrValue) and a home that is no absolute, clean path (ErrBadPath) | TestNewRefusesAnOptionOutOfItsRange | WithDeadline takes 0 | `WithDeadline(0): <nil>, want ErrValue` |
| A Verb whose name, cap, words before the subcommand, -c key (one off the caller's list, include.path and includeIf among them, or a transport's without Transports), subcommand, words after it (a help word among them), slots or Transports (on any subcommand but fetch among them) break Verb's rules is ErrUnknownVerb, started nothing | TestEveryVerbGitrunDoesNotRunStartsNothing | `-c include.path=x` is let through | `<case>: <nil>, want ErrUnknownVerb` and the log names the start |
| A Verb without Writes whose subcommand is off the read list, a config other than gitrun's own word for word (`config -z a.b c --get` among them), rev-list with `--output` or `--show-signature`, ls-files with `--modified` or `-m`, cat-file with `--textconv` or `--filters`, whole, cut short (`--te` and `--t` among them) or with `=`, or a `%G`, `%(signature` or `%(*signature` format, is ErrUnknownVerb, started nothing; each read runs without Writes, and each refused verb runs with it | TestAVerbThatCanWriteRunsOnlyWithWrites | readOnly takes every config; mayBe takes only a name past 4 bytes | `"config -z a.b c --get" without Writes: <nil>, want ErrUnknownVerb`; `"cat-file --t HEAD:a" without Writes: <nil>, want ErrUnknownVerb`; and the log names the start |
| A real git in a repository whose configuration or attributes name a program starts none and reaches no remote: no lazy fetch without Objects, no remote-object-info, no man viewer, no gpg program (`%(*signature)` on a tag of a signed commit among the ways), no clean filter, no editor, no bare repository's configuration found in the folder | TestNoRepositoryConfigurationStartsAProgramOrReachesARemote | helps answers false | `rev-parse --help: the repository's program ran` |
| A real git's Transports fetch in a repository whose configuration names a program for the transport starts none: over file, by a remote's URL or name with `remote.<url or name>.uploadpack` planted, it takes git-upload-pack and succeeds, and a `-c` of that key is ErrUnknownVerb; over https, from a server that answers 401, with `core.askPass` and `credential.helper` planted, it fails at the prompt and runs neither; over git, with `core.gitProxy` planted, it connects without it and fails | TestATransportsFetchRunsNoProgramTheRepositoryNamesForItsTransport | argv and env take no Transports pins, as at 288298e; env sets no GIT_PROXY_COMMAND, as at 622ed30 | `fetch file:///...: the repository's program ran ("... prog ..."), want it to take git-upload-pack and succeed`; `fetch from a server that answers 401: the repository's program ran ("... prog get ... prog Username for 'https://127.0.0.1:...'")`; `fetch git://127.0.0.1:9: the repository's program ran (".../prog 127.0.0.1 9\n")` |
| An Input the verb's flags do not take or need and lack, and an Input.Env entry that is malformed, given twice or names GIT_*, a home, NETRC, LC_ALL or SSH_ASKPASS, is ErrSlots | TestAnInputTheVerbDoesNotTakeStartsNothing | checkEnv lets GIT_DIR through | `<case>: <nil>, want ErrSlots` |
| A value of another kind, the zero Value, a count of values other than the slots', is ErrSlots; a written value empty, with a NUL, with a leading - at a Slot, or writing `%G`, `%(signature` or `%(*signature` with its slot's fixed text without Writes, is ErrValue; a folder that is no absolute, clean path is ErrBadPath | TestAValueOutsideItsSlotStartsNothing | fill skips the leading - check | `<case>: <nil>, want ErrValue` |
| A caller's check that errs, or answers a path New refuses, starts nothing | TestACheckThatFailsOrAnswersNoPathStartsNothing | program skips checkProgram on the answer | `a relative answer: <nil>, want ErrProgram` |
| A value is checked again at its slot | TestAValueIsCheckedAgainAtItsSlot | fill trusts Value.ok | `<nil>, want ErrSlots` |
| Each kind takes only its own texts | TestEachKindTakesOnlyItsOwnTexts | checkRev takes `-x` | `Rev "-x": <nil>, want ErrBadRev` |
| Before 2.38 a verb that reads objects is NotReady; 2.38 to 2.43 with a promisor is NotReady | TestEachBandRunsWhatItsVersionAllows | ready returns nil for bandOld | `2.37: <nil>, want NotReady TooOld` |
| A version git does not print, or a version or promisor read that fails, is Failed, and no verb that reads objects runs | TestAVersionGitDoesNotPrintIsFailed, TestAPromisorReadThatFailsIsFailed | parseVersion takes `2.47` | `<line>: <nil>, want *Failed` |
| A hung git ends at the deadline | TestAHungGitEndsAtTheDeadline | the Timeout is not passed to proc | the test times out |
| Output past a cap is ErrPastCap | TestAGitThatPrintsPastItsCapFails | result returns the cut stdout | `stdout past the cap: 1024 bytes, <nil>` |
| git's stderr is quoted in an error | TestAnExitIsExitedWithGitsWordsQuoted | Exited.Error prints %s | `the error carries git's words as "...\x1b..."` |
| The prefix comes after the verb's -c pairs, hooksPath on a write | TestTheArgvIsThePrefixThenTheVerb | prefix drops --no-replace-objects | `git was run with [...], want [...]` |
| Under Writes, a real git runs no hook in the repository's .git/hooks or in a folder its own core.hooksPath names, for update-ref, tag, fetch, read-tree and update-index; with Input.Hooks the hooks' own folder, each does run | TestUnderWritesNoHookOfTheRepositoryRuns | argv drops core.hooksPath | `update-ref, hooks in .git/hooks, ...: a hook ran true, want false` |
| The environment is bare whatever the caller's holds | TestTheEnvironmentIsBare | env passes os.Environ | `GIT_DIR reached git` |
| A nil stored in an exported error changes no refusal | TestANilStoredInEachErrRefusesStill | a refusal returns ErrX, not errX | `refusal <n> with nil in its variable` |
| A reader refuses output git does not print, answering no value: a record not ended as its listing ends one, a field of the wrong form, a mode or type of no file, a bad or mixed-length object name, a path empty, too long, not UTF-8, with a control character, a backslash or an empty, `.`, `..` or `.git` part in any case, a size with a sign or leading zero or other than its listing's, a path twice or out of git's order, a tag of no commit, an object headed as another, bytes left over | TestEachReaderRefusesOutputGitDoesNotPrint | checkTreePath matches `.git` by case | `a path .GIT/config: <nil>, want an error naming "has the part"` |
| A commit whose header names an encoding other than UTF-8, or whose message holds a NUL, is ErrHidden, and no message is answered | TestEachReaderRefusesOutputGitDoesNotPrint | stored skips the NUL check | `a NUL in the message: [...], <nil>; want ErrHidden naming the commit, and no message` |
| A tag of a tag answers the commit it names, not the tag object | TestEachReaderReadsWhatGitPrints | peeled keeps the tag's own object | `parseTags: [... {Name:release/v2 Commit:89ab...}], <nil>; want [... {Name:release/v2 Commit:0123...}]` |
| A tag whose name TagName refuses (`-x`, `@`, `a b`, `a.lock`, U+202E) is refused, with no value | TestEachReaderRefusesOutputGitDoesNotPrint | parseTags checks the name with checkTreePath alone | `a tag named -x: <nil>, want an error naming "no tag's ref"` |
| A tag object's own name is an object name of the listing's length | TestEachReaderRefusesOutputGitDoesNotPrint | peeled skips the check of the tag object | `a tag object of another length: <nil>, want an error naming "two lengths"` |
| An identity is one line that draws as itself | TestTheIdentityReaderReadsWhatGitPrints | clean keeps a newline | `a newline in a value: {Name:Ada\n Example ...}, want {Name:AdaExample ...}` |
| The tree cache holds at most 64 listings | TestTheCacheHoldsAtMostItsSize | put never evicts | `the tree cache holds 128 values` |
| A Git is safe for concurrent use | TestRunAndReadyAreSafeForConcurrentUse, under -race | the band is read outside mu | `WARNING: DATA RACE` |
