package hookfiles

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// root is the module's root, two folders up from this package's.
const root = "../.."

// hook is the one hook the folder holds, by its name.
const hook = "pre-push"

// plant is what a row of TestStraysRefuses puts in its hooks folder: regular files, folders, and
// links to a regular file outside it, each by name.
type plant struct {
	files   []string
	folders []string
	links   []string
}

// row is one case of TestStraysRefuses: the folder it plants, and the entries strays must name.
type row struct {
	name  string
	plant plant
	want  []string
}

// strays is each entry of dir that git could run as a hook, or that holds a place a hook could take,
// other than hook as a regular file, as "<name> (<kind>)", in the folder's order, with "pre-push
// (missing)" where hook is gone. An entry is read by Lstat, so a link is a link, whatever it points
// at.
func strays(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	named := false
	for _, e := range entries {
		kind := "file"
		switch t := e.Type(); {
		case t.IsDir():
			kind = "folder"
		case t&os.ModeSymlink != 0:
			kind = "link"
		case !t.IsRegular():
			kind = "special"
		}
		if e.Name() == hook {
			named = true
			if kind == "file" {
				continue
			}
		}
		out = append(out, e.Name()+" ("+kind+")")
	}
	if !named {
		out = append(out, hook+" (missing)")
	}
	return out, nil
}

// TestHooksHoldPrePushAlone lists the module's hooks folder as the checkout has it and wants pre-push
// alone, a regular file.
func TestHooksHoldPrePushAlone(t *testing.T) {
	t.Parallel()
	got, err := strays(filepath.Join(root, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("hooks/ holds more than %s as a regular file: %q. git runs each hook in hooks/ from the "+
			"checked-out tree in every clone where task hooks ran, so a hook added here runs on checkout, "+
			"merge or rebase; go-proc keeps %s alone", hook, got, hook)
	}
}

// TestStraysRefuses plants a hooks folder for each row and wants strays to name exactly the entries
// the row lists: each hook git runs on checkout, merge, rebase or commit, a dotfile, a folder and a
// pre-push that is gone or a folder are each red, and pre-push alone is not. linkRows adds the link
// row on each system where it can be planted.
func TestStraysRefuses(t *testing.T) {
	t.Parallel()
	rows := []row{
		{"pre-push alone", plant{files: []string{hook}}, nil},
		{"post-checkout", plant{files: []string{hook, "post-checkout"}}, []string{"post-checkout (file)"}},
		{"post-merge", plant{files: []string{hook, "post-merge"}}, []string{"post-merge (file)"}},
		{"post-rewrite", plant{files: []string{hook, "post-rewrite"}}, []string{"post-rewrite (file)"}},
		{"pre-commit", plant{files: []string{hook, "pre-commit"}}, []string{"pre-commit (file)"}},
		{"a name in another case", plant{files: []string{hook, "Post-Checkout"}}, []string{"Post-Checkout (file)"}},
		{"a dotfile", plant{files: []string{hook, ".post-checkout"}}, []string{".post-checkout (file)"}},
		{"a folder", plant{files: []string{hook}, folders: []string{"post-checkout"}}, []string{"post-checkout (folder)"}},
		{"pre-push gone", plant{files: []string{"post-checkout"}}, []string{"post-checkout (file)", hook + " (missing)"}},
		{"pre-push a folder", plant{folders: []string{hook}}, []string{hook + " (folder)"}},
		{"empty", plant{}, []string{hook + " (missing)"}},
	}
	rows = append(rows, linkRows()...)
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, name := range r.plant.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range r.plant.folders {
				if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range r.plant.links {
				target := filepath.Join(t.TempDir(), "elsewhere")
				if err := os.WriteFile(target, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
			got, err := strays(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, r.want) {
				t.Errorf("strays = %q, want %q", got, r.want)
			}
		})
	}
}
