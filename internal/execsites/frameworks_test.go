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

// TestOnlyScreenReachesAFrameworkAndLooksUpOnlyItsOwnNames: screen/libc_darwin.go holds exactly the
// names frameworkNames gives, and no other Go file of the module, test files included, names IOKit,
// CoreFoundation or another framework, or imports package screen. A copy that looks up posix_spawn
// besides, or reads a session's account name, is red.
//
// What it costs when this fails: dlsym finds any function of the process by its name, so screen makes
// an exec no other row lists, or reads who is logged in, or a second package takes up Apple's
// frameworks with no ruling.
func TestOnlyScreenReachesAFrameworkAndLooksUpOnlyItsOwnNames(t *testing.T) {
	t.Parallel()
	path := filepath.Join(root, filepath.FromSlash(frameworkFile))
	got, err := names(path)
	if err != nil {
		t.Fatal(err)
	}
	more, missing := extra(got, frameworkNames())
	if len(more) > 0 || len(missing) > 0 {
		t.Errorf("%s names %q, which frameworkNames does not hold, and not %q, which it does", frameworkFile, more, missing)
	}
	uses, err := frameworkUses(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range uses {
		t.Errorf("%s: package screen alone reaches Apple's frameworks, and no package of the module imports it", s)
	}
	for _, name := range []string{"posix_spawn", "kCGSSessionUserNameKey", "/tmp/a library"} {
		top := t.TempDir()
		plant(t, top, frameworkFile, "package screen\n\nvar planted = \""+name+"\"\n")
		got, err := names(filepath.Join(top, filepath.FromSlash(frameworkFile)))
		if err != nil {
			t.Fatal(err)
		}
		if more, _ := extra(got, frameworkNames()); !slices.Equal(more, []string{name}) {
			t.Errorf("a planted %q is listed as %q", name, more)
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
