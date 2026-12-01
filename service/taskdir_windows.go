//go:build windows

package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows" //nolint:depguard // arch.ports.23: a folder made with a security descriptor of its own, held, written, read back and removed by its handle, is x/sys's calls alone
)

const (
	// taskDirTries is how many names makeTaskFolder tries before it gives up, each 8 random bytes:
	// a second try is met only when something of that name is already there.
	taskDirTries = 8
	// fileAddSubdirectory is FILE_ADD_SUBDIRECTORY of winnt.h, the right to make a folder in a
	// folder, which x/sys does not name.
	fileAddSubdirectory = 0x4
	// fileAllAccess is FILE_ALL_ACCESS of winnt.h, the mask SDDL's FA names.
	fileAllAccess windows.ACCESS_MASK = 0x1F01FF
	shareAll                          = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// pathLen is the longest path, in UTF-16 units, the folder's path is read into.
	pathLen = windows.MAX_LONG_PATH
)

// errTaskFolderOpen is the reason an install is refused when the folder it made does not read back
// as taskDirSD made it.
var errTaskFolderOpen = errors.New("the task's folder does not read back as it was made, its owner and a protected DACL that allows those it was made for alone, as on a file system that keeps no ACLs, so another account or token could reach task.xml")

// errTaskRootRemote is the reason an install is refused when the temp folder the task's folder
// would be made in is on a remote volume.
var errTaskRootRemote = errors.New("the temp folder for the task's folder is on a remote volume, whose server may answer the read-back of its descriptor as it likes and give schtasks another task.xml")

// taskSeams are nil but in a test of the package, and taken only under testing.Testing(): folderSD
// stands in for the descriptor read back from a made task folder, rootPath for the temp folder's
// path read back by its handle, and removing runs as the folder is removed, while it is still held.
type taskSeams struct {
	folderSD func() (*windows.SECURITY_DESCRIPTOR, error)
	rootPath func() string
	removing func(dir string)
}

// taskGrants is who a task's folder and its task.xml are owned by and grant full access, in the
// order their DACL lists them, for a caller that is elevated or not, whatever the task's scope: it
// is the caller's token that runs schtasks on the file. One that is not elevated has its user,
// whatever owner the token would give. An elevated one has the Administrators group, and it and
// SYSTEM: under UAC the same user's token that is not elevated has the same user SID and holds
// Administrators deny-only, so it may neither write task.xml nor rewrite its DACL before the
// elevated schtasks reads it, for a System task or a User one.
func taskGrants(elevated bool, user *windows.SID) (owner *windows.SID, grants []*windows.SID, err error) {
	if !elevated {
		return user, []*windows.SID{user}, nil
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, nil, err
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	return admins, []*windows.SID{admins, system}, err
}

// taskDirSD is the descriptor a task's folder and its task.xml are made with: its owner is owner,
// and its DACL, protected from the temp folder's, grants each of grants full access.
func taskDirSD(owner *windows.SID, grants []*windows.SID) (*windows.SECURITY_DESCRIPTOR, error) {
	var b strings.Builder
	b.WriteString("O:" + owner.String() + "D:P")
	for _, g := range grants {
		b.WriteString("(A;OICI;FA;;;" + g.String() + ")")
	}
	return windows.SecurityDescriptorFromString(b.String())
}

// taskFolder is the folder one task's XML is written in, held by a handle that shares no delete from
// its making to its removal, so no account may rename or remove it meanwhile.
type taskFolder struct {
	dir   string                       // its path as the handle names it, through no junction or link
	h     windows.Handle               // the folder, open for listing, its descriptor and its delete
	sd    *windows.SECURITY_DESCRIPTOR // taskDirSD for the caller and this process's user
	seams taskSeams
}

// taskRoots is the temp folders, in order, a task's folder is made in the first of that opens. An
// elevated caller's are the system's, SystemTemp where Windows has it and then the Windows folder's
// Temp: the TMP and TEMP os.TempDir reads are the user's own, which the same user's token that is
// not elevated may set, and so name a folder it may rename or a share whose server it runs. A caller
// that is not elevated has os.TempDir, its own.
func taskRoots(elevated bool) ([]string, error) {
	if !elevated {
		return []string{os.TempDir()}, nil
	}
	win, err := windows.GetSystemWindowsDirectory()
	return []string{filepath.Join(win, "SystemTemp"), filepath.Join(win, "Temp")}, err
}

// openTaskRoot opens the first of roots there is and the caller may make a folder in, and gives
// its path.
func openTaskRoot(roots []string) (windows.Handle, string, error) {
	for i, root := range roots {
		rp, err := windows.UTF16PtrFromString(root)
		if err != nil {
			return 0, root, err
		}
		rh, err := windows.CreateFile(rp, windows.FILE_TRAVERSE|fileAddSubdirectory|windows.SYNCHRONIZE, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err == nil || i == len(roots)-1 || !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PATH_NOT_FOUND) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return rh, root, err
		}
	}
	return 0, "", errors.New("no temp folder for the task's folder")
}

// makeTaskFolder makes a new folder, task- and 16 random hex digits, in the temp folder taskRoots
// gives the caller, with taskDirSD for the caller, elevated or not, and this process's user
// (taskGrants), and holds it. A temp folder on a remote volume is refused (errTaskRootRemote). The
// descriptor is the folder's from the call that makes it, so nothing of the temp folder's grants is
// on it; it is read back by the handle, and a folder that does not keep it is removed and refused
// (errTaskFolderOpen). Its path is the one the handle names, so a temp folder that is a junction,
// which its own grants may let another account point elsewhere, is not on the path schtasks reads.
func makeTaskFolder(hst host) (f *taskFolder, err error) {
	var seams taskSeams
	if testing.Testing() {
		seams = hst.task
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("this process's user could not be read: %w", err)
	}
	owner, grants, err := taskGrants(hst.admin, u.User.Sid)
	if err != nil {
		return nil, err
	}
	sd, err := taskDirSD(owner, grants)
	if err != nil {
		return nil, err
	}
	roots, err := taskRoots(hst.admin)
	if err != nil {
		return nil, err
	}
	rh, root, err := openTaskRoot(roots)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: root, Err: err}
	}
	defer func() {
		if cerr := windows.CloseHandle(rh); cerr != nil && err == nil {
			err, f = errors.Join(cerr, f.remove()), nil
		}
	}()
	final, err := finalPath(rh)
	if seams.rootPath != nil {
		final = seams.rootPath()
	}
	if err != nil {
		return nil, err
	}
	if remote(final) {
		return nil, fmt.Errorf("%s: %w", final, errTaskRootRemote)
	}
	for range taskDirTries {
		var b [8]byte
		_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error: it ends the program when it cannot read
		name := "task-" + hex.EncodeToString(b[:])
		h, err := ntCreate(rh, name, sd, ntOpen{
			access: windows.FILE_LIST_DIRECTORY | windows.DELETE | windows.READ_CONTROL | windows.SYNCHRONIZE,
			share:  windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE, disposition: windows.FILE_CREATE, options: windows.FILE_DIRECTORY_FILE,
		})
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			continue
		}
		if err != nil {
			return nil, &os.PathError{Op: "mkdir", Path: filepath.Join(root, name), Err: err}
		}
		f = &taskFolder{h: h, sd: sd, seams: seams}
		if err := f.check(owner, grants); err != nil {
			return nil, errors.Join(err, f.remove())
		}
		return f, nil
	}
	return nil, fmt.Errorf("%d names in %s were each taken", taskDirTries, root)
}

// check reads the folder's path and its descriptor back by its handle. The path keeps its \\?\, so
// no Win32 rule of names, as a trailing dot or space dropped, turns it to another folder.
func (f *taskFolder) check(owner *windows.SID, grants []*windows.SID) (err error) {
	if f.dir, err = finalPath(f.h); err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(f.h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if f.seams.folderSD != nil {
		sd, err = f.seams.folderSD()
	}
	if err != nil {
		return err
	}
	if !heldBy(sd, owner, grants) {
		return errTaskFolderOpen
	}
	return nil
}

// finalPath is the path of the folder h holds, as the handle names it, through no junction or link.
func finalPath(h windows.Handle) (string, error) {
	buf := make([]uint16, pathLen)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], pathLen, 0)
	if err != nil || n >= pathLen {
		return "", errors.Join(errors.New("a folder's path could not be read from its handle"), err)
	}
	return windows.UTF16ToString(buf[:n]), nil
}

// remote says whether the path a handle names, \\?\ and then a drive or UNC, is on another
// computer's volume: a share, or a drive letter mapped to one, which the handle names by its share.
func remote(final string) bool {
	return len(final) >= 8 && strings.EqualFold(final[:8], `\\?\UNC\`)
}

// heldBy is whether sd's owner is owner and its DACL is protected and, in order, one ACE for each of
// grants that allows it full access, and no other.
func heldBy(sd *windows.SECURITY_DESCRIPTOR, owner *windows.SID, grants []*windows.SID) bool {
	o, _, err := sd.Owner()
	if err != nil || o == nil || !o.Equals(owner) {
		return false
	}
	if ctl, _, err := sd.Control(); err != nil || ctl&windows.SE_DACL_PROTECTED == 0 {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || int(acl.AceCount) != len(grants) {
		return false
	}
	var i uint32
	for _, g := range grants {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil {
			return false
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) //nolint:gosec // G103: the ACE's SID starts at SidStart, as the struct Windows defines it
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != fileAllAccess || !sid.Equals(g) {
			return false
		}
		i++
	}
	return true
}

// write makes the file name in the folder, by its handle and with the folder's descriptor, so its
// owner is pinned as the folder's is, and writes b to it: something of that name already there
// fails it (fs.ErrExist).
func (f *taskFolder) write(name string, b []byte) error {
	fh, err := ntCreate(f.h, name, f.sd, ntOpen{
		access: windows.FILE_GENERIC_WRITE, share: windows.FILE_SHARE_READ, disposition: windows.FILE_CREATE, options: windows.FILE_NON_DIRECTORY_FILE,
	})
	if err != nil {
		return err
	}
	var n uint32
	err = windows.WriteFile(fh, b, &n, nil)
	if err == nil && int(n) != len(b) {
		err = io.ErrShortWrite
	}
	return errors.Join(err, windows.CloseHandle(fh))
}

// remove deletes task.xml and the folder by its handle, then lets the folder go, so no path is
// resolved after the hold ends. Anything else in the folder, which only the user's own programs could
// put there, fails it and leaves the folder.
func (f *taskFolder) remove() error {
	fh, err := ntCreate(f.h, "task.xml", nil, ntOpen{
		access: windows.DELETE | windows.SYNCHRONIZE, share: shareAll, disposition: windows.FILE_OPEN, options: windows.FILE_OPEN_REPARSE_POINT,
	})
	if err == nil {
		err = errors.Join(dispose(fh), windows.CloseHandle(fh))
	} else if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		err = nil
	}
	if f.seams.removing != nil {
		f.seams.removing(f.dir)
	}
	return errors.Join(err, dispose(f.h), windows.CloseHandle(f.h))
}

// dispose marks what h holds for deletion, its name gone at once (POSIX semantics) though another
// handle, as a scanner's, has it open; a file system without them deletes it at its last close.
func dispose(h windows.Handle) error {
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS | windows.FILE_DISPOSITION_IGNORE_READONLY_ATTRIBUTE)
	err := windows.SetFileInformationByHandle(h, windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&flags)), 4) //nolint:gosec // G103: FILE_DISPOSITION_INFO_EX is its one ULONG of flags
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
		deleteFile := uint8(1) // FILE_DISPOSITION_INFO, whose one field is the BOOLEAN DeleteFile
		err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &deleteFile, 1)
	}
	return err
}

// ntOpen is how ntCreate opens or makes a name: NtCreateFile's access, share, disposition and
// options.
type ntOpen struct{ access, share, disposition, options uint32 }

// ntCreate opens or makes name in the folder root holds, by NtCreateFile relative to that handle, so
// no path above it is read again; sd, when not nil, is what a made object takes. An NTSTATUS comes
// back as the Win32 error it maps to, so a name already there is fs.ErrExist.
func ntCreate(root windows.Handle, name string, sd *windows.SECURITY_DESCRIPTOR, o ntOpen) (windows.Handle, error) {
	n, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: root, ObjectName: n, Attributes: windows.OBJ_CASE_INSENSITIVE, SecurityDescriptor: sd}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, o.access, &oa, &iosb, nil, 0, o.share, o.disposition, o.options|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	runtime.KeepAlive(sd)
	runtime.KeepAlive(n)
	if st, ok := errors.AsType[windows.NTStatus](err); ok {
		return 0, st.Errno()
	}
	return h, err
}
