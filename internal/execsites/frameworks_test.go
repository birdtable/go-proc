package execsites

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	// frameworkFile is the one file of the module that reaches a framework of Apple's.
	frameworkFile = "screen/libc_darwin.go"
	// screenPackage is that file's package, which no other package of the module imports.
	screenPackage = "github.com/birdtable/go-proc/screen"
)

// frameworkNames is each string of frameworkFile with no space in it, sorted: the two frameworks it
// opens, each function it looks up there by dlsym, and the registry's names and keys it reads. A
// session's account name and ids, kCGSSessionUserNameKey and kCGSSessionUserIDKey among them, are
// not here, and no function that starts a program is.
func frameworkNames() []string {
	return []string{
		"/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation",
		"/System/Library/Frameworks/IOKit.framework/Versions/A/IOKit",
		"CFArrayGetCount", "CFArrayGetTypeID", "CFArrayGetValueAtIndex",
		"CFBooleanGetTypeID", "CFBooleanGetValue",
		"CFDictionaryGetTypeID", "CFDictionaryGetValue",
		"CFGetTypeID", "CFNumberGetTypeID", "CFNumberGetValue", "CFRelease", "CFStringCreateWithCString",
		"CGSSessionScreenIsLocked",
		"HIDIdleTime",
		"IOConsoleLocked", "IOConsoleUsers",
		"IOHIDSystem",
		"IOObjectRelease", "IORegistryEntryCreateCFProperty", "IORegistryGetRootEntry",
		"IOServiceGetMatchingService", "IOServiceMatching",
		"kCGSSessionOnConsoleKey", "kCGSessionLoginDoneKey",
	}
}

// screenNames is each non-test Go file of package screen, to each string it may have that could be a
// name. What frameworkFile reaches by dlsym, any file of its package can reach through it, so each
// file is held: the Windows one to the two calls it finds by name, and the others to none.
func screenNames() map[string][]string {
	return map[string][]string{
		"screen/desktop.go":       nil,
		frameworkFile:             frameworkNames(),
		"screen/registry.go":      nil,
		"screen/screen.go":        nil,
		"screen/screen_darwin.go": nil,
		"screen/screen_other.go":  nil,
		"screen/screen_windows.go": {
			"GetLastInputInfo", "WTSQuerySessionInformationW", "user32.dll", "wtsapi32.dll",
		},
	}
}

// screenStrays is each name in a non-test Go file of screen beneath top that screenNames does not give
// that file, a file it does not know among them, as "<file> <name>", in the order of the files.
func screenStrays(top string) ([]string, error) {
	files, err := goFiles(top, false)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, rel := range files {
		if !strings.HasPrefix(rel, "screen/") {
			continue
		}
		got, err := names(filepath.Join(top, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		more, _ := extra(got, screenNames()[rel])
		for _, name := range more {
			out = append(out, rel+" "+name)
		}
	}
	return out, nil
}

// eachString gives do every string of the Go file at path but its imports' paths, unquoted, with
// its line.
func eachString(path string, do func(text string, line int)) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("strings of %s: %w", path, err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.BasicLit:
			if n.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(n.Value)
			if err != nil {
				text = n.Value
			}
			do(text, fset.Position(n.Pos()).Line)
		}
		return true
	})
	return nil
}

// names is each string of the Go file at path that could name a function, a library or a key, one
// with no space in it or one that begins with "/", sorted, each once.
func names(path string) ([]string, error) {
	var out []string
	err := eachString(path, func(text string, _ int) {
		if text != "" && (!strings.Contains(text, " ") || strings.HasPrefix(text, "/")) {
			out = append(out, text)
		}
	})
	slices.Sort(out)
	return slices.Compact(out), err
}

// frameworkUses is each place in the module's Go files beneath top, test files included, that
// reaches a framework of Apple's or the package that does: a string or a //go:cgo_import_dynamic
// that names IOKit, CoreFoundation or any .framework, outside frameworkFile and this package, and an
// import of screenPackage outside its own folder. Each is "<file> <what>", in the order of the files.
func frameworkUses(top string) ([]string, error) {
	files, err := goFiles(top, true)
	if err != nil {
		return nil, err
	}
	named := func(text string) bool {
		return strings.Contains(text, "IOKit") || strings.Contains(text, "CoreFoundation") || strings.Contains(text, ".framework")
	}
	var out []string
	for _, rel := range files {
		path := filepath.Join(top, filepath.FromSlash(rel))
		if !strings.HasPrefix(rel, "screen/") {
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return nil, fmt.Errorf("imports of %s: %w", path, err)
			}
			for _, i := range f.Imports {
				if i.Path.Value == strconv.Quote(screenPackage) {
					out = append(out, rel+" imports screen")
				}
			}
		}
		if rel == frameworkFile || strings.HasPrefix(rel, "internal/execsites/") {
			continue
		}
		if err := eachString(path, func(text string, _ int) {
			if named(text) {
				out = append(out, rel+" names a framework")
			}
		}); err != nil {
			return nil, err
		}
		directives, err := fileDirectives(path)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(directives, named) {
			out = append(out, rel+" imports from a framework")
		}
	}
	return out, nil
}

// TestOnlyScreenReachesAFrameworkAndLooksUpOnlyItsOwnNames: each non-test Go file of screen holds
// exactly the names screenNames gives it, and no other Go file of the module, test files included,
// names IOKit, CoreFoundation or another framework, or imports package screen. In a scratch tree,
// posix_spawn, the key of a session's account name and a path are each red in screen/libc_darwin.go,
// in screen/registry.go, which has no name of its own, and in a file screenNames does not know.
//
// What it costs when this fails: dlsym finds any function of the process by its name, so screen makes
// an exec no other row lists, or reads who is logged in, or a second package takes up Apple's
// frameworks with no ruling.
func TestOnlyScreenReachesAFrameworkAndLooksUpOnlyItsOwnNames(t *testing.T) {
	t.Parallel()
	strays, err := screenStrays(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range strays {
		t.Errorf("%s: a name screenNames does not give that file", s)
	}
	for file, want := range screenNames() {
		got, err := names(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		if _, missing := extra(got, want); len(missing) > 0 {
			t.Errorf("%s does not name %q, which screenNames gives it", file, missing)
		}
	}
	uses, err := frameworkUses(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range uses {
		t.Errorf("%s: package screen alone reaches Apple's frameworks, and no package of the module imports it", s)
	}
	for _, name := range []string{"posix_spawn", "kCGSSessionUserNameKey", "/tmp/a library"} {
		for _, file := range []string{frameworkFile, "screen/registry.go", "screen/planted.go"} {
			top := t.TempDir()
			plant(t, top, file, "package screen\n\nvar planted = \""+name+"\"\n")
			got, err := screenStrays(top)
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{file + " " + name}; !slices.Equal(got, want) {
				t.Errorf("%q planted in %s is listed as %q; want %q", name, file, got, want)
			}
		}
	}
}

// TestAPlantedFrameworkIsListedByItsFile: in a scratch tree, a file of another package that names
// IOKit in a string, one that imports from CoreFoundation by //go:cgo_import_dynamic, and one that
// imports screen are each listed, a test file among them. Not listed: screen's own file, a comment
// that names IOKit, and a plant in testdata.
//
// What it costs when this fails: the row over the real tree passes a second package that calls IOKit.
func TestAPlantedFrameworkIsListedByItsFile(t *testing.T) {
	t.Parallel()
	top := t.TempDir()
	plant(t, top, frameworkFile, "package screen\n\nvar lib = \"IOKit\"\n")
	plant(t, top, "load/a.go", "package load\n\nvar lib = \"/System/Library/Frameworks/IOKit.framework/IOKit\"\n")
	plant(t, top, "load/b_test.go", "package load\n\n//go:cgo_import_dynamic cf_CFRelease CFRelease \"/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation\"\n")
	plant(t, top, "load/c.go", "package load\n\nimport _ \""+screenPackage+"\"\n")
	plant(t, top, "load/d.go", "// Package load says nothing of IOKit in its code.\npackage load\n")
	plant(t, top, "load/testdata/e.go", "package e\n\nvar lib = \"IOKit\"\n")
	got, err := frameworkUses(top)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"load/a.go names a framework", "load/b_test.go imports from a framework", "load/c.go imports screen"}
	if !slices.Equal(got, want) {
		t.Errorf("the framework uses are %q; want %q", got, want)
	}
}
