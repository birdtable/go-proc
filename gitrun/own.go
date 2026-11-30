package gitrun

// gitrun's own verbs, which the read API runs: closed, unexported, and held to Verb's rules as a
// caller's verb is. Each read lists after --end-of-options what a value fills, so no value is read
// as an option, and none takes a path of the caller's: a file is found in a listing and read by
// its object name.

// verbWho reads user.name and user.email, NUL-separated (-z), so a value holds no line that reads
// as another key. It is one of the config verbs that run without Writes (ownConfig).
func verbWho() Verb {
	return Verb{Name: "config-identity", Args: words("config", "-z", "--get-regexp", `^user\.(name|email)$`), Max: maxStdout}
}

// verbShallow reads whether the repository is a shallow clone.
func verbShallow() Verb {
	return Verb{Name: "is-shallow", Args: words("rev-parse", "--is-shallow-repository"), Max: maxStdout}
}

// verbWorkTop reads whether the folder is in a work tree, and where in it.
func verbWorkTop() Verb {
	return Verb{Name: "work-top", Args: words("rev-parse", "--is-inside-work-tree", "--show-prefix"), Max: maxStdout}
}

// verbResolve names the commit a revision is, written with ^{commit} by its slot's kind, commitOf's;
// -q has it exit 1, saying nothing, for a name that names none.
func verbResolve(commit Kind) Verb {
	return Verb{
		Name:    "resolve-commit",
		Args:    append(words("rev-parse", "--verify", "-q", "--end-of-options"), Slot(commit)),
		Max:     maxStdout,
		Objects: true,
	}
}

// verbBase lists every merge base of two commits.
func verbBase() Verb {
	return Verb{
		Name:    "merge-base",
		Args:    append(words("merge-base", "--all", "--end-of-options"), Slot(OID()), Slot(OID())),
		Max:     maxStdout,
		Objects: true,
	}
}

// verbTree lists the files of a commit's tree, from its top whatever the folder (--full-tree),
// NUL-ended, with sizes.
func verbTree() Verb {
	return Verb{
		Name:    "tree-files",
		Args:    append(words("ls-tree", "-r", "-z", "-l", "--full-tree", "--end-of-options"), Slot(OID())),
		Max:     maxListing,
		Objects: true,
	}
}

// verbIndex lists the files of the index, from the top of the work tree (:/), NUL-ended, with sizes
// and stages.
func verbIndex() Verb {
	return Verb{
		Name:    "index-files",
		Args:    words("ls-files", "-z", "--full-name", "--format=%(objectmode) %(objectname) %(objectsize) %(stage)%x09%(path)", "--", ":/"),
		Max:     maxListing,
		Objects: true,
	}
}

// verbBlob prints one blob's content.
func verbBlob() Verb {
	return Verb{
		Name:    "blob",
		Args:    append(words("cat-file", "blob", "--end-of-options"), Slot(OID())),
		Max:     maxListing,
		Objects: true,
	}
}

// verbBlobs prints each object named on stdin, headed by its name, type and size. Its cap is the
// content's and a header's room past it, so a file Blob reads is one this reads, alone or with
// others: Blobs counts the headers.
func verbBlobs() Verb {
	return Verb{Name: "blob-objects", Args: words("cat-file", "--batch"), Max: maxListing + blobHeader, Objects: true, Stdin: true}
}

// verbTags lists the tags, each with its object and the object it peels to.
func verbTags() Verb {
	return Verb{
		Name:    "tags",
		Args:    words("for-each-ref", "--format=%(refname)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname)", tagsPrefix),
		Max:     maxListing,
		Objects: true,
	}
}

// verbMergeHead is where the worktree keeps its merge state, the MERGE_HEAD file git writes when a
// merge stops before its commit. It is asked with no --path-format: absolute resolves a link at the
// name before gitrun can see it, and the default resolves nothing.
func verbMergeHead() Verb {
	return Verb{Name: "merge-head-path", Args: words("rev-parse", "--git-path", "MERGE_HEAD"), Max: maxStdout}
}

// verbCommitsBetween lists the commits reachable from one commit and not from another, each with
// its parents, every commit after its parents.
func verbCommitsBetween() Verb {
	return Verb{
		Name:    "commits-between",
		Args:    append(words("rev-list", "--topo-order", "--reverse", "--parents", "--end-of-options"), Slot(OID()), Joined("^", OID())),
		Max:     maxListing,
		Objects: true,
	}
}

// verbRange lists the commits of a range, one full object name a line.
func verbRange() Verb {
	return Verb{
		Name:    "range-commits",
		Args:    append(words("rev-list", "--end-of-options"), Joined("^", OID()), Slot(OID()), Word("--")),
		Max:     maxListing,
		Objects: true,
	}
}

// verbCommits prints each commit named on stdin as its object stores it: git log re-codes a message
// from the encoding its header names and cuts it at a NUL, so a message is read here, never from
// log.
func verbCommits() Verb {
	return Verb{Name: "commit-objects", Args: words("cat-file", "--batch"), Max: maxListing, Objects: true, Stdin: true}
}

// verbWork prints the object name of each work tree file named on stdin, its bytes hashed as they
// are. --no-filters reads no attribute for a path, so no end-of-line conversion and no clean
// program the repository names runs, and with no -w nothing is written. hash-object is off the
// read list, as every subcommand is until it is shown to read, so it runs with Writes, and
// WorkObjects hands it an empty hooks folder of its own: it is held to the rules of a writing verb,
// and no list grows for it. hash-object without -w fires no hook event, so it is noHook: it runs
// without the hook read, on every git Ready passes.
func verbWork() Verb {
	return Verb{Name: "work-objects", Args: words("hash-object", "--no-filters", "--stdin-paths"), Max: maxListing, Stdin: true, Writes: true, noHook: true}
}
