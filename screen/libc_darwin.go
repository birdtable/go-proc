//go:build darwin

package screen

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall" //nolint:depguard // arch.ports.23: syscall6, linked by name to call libSystem's dlopen and dlsym, and IOKit through them, with no cgo, as proc/libc_darwin.go does
	"unsafe"
)

// screen reads the I/O Registry through Apple's IOKit and CoreFoundation, with no cgo. It is the one
// package of the module that does, and this its one file: internal/execsites holds it to that, to
// the directives below, and to the names load looks up.
//
// Only dlopen and dlsym are imported, from libSystem, as memory/libc_darwin.go imports its
// functions. The two frameworks are opened as the first Read needs them. A
// //go:cgo_import_dynamic from a framework would do in a build that links by itself, but one that
// links with clang, as a program with cgo does, also needs the framework named to the linker, which
// a package outside the standard library can't do with no cgo.

//go:linkname syscall6 syscall.syscall6
func syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno) //nolint:revive // argument-limit: syscall's own signature, which the link must match

//go:cgo_import_dynamic libc_dlopen dlopen "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"

// The trampolines' addresses, each set by its DATA line in libc_darwin_$GOARCH.s.
var dlopenAddr, dlsymAddr uintptr //nolint:gochecknoglobals // set by the assembly's DATA lines, the libc functions' trampolines

const (
	rtldLazyLocal = 0x1 | 0x4  // <dlfcn.h>'s RTLD_LAZY and RTLD_LOCAL
	encodingUTF8  = 0x08000100 // CFString.h's kCFStringEncodingUTF8
	numberSInt64  = 4          // CFNumber.h's kCFNumberSInt64Type
)

// frameworks is the address of each function called. A CF or IOKit object is held as a uintptr: it
// is the system's memory, which Go's collector neither moves nor frees.
type frameworks struct {
	rootEntry, serviceMatching, matchingService, createProperty, objectRelease uintptr

	stringCreate, release, typeID, booleanType, booleanValue uintptr
	numberType, numberValue, arrayType, arrayCount, arrayAt  uintptr
	dictionaryType, dictionaryValue                          uintptr
}

// load opens the two frameworks once, and looks up each function by name. A macOS that has one no
// longer makes both answers Unread, and the program still starts.
var load = sync.OnceValues(func() (*frameworks, error) { //nolint:gochecknoglobals // opened once per process
	const (
		ioKit          = "/System/Library/Frameworks/IOKit.framework/Versions/A/IOKit"
		coreFoundation = "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"
	)
	f := &frameworks{}
	for _, lib := range []struct {
		path  string
		names map[string]*uintptr
	}{
		{ioKit, map[string]*uintptr{
			"IORegistryGetRootEntry":          &f.rootEntry,
			"IOServiceMatching":               &f.serviceMatching,
			"IOServiceGetMatchingService":     &f.matchingService,
			"IORegistryEntryCreateCFProperty": &f.createProperty,
			"IOObjectRelease":                 &f.objectRelease,
		}},
		{coreFoundation, map[string]*uintptr{
			"CFStringCreateWithCString": &f.stringCreate,
			"CFRelease":                 &f.release,
			"CFGetTypeID":               &f.typeID,
			"CFBooleanGetTypeID":        &f.booleanType,
			"CFBooleanGetValue":         &f.booleanValue,
			"CFNumberGetTypeID":         &f.numberType,
			"CFNumberGetValue":          &f.numberValue,
			"CFArrayGetTypeID":          &f.arrayType,
			"CFArrayGetCount":           &f.arrayCount,
			"CFArrayGetValueAtIndex":    &f.arrayAt,
			"CFDictionaryGetTypeID":     &f.dictionaryType,
			"CFDictionaryGetValue":      &f.dictionaryValue,
		}},
	} {
		handle := withText(dlopenAddr, lib.path, rtldLazyLocal)
		if handle == 0 {
			return nil, fmt.Errorf("dlopen can't open %s", lib.path)
		}
		for name, addr := range lib.names {
			p, err := syscall.BytePtrFromString(name)
			if err != nil {
				return nil, fmt.Errorf("dlsym of %q: %w", name, err)
			}
			// dlsym takes the name by address (G103), and gives no errno.
			*addr, _, _ = syscall6(dlsymAddr, handle, uintptr(unsafe.Pointer(p)), 0, 0, 0, 0) //nolint:errcheck,gosec // see above
			runtime.KeepAlive(p)
			if *addr == 0 {
				return nil, fmt.Errorf("%s has no %s", lib.path, name)
			}
		}
	}
	return f, nil
})

// call is what the C function at fn gives for a1 to a4, none of them an address of Go's memory.
func call(fn, a1, a2, a3, a4 uintptr) uintptr {
	// None of the functions called sets errno.
	r, _, _ := syscall6(fn, a1, a2, a3, a4, 0, 0) //nolint:errcheck // see above
	return r
}

// withText is what the C function at fn gives for text, as a C string, and a2. It is 0 for a text
// with a NUL in it, which no caller here has.
func withText(fn uintptr, text string, a2 uintptr) uintptr {
	p, err := syscall.BytePtrFromString(text)
	if err != nil {
		return 0
	}
	// The function reads the text by its address (G103), and keeps no hold of it.
	r, _, _ := syscall6(fn, uintptr(unsafe.Pointer(p)), a2, 0, 0, 0, 0) //nolint:errcheck,gosec // see above
	runtime.KeepAlive(p)
	return r
}

// withKey runs do with key as a CFString.
func (f *frameworks) withKey(key string, do func(cfKey uintptr) uintptr) (uintptr, error) {
	p, err := syscall.BytePtrFromString(key)
	if err != nil {
		return 0, fmt.Errorf("the key %q: %w", key, err)
	}
	// CFStringCreateWithCString copies the text it is given by address (G103).
	k, _, _ := syscall6(f.stringCreate, 0, uintptr(unsafe.Pointer(p)), encodingUTF8, 0, 0, 0) //nolint:errcheck,gosec // see above
	runtime.KeepAlive(p)
	if k == 0 {
		return 0, fmt.Errorf("CoreFoundation makes no string of %s", key)
	}
	defer call(f.release, k, 0, 0, 0)
	return do(k), nil
}

// property is the registry entry's property key, 0 where it has none. The caller releases it.
func (f *frameworks) property(entry uint32, key string) (uintptr, error) {
	return f.withKey(key, func(k uintptr) uintptr {
		return call(f.createProperty, uintptr(entry), k, 0, 0)
	})
}

// propertyValue is the registry entry's property key as a value.
func (f *frameworks) propertyValue(entry uint32, key string) (value, error) {
	ref, err := f.property(entry, key)
	if err != nil || ref == 0 {
		return value{}, err
	}
	defer call(f.release, ref, 0, 0, 0)
	return f.value(ref), nil
}

// is says whether the CF object ref is of the type typeOf gives.
func (f *frameworks) is(ref, typeOf uintptr) bool {
	return call(f.typeID, ref, 0, 0, 0) == call(typeOf, 0, 0, 0, 0)
}

// value is the CF object ref as an answer needs it; 0 is an absent one. A C Boolean is one byte, and
// the rest of the register is not its own.
func (f *frameworks) value(ref uintptr) value {
	switch {
	case ref == 0:
		return value{}
	case f.is(ref, f.booleanType):
		return value{kind: boolean, yes: uint8(call(f.booleanValue, ref, 0, 0, 0)) != 0} //nolint:gosec // G115: a C Boolean's one byte
	case f.is(ref, f.numberType):
		n := new(int64)
		// CFNumberGetValue fills n by its address (G103), and gives false where it does not fit.
		ok, _, _ := syscall6(f.numberValue, ref, numberSInt64, uintptr(unsafe.Pointer(n)), 0, 0, 0) //nolint:errcheck,gosec // see above
		runtime.KeepAlive(n)
		if uint8(ok) != 0 { //nolint:gosec // G115: a C Boolean's one byte
			return value{kind: number, n: *n}
		}
	}
	return value{kind: otherKind}
}

// readRegistry reads what the two answers need, and no other key.
func readRegistry() registry {
	f, err := load()
	if err != nil {
		return registry{sessionsErr: err, idleErr: err}
	}
	var r registry
	r.sessions, r.flag, r.sessionsErr = f.console()
	r.idle, r.idleErr = f.idle()
	return r
}

// console is IOConsoleUsers' sessions, and then IOConsoleLocked, both of the registry's root.
func (f *frameworks) console() ([]session, value, error) {
	root := uint32(call(f.rootEntry, 0, 0, 0, 0)) //nolint:gosec // G115: a mach_port_t
	if root == 0 {
		return nil, value{}, errors.New("IOKit gives no registry root")
	}
	defer call(f.objectRelease, uintptr(root), 0, 0, 0)
	users, err := f.property(root, "IOConsoleUsers")
	if err != nil {
		return nil, value{}, err
	}
	if users == 0 {
		return nil, value{}, errors.New("the registry's root has no IOConsoleUsers")
	}
	defer call(f.release, users, 0, 0, 0)
	sessions, err := f.sessions(users)
	if err != nil {
		return nil, value{}, err
	}
	flag, err := f.propertyValue(root, "IOConsoleLocked")
	return sessions, flag, err
}

// sessions is each entry of users, by the three keys session has. An entry's account name and ids
// are in the same dictionary, and are not asked for.
func (f *frameworks) sessions(users uintptr) ([]session, error) {
	if !f.is(users, f.arrayType) {
		return nil, errors.New("IOConsoleUsers is no array")
	}
	var out []session
	for i := range call(f.arrayCount, users, 0, 0, 0) {
		entry := call(f.arrayAt, users, i, 0, 0)
		if entry == 0 || !f.is(entry, f.dictionaryType) {
			return nil, errors.New("IOConsoleUsers has an entry that is no dictionary")
		}
		var s session
		for key, to := range map[string]*value{
			"kCGSSessionOnConsoleKey":  &s.onConsole,
			"kCGSessionLoginDoneKey":   &s.loginDone,
			"CGSSessionScreenIsLocked": &s.locked,
		} {
			// The dictionary keeps its hold of what it gives.
			ref, err := f.withKey(key, func(k uintptr) uintptr { return call(f.dictionaryValue, entry, k, 0, 0) })
			if err != nil {
				return nil, err
			}
			*to = f.value(ref)
		}
		out = append(out, s)
	}
	return out, nil
}

// idle is IOHIDSystem's HIDIdleTime.
func (f *frameworks) idle() (value, error) {
	matching := withText(f.serviceMatching, "IOHIDSystem", 0)
	if matching == 0 {
		return value{}, errors.New("IOKit makes no matching dictionary for IOHIDSystem")
	}
	// IOServiceGetMatchingService releases the dictionary itself.
	service := uint32(call(f.matchingService, 0, matching, 0, 0)) //nolint:gosec // G115: an io_service_t
	if service == 0 {
		return value{}, errors.New("the registry has no IOHIDSystem")
	}
	defer call(f.objectRelease, uintptr(service), 0, 0, 0)
	return f.propertyValue(service, "HIDIdleTime")
}
