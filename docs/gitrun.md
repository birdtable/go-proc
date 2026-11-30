# gitrun: the rules every verb is held to, and what each refuses

The reference for [`gitrun`](../gitrun). The package doc on
[pkg.go.dev](https://pkg.go.dev/github.com/birdtable/go-proc/gitrun) has the API.

## One set of rules

Every verb is held to the same rules: a caller's Verb, and gitrun's own (the version read, the
promisor read Ready makes, and each verb of the read API), go through the same checks before
anything starts and run the same way once they pass. There is no second path to git inside the package.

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
| cat-file | prints objects; `--filters`, which runs the filters the repository's attributes name, is refused, and `--textconv` is refused on every verb (below) |
| for-each-ref | prints refs as its `--format` says; no option of it writes |

git's long options may be cut short (`--out` is `--output`, `--fil` is `--filters`), so a
refused option is refused whole, cut short to more than `--`, or with `=`, and a slot whose fixed
text a value could complete to one is refused too. ls-files's `-m` is refused alone or in a cluster
(`-dm`), and so is a slot whose fixed text is one leading `-` a value could add `m` to. A format
that checks a signature, `%G` in rev-list's or `%(signature` or `%(*signature` in for-each-ref's, is refused in a word
or a slot's fixed text, and a value that writes one with its slot's fixed text is ErrValue. config is not on the list: git takes its action
anywhere among its arguments, so `config -z a.b c --get` sets `a.b`, and no check of where its
options stand tells a read from a write. A caller's config needs Writes; gitrun's own
two config reads, the promisor read and Who's identity read, run without it as closed config verbs,
each matched word for word.

On every verb, with or without Writes:

- a caller's `-c` takes only a key on a short list (user.name, user.email, commit.gpgSign,
  tag.gpgSign, tag.forceSignAnnotated, transfer.fsckObjects, fetch.fsckObjects), and a transport's
  keys (core.sshCommand, ssh.variant, credential.helper and the http keys Verb's doc names) only on
  a Transports verb; include.path, includeIf and every key gitrun pins, gc.auto and
  maintenance.auto among them, are off it;
- cat-file's `--textconv` and tag's `--trailer` are refused, whole, cut short, with `=` or at a
  slot a value could complete to one: each runs a program the repository's configuration names
  under a name of its own choosing (`diff.<driver>.textconv`, `trailer.<key>.cmd`), which no pin
  can stand over, so not even Writes takes them;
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
  -c safe.bareRepository=explicit -c gc.auto=0 -c maintenance.auto=false`, then core.editor,
  sequence.editor, gpg.program, gpg.openpgp.program, gpg.x509.program, gpg.ssh.program,
  gpg.ssh.defaultKeyCommand and core.alternateRefsCommand the null device, after the pairs so no
  verb can take one back (git takes a key's last `-c`), with `--no-lazy-fetch` first on a verb that
  reads objects, on git 2.44 or later;
- `-c core.hooksPath=<Input.Hooks>` and `-c hook.<event>.enabled=false` for each of the 28 events
  githooks(5) names, after the prefix on a Writes verb, so no hook in the repository's .git/hooks,
  in a folder its own core.hooksPath names, or of the account's runs. A git before 2.54 runs no
  hook a configuration names. On 2.54 and later a Writes verb first reads `config -z
  --get-regexp ^hook\.` as its own run reads it (its Bare, home and account), and one whose
  configuration names any `hook.<name>.command` or `hook.<name>.event`, with a name or none, is
  NotReady, HookConfig, and starts nothing (the bands): no pin takes a command key back, and an
  event whose name a configuration gives a hook of its own is no switch for that event, so the
  `hook.<event>.enabled` pins, which 2.55 and later read, are a second guard. Nothing the read
  finds reaches the argv, and gitrun's own hash-object for WorkObjects, which fires no hook
  event, runs without it;
- `--upload-pack=git-upload-pack` after the subcommand of a Transports fetch;
- in an environment of gitenv.Env over the system's own part (proc.SystemEnv), with
  GIT_GRAFT_FILE the null device, LC_ALL=C, GIT_ALLOW_PROTOCOL the verb's Transports joined by `:`
  or `-`, which names none, GIT_NO_LAZY_FETCH=1, and GIT_EDITOR and GIT_SEQUENCE_EDITOR the null
  device, and GIT_ASKPASS and SSH_ASKPASS the null device and GIT_PROXY_COMMAND empty on a Transports fetch, then the home: WithHome's folder, or Input.Home
  under gitenv.NoHome for a NoHome verb or a Writes verb handed one; GIT_CONFIG_GLOBAL the null device for a NoAccount verb;
  GIT_INDEX_FILE for an Index verb; GIT_DIR the folder for a Bare verb; then Input.Env;
- through proc.Run, in a process tree of its own that is killed whole when the run ends, with a
  deadline (10 s, or what WithDeadline sets, and twelve times it for a Long verb), stdout capped at
  the verb's Max and stderr at 4 KiB.

What git printed past a cap is ErrPastCap, never the output cut short; a run past its deadline is
ErrDeadline; an exit other than 0 is an *Exited, whose text quotes git's stderr.

## Every key whose value git runs

Each key of git 2.56.0's configuration whose value git runs as a program or a shell line, and what
holds it off a run of gitrun's. A pin is the null device for a key that takes one value, the last
given, so gitrun's `-c`, after the repository's and the verb's, stands; running the null device
fails and starts nothing. Out of reach means no subcommand gitrun runs, with the options it takes,
reads the key.

| Key | Held by |
|---|---|
| core.editor, sequence.editor | pinned, and GIT_EDITOR and GIT_SEQUENCE_EDITOR, which git reads first, the null device |
| gpg.program, gpg.openpgp.program, gpg.x509.program, gpg.ssh.program, gpg.ssh.defaultKeyCommand | pinned; a format that checks a signature is refused besides |
| core.alternateRefsCommand | pinned: git runs it through the shell for rev-list `--alternate-refs`, an `--alternate-refs` line on rev-list `--stdin`, and a fetch's negotiation, where the repository has an alternate |
| core.fsmonitor | pinned to false |
| core.hooksPath, and the hooks folder | pinned to Input.Hooks on a Writes verb; a verb without Writes runs only reads, which run no hook |
| hook.<name>.command (git 2.54 and later) | refused: a Writes verb on 2.54 and later whose configuration names any hook.<name>.command or hook.<name>.event is NotReady, HookConfig; `hook.<event>.enabled=false` for every event, which git 2.55 and later read, is a second guard |
| gc.recentObjectsHook | gc.auto=0 and maintenance.auto=false, pinned, and both off the caller's `-c` list, so no write ends in auto maintenance; the key takes several values, and a `-c` adds to the repository's rather than replacing them, so no pin of its own could stand; neither gc nor maintenance is on gitrun's list |
| diff.<driver>.textconv | cat-file `--textconv` refused on every verb; no diff, log or blame subcommand is on the list |
| trailer.<key>.cmd, trailer.<key>.command | tag `--trailer` refused on every verb; no commit or interpret-trailers subcommand is on the list |
| filter.<driver>.clean, .smudge, .process | not held: a Writes verb runs them where git does (update-index, read-tree -u); ls-files `-m` and cat-file `--filters` are refused without Writes, and WorkObjects hashes with `--no-filters` |
| man.viewer, man.<tool>.cmd, man.<tool>.path, help.browser, web.browser, browser.<tool>.cmd, browser.<tool>.path | `--help` and its kin refused; help and instaweb are not on the list |
| core.sshCommand, core.askPass, credential.helper | no transport without Transports; on a Transports fetch, reset before the verb's own `-c` pairs |
| core.gitProxy | GIT_PROXY_COMMAND empty on a Transports fetch; no transport without one |
| remote.<name>.uploadpack | `--upload-pack=git-upload-pack` on a Transports fetch |
| remote.<name>.vcs | GIT_ALLOW_PROTOCOL names no helper but a Transports verb's, and never ext |
| credential.<url>.helper, url.<base>.insteadOf | not held on a Transports fetch (above); no transport without one |
| uploadpack.packObjectsHook | out of reach: git reads it only from protected configuration (system, global, the command line), never the repository's, and only upload-pack runs it, on a remote |
| remote.<name>.receivepack, sendemail.*, imap.tunnel | out of reach: push, send-email and imap-send are not on the list |
| core.pager, pager.<cmd> | out of reach: git starts a pager only when stdout is a terminal, and a run's stdout is a pipe |
| diff.external, diff.<driver>.command, diff.tool, difftool.<tool>.cmd, merge.tool, mergetool.<tool>.cmd, interactive.diffFilter | out of reach: no diff, difftool, mergetool or add subcommand is on the list |
| merge.<driver>.driver | out of reach: no subcommand on the list merges content; read-tree -m merges trees alone |
| alias.* | out of reach: the subcommand is a word from gitrun's list of git's own commands, which no alias stands in for |
| submodule.<name>.update, guitool.<name>.cmd | out of reach: submodule and gui are not on the list |

## The bands

Ready, every verb that reads objects, and every Writes verb first read `git version` once for each
git path:

| git | What runs |
|---|---|
| before 2.38 | nothing that reads objects: NotReady, TooOld |
| 2.38 to 2.43 | the repository's configuration is read for a promisor remote (extensions.partialClone, or a remote's promisor or partialclonefilter, which git takes for one alone), with GIT_DIR at the folder for a Bare verb, as the verb runs; one named is NotReady, PartialClone, and none runs the verb with no `--no-lazy-fetch`, which these gits do not have |
| 2.44 and later | the verb, with `--no-lazy-fetch` first, so a partial clone fetches no missing object |
| 2.54 and later, for a Writes verb | the configuration's hook.* keys are read first, as the verb's run reads them; one naming any hook.<name>.command or hook.<name>.event is NotReady, HookConfig, and none runs the verb. These gits run the hooks a configuration names beside the hooks folder, and no pin takes a command key back; before 2.54 git runs no such hook. WorkObjects' hash-object fires no hook event and runs without the read |

A verb that reads no object and writes nothing runs on any git. Ready reads root as a verb without
Bare does, so a bare repository's configuration is read only by a Bare verb's own check. A lazy fetch is held off on every verb and every git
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

## The read API

The methods a caller such as gragas reads a repository through, each one or two of gitrun's own
verbs, held to every rule above, with the pins above kept on each: no protocol, no help, the gpg
programs pinned and signature atoms refused, no filter or textconv from attributes, no editor, a
caller's `-c` only from its list, and `safe.bareRepository=explicit`. Each answers all it read or
an error and nothing, and an empty list, never nil, for none.

| Method | Runs | Answers |
|---|---|---|
| `Resolve(root, rev)` | rev-parse --verify -q `<rev>^{commit}` | the commit a revision names; one naming nothing, or a tree or a blob, is a `*Missing`, matching ErrNoRev |
| `Base(root, a, b)` | merge-base --all | the one merge base; none, or more than one, is a `*NoBase` counting them, matching ErrNoBase, and none is picked |
| `Commits(root, from, to)` | rev-list --topo-order --reverse --parents | the commits of `to` that `from` lacks, each after its parents |
| `Messages(root, base, head)` | rev-list `^base head`, then cat-file --batch | each commit's message as stored; another encoding or a NUL is ErrHidden |
| `Entries(root, rev)`, `Files(root, rev)` | ls-tree -r -z -l --full-tree, or ls-files -z with the format above for `""` | a commit's tree or the index, sorted by path; Files leaves out submodules; a listing of commits is kept for the last 64 commits read |
| `Blob(root, rev, path)`, `Blobs(root, rev, paths)` | the listing, then cat-file blob, or cat-file --batch for many | each file's bytes by its listed object; a link, a submodule or a path the listing lacks matches fs.ErrNotExist |
| `Tags(root)` | for-each-ref refs/tags/ | each tag with the commit it names, through tag objects |
| `Who(root)` | config -z --get-regexp, word for word | user.name and user.email; one missing is NotReady, NoIdentity |
| `Merging(root)` | rev-parse --git-path MERGE_HEAD, then a read of that file | the commits of a merge in progress, each resolved; never a rev named MERGE_HEAD |
| `WorkObjects(root, paths)` | hash-object --no-filters --stdin-paths, no -w | each work-tree file's object name as its bytes are, `""` for a path that is no regular file reached through no link |

Every method but Who, Merging's read of the file and WorkObjects reads objects, so it runs only on a
git Ready passes, and a shallow clone, a root below its work tree's top, or an index mid-merge is a
`*NotReady` with its Reason. A cat-file never takes `--filters` or `--textconv`, and no ls-files
takes `-m`.

Merging reads the file git names through a root at its folder, with go-files' confine.ReadCapped:
a regular file of at most 64 KiB, reached through no link at its name. WorkObjects looks at each
path with confine.NoLinks before it hands git any. go-files is gitrun's alone: depguard's
files-gitrun row refuses it to every other package, proc and gitenv among them, and task layers
holds the row red on a planted import of each.

hash-object is off the read list, so WorkObjects is a Writes verb, with an empty hooks folder made
for the run and removed after, rather than a read the list grows to take: `--no-filters` reads no
attribute, and no `-w` writes nothing, but the list stays what holds a read to writing nothing.

A Verb with `Bare` is the caller saying the folder is a bare repository: the run's GIT_DIR is the
folder, so git never takes one from a tree's text, and gragas' `init --bare` cache works under
`safe.bareRepository=explicit`. Without Bare, a folder holding a bare repository's files is no
repository to git, and none of its configuration is read.

## Guards

Each refusal of a run starts no process: its test runs a stand-in git that logs every start and
finds the log empty, or nothing seen by WithOnRun. Each refusal of a reader answers no value beside
its error.

| Guard | Test | The break | The red line |
|---|---|---|---|
| New refuses a git path that is empty, relative, unclean, not UTF-8, or holds a control character or an = (ErrProgram) | TestNewRefusesAProgramPathItWillNotStart | checkProgram takes a relative path | `New("git"): <nil>, want ErrProgram` |
| New refuses a deadline out of (0, 10 s], a nil check (ErrValue) and a home that is no absolute, clean path (ErrBadPath) | TestNewRefusesAnOptionOutOfItsRange | WithDeadline takes 0 | `WithDeadline(0): <nil>, want ErrValue` |
| A Verb whose name, cap, words before the subcommand, -c key (one off the caller's list, include.path, includeIf, gc.auto, maintenance.auto and core.alternateRefsCommand among them, or a transport's without Transports), subcommand, words after it (a help word among them), slots or Transports (on any subcommand but fetch among them) break Verb's rules is ErrUnknownVerb, started nothing | TestEveryVerbGitrunDoesNotRunStartsNothing | `-c include.path=x` is let through | `<case>: <nil>, want ErrUnknownVerb` and the log names the start |
| A Verb without Writes whose subcommand is off the read list, a config other than gitrun's own word for word (`config -z a.b c --get` among them), rev-list with `--output` or `--show-signature`, ls-files with `--modified` or `-m`, cat-file with `--filters`, whole, cut short or with `=`, or a `%G`, `%(signature` or `%(*signature` format, is ErrUnknownVerb, started nothing; each read runs without Writes, and each refused verb runs with it | TestAVerbThatCanWriteRunsOnlyWithWrites | readOnly takes every config; mayBe takes only a name past 4 bytes | `"config -z a.b c --get" without Writes: <nil>, want ErrUnknownVerb`; `"cat-file --filt HEAD:a" without Writes: <nil>, want ErrUnknownVerb`; and the log names the start |
| cat-file with `--textconv` and tag with `--trailer`, whole, cut short (`--te` and `--t` among them), with `=` or at a slot a value could complete to one, are ErrUnknownVerb with Writes and without, started nothing | TestAProgramTheRepositoryNamesForItselfIsRefusedForEveryVerb | argHeld skips repoPrograms | `"cat-file --textconv HEAD:a" with Writes: <nil>, want ErrUnknownVerb` |
| A real git in a repository whose configuration or attributes name a program starts none and reaches no remote: no lazy fetch without Objects, no remote-object-info, no man viewer, no gpg program (`%(*signature)` on a tag of a signed commit among the ways), no clean filter, no editor, no bare repository's configuration found in the folder, no core.alternateRefsCommand (rev-list `--alternate-refs` with Objects and without, and an `--alternate-refs` line on `--stdin`), and under Writes no hook a configuration names (update-ref's reference-transaction): a named hook, and a command or `parallel = true` under the event's own name beside one, are NotReady, HookConfig, on 2.54 and later, and a repository with no hook key runs; the promisor read finds a bare repository's promisor for a Bare verb | TestNoRepositoryConfigurationStartsAProgramOrReachesARemote | helps answers false; nullPrograms drops core.alternateRefsCommand; hooksOff answers nil after the version; noPromisor drops Bare | `rev-parse --help: the repository's program ran`; `rev-list --alternate-refs HEAD, Objects false, stdin "": the repository's program ran`; `a command under the event's name, and a named hook: update-ref refs/heads/probe HEAD under Writes: the repository's program ran`; `a bare repository naming a promisor, read as Bare, on 2.43: <nil>, want NotReady PartialClone` |
| A real git's Transports fetch in a repository whose configuration names a program for the transport starts none: over file, by a remote's URL or name with `remote.<url or name>.uploadpack` planted, it takes git-upload-pack and succeeds, and a `-c` of that key is ErrUnknownVerb; over https, from a server that answers 401, with `core.askPass` and `credential.helper` planted, it fails at the prompt and runs neither; over git, with `core.gitProxy` planted, it connects without it and fails | TestATransportsFetchRunsNoProgramTheRepositoryNamesForItsTransport | argv and env take no Transports pins, as at 288298e; env sets no GIT_PROXY_COMMAND, as at 622ed30 | `fetch file:///...: the repository's program ran ("... prog ..."), want it to take git-upload-pack and succeed`; `fetch from a server that answers 401: the repository's program ran ("... prog get ... prog Username for 'https://127.0.0.1:...'")`; `fetch git://127.0.0.1:9: the repository's program ran (".../prog 127.0.0.1 9\n")` |
| An Input the verb's flags do not take or need and lack, and an Input.Env entry that is malformed, given twice or names GIT_*, a home, NETRC, LC_ALL or SSH_ASKPASS, is ErrSlots | TestAnInputTheVerbDoesNotTakeStartsNothing | checkEnv lets GIT_DIR through | `<case>: <nil>, want ErrSlots` |
| A value of another kind, the zero Value, a count of values other than the slots', is ErrSlots; a written value empty, with a NUL, with a leading - at a Slot, or writing `%G`, `%(signature` or `%(*signature` with its slot's fixed text without Writes, is ErrValue; a folder that is no absolute, clean path is ErrBadPath | TestAValueOutsideItsSlotStartsNothing | fill skips the leading - check | `<case>: <nil>, want ErrValue` |
| A caller's check that errs, or answers a path New refuses, starts nothing | TestACheckThatFailsOrAnswersNoPathStartsNothing | program skips checkProgram on the answer | `a relative answer: <nil>, want ErrProgram` |
| A value is checked again at its slot | TestAValueIsCheckedAgainAtItsSlot | fill trusts Value.ok | `<nil>, want ErrSlots` |
| Each kind takes only its own texts | TestEachKindTakesOnlyItsOwnTexts | checkRev takes `-x` | `Rev "-x": <nil>, want ErrBadRev` |
| Before 2.38 a verb that reads objects is NotReady; 2.38 to 2.43 with a promisor is NotReady | TestEachBandRunsWhatItsVersionAllows | ready returns nil for bandOld | `2.37: <nil>, want NotReady TooOld` |
| On 2.38 to 2.43, a Bare verb's promisor read runs with GIT_DIR at its folder, and a verb without Bare's with none | TestABareVerbsBandCheckReadsTheBareRepository | noPromisor drops Bare | `Bare true: the promisor read ran with [...]`, with no GIT_DIR |
| A Writes verb on 2.54 and later whose configuration names a hook.<name>.command or hook.<name>.event is NotReady, HookConfig, and only the version and the hook read start; other hook keys alone, or none, run the verb after the read; 2.53 runs it with no read; a verb without Writes runs on each | TestAWritesVerbRunsOnlyWhereNoHookAConfigurationNamesCanRun | hooksOff answers nil after the version | `2.54.0, none: the runs were ["version" "update-ref"], want ["version" "config-hooks" "update-ref"]` |
| The read starts on 2.54 itself | TestAWritesVerbRunsOnlyWhereNoHookAConfigurationNamesCanRun | the version gate at 2.55 | `2.54.0, a hook named: <nil>, want NotReady HookConfig with the version found and a fix` |
| hook.command and hook.event with no name, which 2.54 runs as a hook named "", are refused | TestAWritesVerbRunsOnlyWhereNoHookAConfigurationNamesCanRun | only three-part keys match | `2.54.0, hook.command and hook.event, no name: <nil>, want NotReady HookConfig with the version found and a fix` |
| A key's last part matches in any case | TestAWritesVerbRunsOnlyWhereNoHookAConfigurationNamesCanRun | no case fold | `2.56.0, a dotted name, upper case: <nil>, want NotReady HookConfig with the version found and a fix` |
| The hook read runs with the verb's Bare, NoAccount and NoHome, and its Input.Home and Env | TestTheHookReadRunsInTheWritesVerbsOwnEnvironment | the read without the verb's flags; the read handed no Input | `NoAccount: the read's environment is not the verb's: [...] beside [... "GIT_CONFIG_GLOBAL=/dev/null"]`; `Input.Home: the read's environment is not the verb's: [...]` |
| WorkObjects runs past the hook read on 2.54 and 2.56 in a repository naming a hook; a caller's verb of its words is refused | TestWorkObjectsRunsPastTheHookRead | verbWork without noHook | `"git version 2.54.0\n": WorkObjects the configuration names a hook (...), the runs ["version" "config-hooks"], want its hash-object run and no hook read` |
| A version git does not print, or a version or promisor read that fails, is Failed, and no verb that reads objects runs | TestAVersionGitDoesNotPrintIsFailed, TestAPromisorReadThatFailsIsFailed | parseVersion takes `2.47` | `<line>: <nil>, want *Failed` |
| A hung git ends at the deadline | TestAHungGitEndsAtTheDeadline | the Timeout is not passed to proc | the test times out |
| Output past a cap is ErrPastCap | TestAGitThatPrintsPastItsCapFails | result returns the cut stdout | `stdout past the cap: 1024 bytes, <nil>` |
| git's stderr is quoted in an error | TestAnExitIsExitedWithGitsWordsQuoted | Exited.Error prints %s | `the error carries git's words as "...\x1b..."` |
| The prefix comes after the verb's -c pairs, hooksPath and every hook event off on a write | TestTheArgvIsThePrefixThenTheVerb | prefix drops --no-replace-objects | `git was run with [...], want [...]` |
| Under Writes, a real git runs no hook in the repository's .git/hooks or in a folder its own core.hooksPath names, for update-ref, tag, fetch, read-tree and update-index; with Input.Hooks the hooks' own folder, each does run | TestUnderWritesNoHookOfTheRepositoryRuns | argv drops core.hooksPath | `update-ref, hooks in .git/hooks, ...: a hook ran true, want false` |
| A Writes verb handed Input.Home runs with it under gitenv.NoHome, not WithHome's folder: a real git's config --get then reads none of the account's .gitconfig | TestAWritesVerbHandedAHomeReadsNotTheAccounts, TestEachVerbFlagSetsItsPartOfTheEnvironment | env takes Input.Home only for a NoHome verb | `config --get with an empty Input.Home: "account\n", <nil>, want an exit of 1 and nothing` |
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
| Resolve answers the commit a name peels to, and a name of a tree or of nothing is a `*Missing` | TestResolveNamesTheCommit | commitOf writes no `^{commit}` | `Resolve("v1"): "89f2...", <nil>, want "fcf8..."`; `Resolve("f4b3..."): <nil>, want a *Missing naming it, matching ErrNoRev` |
| Base picks no base of two or more: a `*NoBase` | TestBaseIsTheOneMergeBase | Base takes the first of many | `Base(982b..., 0688...): <nil>, want a *NoBase of 2 bases` |
| A shallow clone answers no history, and no merge-base, rev-list or cat-file runs | TestAShallowCloneAnswersNoHistory | notShallow answers nil | `Base: <nil>, want a *NotReady, Shallow`; `merge-base ran in a shallow clone` |
| Files answers no submodule; an index mid-merge, and a root below its work tree's top, are NotReady | TestEntriesListTheTreeAndTheIndex | entries keeps submodules; the unmerged check, and onTop's, never refuse | `Files: [... {Path:sub ... Submodule:true}]`; `Files of an unmerged index: <nil>, want a *NotReady, MergeInProgress`; `Files("") below the top: <nil>, want a *NotReady, BelowTop` |
| Who runs without Writes only as gitrun's own identity read, word for word | TestWhoReadsTheIdentity | ownConfig leaves out verbWho | `Who: {Name: Email:}, git config could not be read: gitrun: a verb gitrun does not run: "config-identity": ...` |
| Merging reads the MERGE_HEAD file through no link and past no cap, and answers only commits it names by their own names | TestMergingReadsTheMergeHeadFile | readMergeHead is os.ReadFile; Merging skips the peel check | `Merging through a link: ["9cef..."], <nil>, want a *Failed`; `Merging of past the cap: <nil>, want a *Failed`; `Merging of a tag's object: <nil>, want a *Failed` |
| WorkObjects runs no clean filter the attributes name, and hands git only a regular file reached through no link, with no leading double quote | TestWorkObjectsHashesTheWorkTreeAsItIs | verbWork drops `--no-filters`; regularFiles stats through links; regularFiles takes a leading `"` | `WorkObjects: the repository's program ran (".../prog ...")`; `WorkObjects:` with a link's target hashed; `WorkObjects: [], git hash-object failed: git exited 128: "fatal: line is badly quoted"` |
| Without Bare a folder holding a bare repository's files reads no configuration of it; with Bare it is read as one | TestBareIsTheCallerSayingSo | env sets no GIT_DIR for Bare | `rev-parse with Bare: "", git exited 128: "fatal: cannot use bare repository '...' (safe.bareRepository is 'explicit')"` |
| The tree cache holds the last 64 commits' listings and evicts the oldest | TestTheTreeCacheHoldsAtMostItsCap | put never evicts | `the first commit read was listed 0 times, want once, as the cache holds 64` |
| The read API is safe for concurrent use | TestTheReadsRunFromManyGoroutines, under -race | cache.get takes no lock | `WARNING: DATA RACE` |
| go-files is imported by gitrun alone | task layers, on the planted imports of gate/layers/testdata/proc and gitenv | the files-gitrun row is dropped | `layers: depguard on the planted packages is not their want lines`, with `gate/layers/testdata/proc/plant.go:6 files-gitrun` and gitenv's under want alone |
