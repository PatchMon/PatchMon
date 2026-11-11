//go:build windows

// Package winsec hardens Windows directories that hold agent secrets or staged
// executables, locking them to SYSTEM and Administrators so no other local user
// can read credentials or swap a payload before it runs.
package winsec

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const trustedInstallerSID = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

// privateDirSDDL: owner Administrators, protected DACL, full control for SYSTEM
// and Administrators only, inherited by everything below.
const privateDirSDDL = "O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// agentDirSDDL adds a High mandatory label, which a process below High integrity cannot set.
const agentDirSDDL = privateDirSDDL + "S:(ML;;NW;;;HI)"

const privateFileSDDL = "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)"

const (
	aceAllowed               = 0x0
	aceDenied                = 0x1
	aceAllowedCompound       = 0x4
	aceAllowedObject         = 0x5
	aceDeniedObject          = 0x6
	aceAllowedCallback       = 0x9
	aceDeniedCallback        = 0xA
	aceAllowedCallbackObject = 0xB
	aceDeniedCallbackObject  = 0xC
	aceMandatoryLabel        = 0x11
	highIntegrityRID         = 0x3000
)

const (
	fileAddFile         = 0x2
	fileAddSubdirectory = 0x4
	dirAccess           = windows.READ_CONTROL | windows.SYNCHRONIZE | windows.FILE_READ_ATTRIBUTES |
		windows.FILE_LIST_DIRECTORY | windows.FILE_TRAVERSE | fileAddFile | fileAddSubdirectory
	shareNoDelete = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
)

func untrusted(path, format string, a ...any) error {
	return &UntrustedError{Path: path, Reason: fmt.Sprintf(format, a...)}
}

func dataDir() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "PatchMon")
}

// Dir is a directory opened without following a reparse point and checked through its handle. The handle does not
// share delete access, so while it is open the directory cannot be renamed or removed.
type Dir struct {
	h    windows.Handle
	path string
}

// Path is the path the directory was opened by.
func (d *Dir) Path() string { return d.path }

// Close releases the handle.
func (d *Dir) Close() error { return windows.CloseHandle(d.h) }

// EnsureDataDir creates %ProgramData%\PatchMon for SYSTEM and Administrators with a High integrity label, or checks
// the existing one with OpenDataDir. It fails for a directory the agent must not use.
func EnsureDataDir() error {
	d, err := OpenDataDir(dataDir(), true)
	if err != nil {
		return err
	}
	return d.Close()
}

// DataDirLabelled reports whether %ProgramData%\PatchMon carries its own High integrity label. The agent never adds
// one, so an unlabelled directory was created by an installer older than the one that sets it, and only the
// installer can rebuild it.
func DataDirLabelled() (bool, error) {
	d, err := OpenDataDir(dataDir(), false)
	if err != nil {
		return false, err
	}
	defer func() { _ = d.Close() }()
	sd, err := windows.GetSecurityInfo(d.h, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return false, fmt.Errorf("read the label of %s: %w", d.path, err)
	}
	return checkAgentLabel(sd) == nil, nil
}

// OpenDataDir opens path, which must be a real directory owned by SYSTEM, Administrators or TrustedInstaller. A
// missing private DACL is applied through the handle and inherited by everything inside; a missing label is not added.
// With create, a missing path is created with the label.
func OpenDataDir(path string, create bool) (*Dir, error) {
	if create {
		if err := createDir(path, agentDirSDDL); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, fmt.Errorf("create %s: %w", path, err)
		}
	}
	h, err := openPath(path, dirAccess|windows.WRITE_DAC)
	if err != nil {
		if isNotFound(err) {
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	d := &Dir{h: h, path: path}
	if err := d.restore(); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Dir) restore() error {
	if err := checkDataDirHandle(d.h, d.path); err == nil || !IsUntrusted(err) {
		return err
	}
	if err := checkDirAttributes(d.h, d.path); err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(d.h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read the owner of %s: %w", d.path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if !isPrivilegedSID(owner) {
		return untrusted(d.path, "it is owned by %s, so an administrator may not have created it", owner.String())
	}
	want, err := windows.SecurityDescriptorFromString(privateDirSDDL)
	if err != nil {
		return err
	}
	dacl, _, err := want.DACL()
	if err != nil {
		return err
	}
	// A child that refuses the propagated DACL must not keep the agent from starting once the directory itself is locked.
	setErr := windows.SetSecurityInfo(d.h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	if err := checkDataDirHandle(d.h, d.path); err != nil {
		if setErr != nil {
			return fmt.Errorf("lock %s: %w", d.path, setErr)
		}
		return err
	}
	return nil
}

func checkDataDirHandle(h windows.Handle, path string) error {
	if err := checkDirAttributes(h, path); err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read the permissions of %s: %w", path, err)
	}
	if err := checkPrivateDescriptor(sd, true); err != nil {
		return untrusted(path, "%v", err)
	}
	return nil
}

// OpenTrustedDir opens path without following a reparse point and returns it only if it is a real directory with a
// privileged owner, a protected DACL for privileged accounts only, and an explicit High integrity label.
func OpenTrustedDir(path string) (*Dir, error) {
	h, err := openPath(path, dirAccess)
	if err != nil {
		if isNotFound(err) {
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := checkAgentHandle(h, path); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return &Dir{h: h, path: path}, nil
}

// SecureAgentDir returns %ProgramData%\PatchMon\<name> after EnsureDataDir and EnsureAgentDir, for staging the
// replacement binary, update scripts or winget's TEMP, which LocalSystem later runs or reads.
func SecureAgentDir(name string) (string, error) {
	parent, err := OpenDataDir(dataDir(), true)
	if err != nil {
		return "", err
	}
	defer func() { _ = parent.Close() }()
	d, err := parent.EnsureAgentDir(name)
	if err != nil {
		return "", err
	}
	path := d.Path()
	if err := d.Close(); err != nil {
		return "", err
	}
	return path, nil
}

// OpenAgentDir opens the directory name inside d without following a reparse point. It returns fs.ErrNotExist when
// there is none and an UntrustedError when it is not one the agent created.
func (d *Dir) OpenAgentDir(name string) (*Dir, error) {
	path, err := d.child(name)
	if err != nil {
		return nil, err
	}
	h, err := ntOpen(d.h, name, dirAccess, shareNoDelete, windows.FILE_OPEN, windows.FILE_DIRECTORY_FILE, nil)
	switch {
	case err == nil:
	case isNotFound(err):
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	case errors.Is(err, windows.STATUS_NOT_A_DIRECTORY):
		return nil, untrusted(path, "it is not a directory")
	default:
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := checkAgentHandle(h, path); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	return &Dir{h: h, path: path}, nil
}

// EnsureAgentDir creates name inside d with the agent's labelled descriptor, or keeps one OpenAgentDir accepts. One it
// refuses is moved aside and replaced, never re-permissioned; a failure to check it is returned and nothing is moved.
func (d *Dir) EnsureAgentDir(name string) (*Dir, error) {
	c, err := d.createAgentDir(name)
	if err == nil || !errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) {
		return c, err
	}
	c, err = d.OpenAgentDir(name)
	if err == nil || !IsUntrusted(err) {
		return c, err
	}
	if derr := d.discard(name); derr != nil {
		return nil, fmt.Errorf("%w; moving it aside failed: %v", err, derr)
	}
	return d.createAgentDir(name)
}

func (d *Dir) createAgentDir(name string) (*Dir, error) {
	path, err := d.child(name)
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString(agentDirSDDL)
	if err != nil {
		return nil, err
	}
	h, err := ntOpen(d.h, name, dirAccess, shareNoDelete, windows.FILE_CREATE, windows.FILE_DIRECTORY_FILE, sd)
	if err != nil {
		return nil, err
	}
	if err := checkAgentHandle(h, path); err != nil {
		_ = windows.CloseHandle(h)
		return nil, fmt.Errorf("%s failed verification after creation: %w", path, err)
	}
	return &Dir{h: h, path: path}, nil
}

// discard never deletes recursively: a tree another account may still write to cannot be deleted without racing it,
// so a non-empty directory is only renamed aside.
func (d *Dir) discard(name string) error {
	h, err := ntOpen(d.h, name, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, 0, nil)
	if err != nil {
		if isNotFound(err) {
			return nil
		}
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := renameAt(h, d.h, fmt.Sprintf("%s.untrusted-%d", name, time.Now().UnixNano()), false); err != nil {
		return err
	}
	_ = deleteOnClose(h)
	return nil
}

// ReadPrivateFile reads name inside d from the no-follow handle it checked: a regular file of at most limit bytes,
// owned by a privileged account and granting no one else access. It returns fs.ErrNotExist when there is none.
func (d *Dir) ReadPrivateFile(name string, limit int64) ([]byte, error) {
	path, err := d.child(name)
	if err != nil {
		return nil, err
	}
	h, err := ntOpen(d.h, name, windows.FILE_GENERIC_READ, windows.FILE_SHARE_READ, windows.FILE_OPEN, windows.FILE_NON_DIRECTORY_FILE, nil)
	switch {
	case err == nil:
	case isNotFound(err):
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	case errors.Is(err, windows.STATUS_FILE_IS_A_DIRECTORY):
		return nil, untrusted(path, "it is not a regular file")
	default:
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return nil, err
	}
	size := int64(fi.FileSizeHigh)<<32 | int64(fi.FileSizeLow)
	if fi.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || size > limit {
		return nil, untrusted(path, "it is not a regular file")
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, fmt.Errorf("read the permissions of %s: %w", path, err)
	}
	if err := checkPrivateDescriptor(sd, false); err != nil {
		return nil, untrusted(path, "it is not private to SYSTEM and Administrators: %v", err)
	}
	buf := make([]byte, limit+1)
	n := 0
	for n < len(buf) {
		var got uint32
		if err := windows.ReadFile(h, buf[n:], &got, nil); err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		if got == 0 {
			break
		}
		n += int(got)
	}
	if int64(n) > limit {
		return nil, untrusted(path, "it is not a regular file")
	}
	return buf[:n], nil
}

// WritePrivateFile replaces the file name inside d. The data goes to a new file created inside d with
// privateFileSDDL, which is then renamed over name relative to d's handle.
func (d *Dir) WritePrivateFile(name string, data []byte) error {
	if _, err := d.child(name); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(privateFileSDDL)
	if err != nil {
		return err
	}
	var h windows.Handle
	for i := 0; ; i++ {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return err
		}
		h, err = ntOpen(d.h, "."+name+"-"+hex.EncodeToString(b[:]), windows.FILE_GENERIC_WRITE|windows.DELETE, 0, windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE, sd)
		if err == nil {
			break
		}
		if !errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION) || i >= 100 {
			return fmt.Errorf("create a temporary file in %s: %w", d.path, err)
		}
	}
	defer func() { _ = windows.CloseHandle(h) }()
	err = writeAll(h, data)
	if err == nil {
		err = windows.FlushFileBuffers(h)
	}
	if err == nil {
		err = renameAt(h, d.h, name, true)
	}
	if err != nil {
		_ = deleteOnClose(h)
		return fmt.Errorf("write %s: %w", filepath.Join(d.path, name), err)
	}
	return nil
}

func writeAll(h windows.Handle, data []byte) error {
	for len(data) > 0 {
		var n uint32
		if err := windows.WriteFile(h, data, &n, nil); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func (d *Dir) child(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/:`) {
		return "", fmt.Errorf("%q is not a plain file name", name)
	}
	return filepath.Join(d.path, name), nil
}

func openPath(path string, access uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(p, access, shareNoDelete, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func ntOpen(root windows.Handle, name string, access, share, disposition, options uint32, sd *windows.SECURITY_DESCRIPTOR) (windows.Handle, error) {
	objName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: root, ObjectName: objName, Attributes: windows.OBJ_CASE_INSENSITIVE, SecurityDescriptor: sd}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access|windows.SYNCHRONIZE, &oa, &iosb, nil, windows.FILE_ATTRIBUTE_NORMAL, share, disposition,
		options|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return h, nil
}

type fileRenameInformation struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

func renameAt(h, root windows.Handle, name string, replace bool) error {
	u16, err := windows.UTF16FromString(name)
	if err != nil {
		return err
	}
	u16 = u16[:len(u16)-1]
	var info fileRenameInformation
	size := int(unsafe.Offsetof(info.FileName)) + 2*len(u16)
	if size < int(unsafe.Sizeof(info)) {
		size = int(unsafe.Sizeof(info))
	}
	buf := make([]uint64, (size+7)/8)
	p := (*fileRenameInformation)(unsafe.Pointer(&buf[0]))
	if replace {
		p.ReplaceIfExists = 1
	}
	p.RootDirectory = root
	p.FileNameLength = uint32(2 * len(u16))
	copy(unsafe.Slice(&p.FileName[0], len(u16)), u16)
	var iosb windows.IO_STATUS_BLOCK
	return windows.NtSetInformationFile(h, &iosb, (*byte)(unsafe.Pointer(&buf[0])), uint32(size), windows.FileRenameInformation)
}

func deleteOnClose(h windows.Handle) error {
	del := byte(1)
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &del, 1)
}

func isNotFound(err error) bool {
	return errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) || errors.Is(err, windows.STATUS_OBJECT_PATH_NOT_FOUND) ||
		errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}

func checkDirAttributes(h windows.Handle, path string) error {
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return fmt.Errorf("read the attributes of %s: %w", path, err)
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return untrusted(path, "it is a link or other reparse point")
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return untrusted(path, "it is not a directory")
	}
	return nil
}

func checkAgentHandle(h windows.Handle, path string) error {
	if err := checkDirAttributes(h, path); err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read the permissions of %s: %w", path, err)
	}
	if err := checkPrivateDescriptor(sd, true); err != nil {
		return untrusted(path, "%v", err)
	}
	if err := checkAgentLabel(sd); err != nil {
		return untrusted(path, "%v", err)
	}
	return nil
}

// VerifyAgentDir reports an error unless path is a real directory with a privileged owner, a protected DACL for
// privileged accounts only, and an explicit High (or higher) integrity label, checked through one handle.
func VerifyAgentDir(path string) error {
	d, err := OpenTrustedDir(path)
	if err != nil {
		return err
	}
	return d.Close()
}

// IsPlainDir reports whether path is a real directory and not a symlink,
// junction or other reparse point.
func IsPlainDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir() && fi.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0
}

// CreatePrivateDir creates path with its owner and DACL set atomically from
// privateDirSDDL. It fails with ERROR_ALREADY_EXISTS rather than adopting a
// directory someone else created, and its parent must already exist.
func CreatePrivateDir(path string) error {
	return createDir(path, privateDirSDDL)
}

// CreateAgentDir is CreatePrivateDir with a High integrity label, which marks the
// directory as created by a SYSTEM or elevated process: a standard user cannot set
// that label, and taking ownership or rewriting the DACL does not add it.
func CreateAgentDir(path string) error {
	return createDir(path, agentDirSDDL)
}

func createDir(path, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	return windows.CreateDirectory(p, &sa)
}

func isPrivilegedSID(sid *windows.SID) bool {
	return sid != nil && (sid.IsWellKnown(windows.WinLocalSystemSid) ||
		sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		sid.String() == trustedInstallerSID)
}

// VerifySecureDir reports an error unless path is owned by SYSTEM,
// Administrators or TrustedInstaller, has a protected DACL, and grants access to
// no one else.
func VerifySecureDir(path string) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return checkPrivateDescriptor(sd, true)
}

// VerifyPrivateFile reports an error unless path is owned by SYSTEM,
// Administrators or TrustedInstaller and grants access to no one else. Its
// permissions may be inherited, for a file inside a directory VerifySecureDir accepts.
func VerifyPrivateFile(path string) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return checkPrivateDescriptor(sd, false)
}

func checkPrivateDescriptor(sd *windows.SECURITY_DESCRIPTOR, protected bool) error {
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if !isPrivilegedSID(owner) {
		return fmt.Errorf("owned by %s", owner.String())
	}
	return checkPrivateDACL(sd, protected)
}

func checkPrivateDACL(sd *windows.SECURITY_DESCRIPTOR, protected bool) error {
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	if protected && control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("its permissions are inherited")
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if dacl == nil {
		return errors.New("it has no DACL, so everyone has access")
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return err
		}
		switch ace.Header.AceType {
		case aceDenied, aceDeniedObject, aceDeniedCallback, aceDeniedCallbackObject:
			continue
		case aceAllowed, aceAllowedCallback:
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !isPrivilegedSID(sid) {
				return fmt.Errorf("it grants access to %s", sid.String())
			}
		case aceAllowedCompound, aceAllowedObject, aceAllowedCallbackObject:
			return fmt.Errorf("it has an access entry of type %#x", ace.Header.AceType)
		default:
			return fmt.Errorf("it has an unknown access entry of type %#x", ace.Header.AceType)
		}
	}
	return nil
}

func checkAgentLabel(sd *windows.SECURITY_DESCRIPTOR) error {
	sacl, _, err := sd.SACL()
	if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return err
	}
	if sacl != nil {
		for i := uint32(0); i < uint32(sacl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(sacl, i, &ace); err != nil {
				return err
			}
			if ace.Header.AceType != aceMandatoryLabel || ace.Header.AceFlags&(windows.INHERIT_ONLY_ACE|windows.INHERITED_ACE) != 0 {
				continue
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if rid, ok := strings.CutPrefix(sid.String(), "S-1-16-"); ok {
				if n, err := strconv.ParseUint(rid, 10, 32); err == nil && n >= highIntegrityRID {
					return nil
				}
			}
		}
	}
	return errors.New("it has no High integrity label of its own, so the agent did not create it")
}

// CreatePrivateFile creates a new file owned by Administrators whose protected DACL
// grants only SYSTEM and Administrators. An existing file or link is never opened.
func CreatePrivateFile(path string) (*os.File, error) {
	sd, err := windows.SecurityDescriptorFromString(privateFileSDDL)
	if err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// WriteNewFile writes data to a file CreatePrivateFile creates at path.
func WriteNewFile(path string, data []byte) error {
	f, err := CreatePrivateFile(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}
