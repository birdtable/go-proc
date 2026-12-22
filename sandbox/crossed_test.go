package sandbox

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

// crossedTree is a disk of the rows' own: /w, /o, /s, /t and /ro are folders, and /W is /w in other
// letters.
func crossedTree() linkFake {
	return tree(
		[]string{"/w", "/w/a", "/W", "/o", "/o/a", "/s", "/s/x", "/t", "/ro"},
		nil,
		map[string]string{
			"/w/l":    "/s",
			"/W/l":    "/s",
			"/w/back": "/w",
			"/s/y":    "/t",
			"/o/k":    "/w/l",
			"/o/dots": "../w/a/..",
			"/o/m":    "/w",
			"/ro/r":   "/s",
		},
	)
}

// macNamed is readWrite and readOnly as macOS walks them, on files.
func macNamed(t *testing.T, files linkFiles, readWrite, readOnly []string) named {
	t.Helper()
	var n named
	for _, list := range []struct {
		kind  string
		names []string
		to    *[]string
	}{{"read-write", readWrite, &n.readWrite}, {"read-only", readOnly, &n.readOnly}} {
		for _, name := range list.names {
			w, _, err := follow(files, name, 32)
			if err != nil {
				t.Fatal(err)
			}
			*list.to = append(*list.to, w.file)
			if len(w.left) > 0 {
				n.crossed = append(n.crossed, crossing{list.kind, name, w})
			}
		}
	}
	return n
}

// TestOnMacOSAFolderNamedThroughALinkOrDotsBeneathAReadWriteOneIsRefusedAndRunsNothing: a folder, of
// either list and in either order, whose name goes through a link beneath a read-write folder of the
// call, or leaves a folder beneath one by "..", in its own text or in a link's target, is ErrUsage
// naming it as the caller did, that place and its real path, and nothing is dried or run; so it is when
// the read-write folder is the one named, and when only the disk's names say the place is beneath it.
// One named through a link or a ".." beneath none, and one that leaves the read-write folder itself,
// are held.
//
// What it costs when this fails: a folder is granted that the caller did not name by its real path, or
// a caller that names one through a link outside its folders is refused.
func TestOnMacOSAFolderNamedThroughALinkOrDotsBeneathAReadWriteOneIsRefusedAndRunsNothing(t *testing.T) {
	t.Parallel()
	disk := map[string]string{"/W": "/w"}
	refused := []struct {
		claim               string
		readWrite, readOnly []string
		name, place, real   string
	}{
		{"a link on the way", []string{"/w", "/w/l/x"}, nil, "/w/l/x", "/w/l", "/s/x"},
		{"the list turned round", []string{"/w/l/x", "/w"}, nil, "/w/l/x", "/w/l", "/s/x"},
		{"a read-only folder", []string{"/w"}, []string{"/w/l/x"}, "/w/l/x", "/w/l", "/s/x"},
		{"a link as the last name", []string{"/w", "/w/l"}, nil, "/w/l", "/w/l", "/s"},
		{"a link, then one outside", []string{"/w", "/w/l/y"}, nil, "/w/l/y", "/w/l", "/t"},
		{"a link outside that leads to one", []string{"/w", "/o/k/x"}, nil, "/o/k/x", "/w/l", "/s/x"},
		{"a link to the folder it is in, alone", []string{"/w/back"}, nil, "/w/back", "/w/back", "/w"},
		{"dots, alone", []string{"/w/a/.."}, nil, "/w/a/..", "/w/a", "/w"},
		{"dots in a link's target, alone", []string{"/o/dots"}, nil, "/o/dots", "/w/a", "/w"},
		{"dots that lead outside", []string{"/w", "/w/a/../../s"}, nil, "/w/a/../../s", "/w/a", "/s"},
		{"a link in other letters", []string{"/w", "/W/l/x"}, nil, "/W/l/x", "/W/l", "/s/x"},
		{"the read-write folder in other letters", []string{"/W", "/w/l/x"}, nil, "/w/l/x", "/w/l", "/s/x"},
	}
	for _, r := range refused {
		k := &fakeKernel{names: disk}
		err := macHolding(k, macNamed(t, crossedTree(), r.readWrite, r.readOnly))
		if !errors.Is(err, ErrUsage) || errors.Is(err, ErrNoBlock) {
			t.Errorf("%s: %v; want ErrUsage, never ErrNoBlock", r.claim, err)
			continue
		}
		for _, says := range []string{`folder "` + r.name + `" is named through "` + r.place + `"`, `by its real path "` + r.real + `"`} {
			if !strings.Contains(err.Error(), says) {
				t.Errorf("%s: %v; want it to say %s", r.claim, err, says)
			}
		}
		if k.dried != nil || k.ran != nil || slices.ContainsFunc(k.calls, func(c string) bool { return c != "folderName" }) {
			t.Errorf("%s: the steps were %q, the dry run %q and the exec %q; want the names alone asked", r.claim, k.calls, k.dried, k.ran)
		}
	}
	held := []struct {
		claim               string
		readWrite, readOnly []string
	}{
		{"a link outside, alone", []string{"/o/m"}, nil},
		{"dots outside, alone", []string{"/o/a/../../w"}, nil},
		{"dots that leave the read-write folder itself", []string{"/w", "/w/../s"}, nil},
		{"a link in a read-only folder", []string{"/w", "/ro/r/x"}, []string{"/ro"}},
		{"the real path", []string{"/w", "/s/x"}, nil},
	}
	for _, r := range held {
		k := &fakeKernel{names: disk}
		if err := macHolding(k, macNamed(t, crossedTree(), r.readWrite, r.readOnly)); k.ran == nil {
			t.Errorf("%s: %v, and no exec; want the program run", r.claim, err)
		}
	}
	if len(refused) < 12 || len(held) < 5 {
		t.Fatalf("ran %d and %d rows", len(refused), len(held))
	}
}

// TestOnMacOSOneFolderNamedThroughALinkOrDotsHasItsNameAsked: one read-write folder alone, named
// through a link or a ".." outside it, whose name on the disk cannot be told, is ErrNoBlock naming the
// folder and wrapping why, and nothing is dried or run. Named by its real path, no name is asked.
//
// What it costs when this fails: a run goes on without knowing whether the way to its folder is beneath
// it, or a caller that names one folder by its real path is refused for a name the block does not need.
func TestOnMacOSOneFolderNamedThroughALinkOrDotsHasItsNameAsked(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"/o/m", "/o/a/../../w"} {
		k := &fakeKernel{fail: "folderName", failWith: fs.ErrPermission}
		err := macHolding(k, macNamed(t, crossedTree(), []string{name}, nil))
		if !errors.Is(err, ErrNoBlock) || errors.Is(err, ErrUsage) || !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), `"/w"`) {
			t.Errorf("%s: %v; want ErrNoBlock, never ErrUsage, naming /w and wrapping why", name, err)
		}
		if !slices.Equal(k.calls, []string{"folderName"}) || k.dried != nil || k.ran != nil {
			t.Errorf("%s: the steps were %q, the dry run %q and the exec %q; want the one ask and nothing after it", name, k.calls, k.dried, k.ran)
		}
	}
	k := &fakeKernel{fail: "folderName", failWith: fs.ErrPermission}
	if err := macHolding(k, macNamed(t, crossedTree(), []string{"/w"}, nil)); k.ran == nil || slices.Contains(k.calls, "folderName") {
		t.Errorf("by its real path: the steps were %q and the exec %q, %v; want no name asked and the program run", k.calls, k.ran, err)
	}
}
