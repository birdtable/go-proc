// Package homevars is the one list of the variables each system reads for the person's home,
// configuration, cache, state and temp folders: proc.HomeEnv points a child's at a folder of the
// caller's, and proc.TempEnv its temp folder at one, from this list alone. testkit keeps its own list for the isolate its Main
// makes, and a proc test fails when the two differ. It imports the standard library
// only.
package homevars

import (
	"path/filepath"
	"slices"
	"strings"
)

// Folders is each variable a program on goos reads for the person's home, configuration, cache,
// state or temp folder, each naming one folder, in a fixed order. On every system: HOME, the five
// XDG_ folders, which git reads on every system, and TMPDIR, TMP and TEMP, which a portable runtime
// such as Python's reads on every system. On windows also USERPROFILE, APPDATA and LOCALAPPDATA,
// from which Windows and os read the home, the configuration and the cache.
func Folders(goos string) []string {
	names := []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "TMPDIR", "TMP", "TEMP"}
	if goos == "windows" {
		names = append(names, "USERPROFILE", "APPDATA", "LOCALAPPDATA")
	}
	return names
}

// Cache is the one name of Folders that names a cache folder and nothing else, on every system:
// XDG_CACHE_HOME, the XDG Base Directory spec's cache-only folder. No other name of Folders names
// a cache alone: LOCALAPPDATA, os.UserCacheDir on Windows, holds programs' local data and settings
// too, and macOS's cache folder, $HOME/Library/Caches, has no variable.
const Cache = "XDG_CACHE_HOME"

// Temp is each name of Folders(goos) that names the temp folder and nothing else, in Folders'
// order: TMPDIR, which os.TempDir reads on Unix, and TMP and TEMP, which Windows' GetTempPath2
// reads, and a portable runtime such as Python's reads on every system.
func Temp(goos string) []string {
	return slices.DeleteFunc(Folders(goos), func(k string) bool { return k != "TMPDIR" && k != "TMP" && k != "TEMP" })
}

// Halves is each variable a program on goos reads that names USERPROFILE's folder in two parts,
// none on any system but windows: HOMEDRIVE, its volume, and HOMEPATH, the rest.
func Halves(goos string) []string {
	if goos == "windows" {
		return []string{"HOMEDRIVE", "HOMEPATH"}
	}
	return nil
}

// Under is NAME=value for each of Folders on this system, each a folder of its own beneath root
// named for the variable in lower case, then each of Halves, naming USERPROFILE's. Root is taken as
// given, so a relative one gives relative values; it makes no folder.
func Under(root string) []string {
	var env []string
	profile := ""
	for _, k := range Folders(Here) {
		v := filepath.Join(root, strings.ToLower(k))
		if k == "USERPROFILE" {
			profile = v
		}
		env = append(env, k+"="+v)
	}
	if halves := Halves(Here); len(halves) == 2 {
		vol := filepath.VolumeName(profile)
		env = append(env, halves[0]+"="+vol, halves[1]+"="+profile[len(vol):])
	}
	return env
}
