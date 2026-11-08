//go:build windows

// Package winsec hardens Windows directories that hold agent secrets or staged
// executables, locking them to SYSTEM and Administrators so no other local user
// can read credentials or swap a payload before it runs.
package winsec

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

func dataDir() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "PatchMon")
}

// EnsureDataDir creates %ProgramData%\PatchMon locked to SYSTEM and
// Administrators, or re-applies that lock to the existing directory so installs
// that predate the hardening self-heal on the next service start.
func EnsureDataDir() error {
	return secureDir(dataDir())
}

// secureDir creates dir granting full control to SYSTEM and Administrators only,
// or heals an existing plain directory to that state. The parent must exist. A
// reparse point in dir's place is refused, never followed.
func secureDir(dir string) error {
	switch err := createDir(dir, privateDirSDDL); {
	case err == nil:
		return nil
	case errors.Is(err, windows.ERROR_ALREADY_EXISTS):
	default:
		return fmt.Errorf("create %s: %w", dir, err)
	}
	if !IsPlainDir(dir) {
		return fmt.Errorf("%s is a link or not a directory", dir)
	}
	if err := applyPrivateDir(dir); err != nil {
		return fmt.Errorf("harden %s: %w", dir, err)
	}
	return VerifySecureDir(dir)
}

// SecureUpdateDir returns %ProgramData%\PatchMon\update, a directory only SYSTEM
// and Administrators can write, for staging the replacement binary and update
// script. The service runs as LocalSystem, so a predictable user-writable
// staging path lets a local user swap the payload between its hash check and
// launch, landing as SYSTEM. An existing update directory that fails the
// EnsureAgentDir check is discarded and recreated rather than trusted.
func SecureUpdateDir() (string, error) {
	if err := EnsureDataDir(); err != nil {
		return "", err
	}
	parent := dataDir()
	if err := VerifyOwner(parent); err != nil {
		return "", fmt.Errorf("%s: %w", parent, err)
	}
	dir := filepath.Join(parent, "update")
	if err := EnsureAgentDir(dir); err != nil {
		return "", err
	}
	return dir, nil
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

// applyPrivateDir re-applies privateDirSDDL's owner and protected DACL to an
// existing directory, detaching it from inheritance so a permissive parent
// cannot widen it again.
func applyPrivateDir(path string) error {
	sd, err := windows.SecurityDescriptorFromString(privateDirSDDL)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		owner, nil, dacl, nil,
	)
}

func isPrivilegedSID(sid *windows.SID) bool {
	return sid != nil && (sid.IsWellKnown(windows.WinLocalSystemSid) ||
		sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		sid.String() == trustedInstallerSID)
}

// VerifyOwner reports an error unless path is owned by SYSTEM, Administrators or
// TrustedInstaller.
func VerifyOwner(path string) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if !isPrivilegedSID(owner) {
		return fmt.Errorf("owned by %s", owner.String())
	}
	return nil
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

// VerifyAgentDir reports an error unless path is a plain directory that passes
// VerifySecureDir and carries the High (or higher) integrity label CreateAgentDir sets.
func VerifyAgentDir(path string) error {
	if !IsPlainDir(path) {
		return errors.New("it is a link or not a directory")
	}
	if err := VerifySecureDir(path); err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return checkAgentLabel(sd)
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
			if ace.Header.AceType != aceMandatoryLabel || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
				continue
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if sid.IdentifierAuthority() == windows.SECURITY_MANDATORY_LABEL_AUTHORITY && sid.SubAuthorityCount() == 1 && sid.SubAuthority(0) >= highIntegrityRID {
				return nil
			}
		}
	}
	return errors.New("it has no High integrity label, so the agent did not create it")
}

// EnsureAgentDir creates path with CreateAgentDir, keeps an existing directory only if
// VerifyAgentDir accepts it, and otherwise discards it and creates a new one. It never
// re-owns or re-permissions an existing directory, so nothing planted before it is adopted.
func EnsureAgentDir(path string) error {
	switch err := CreateAgentDir(path); {
	case err == nil:
	case errors.Is(err, windows.ERROR_ALREADY_EXISTS):
		if VerifyAgentDir(path) == nil {
			return nil
		}
		if err := discard(path); err != nil {
			return err
		}
		if err := CreateAgentDir(path); err != nil {
			return fmt.Errorf("recreate %s: %w", path, err)
		}
	default:
		return fmt.Errorf("create %s: %w", path, err)
	}
	if err := VerifyAgentDir(path); err != nil {
		return fmt.Errorf("%s failed verification: %w", path, err)
	}
	return nil
}

// discard removes path, or renames it aside when its entries cannot be deleted.
// RemoveAll deletes a reparse point itself without descending into its target.
func discard(path string) error {
	if os.RemoveAll(path) == nil {
		return nil
	}
	aside := fmt.Sprintf("%s.untrusted-%d", path, time.Now().UnixNano())
	if err := os.Rename(path, aside); err != nil {
		return fmt.Errorf("remove untrusted %s: %w", path, err)
	}
	_ = os.RemoveAll(aside)
	return nil
}

// CreatePrivateFile creates a new file owned by Administrators whose protected DACL
// grants only SYSTEM and Administrators. An existing file is never opened.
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

// RepairFileOwner sets the owner of path to Administrators when its DACL already
// grants only privileged accounts. Callers must first establish, with VerifyAgentDir
// on the containing directory, that only SYSTEM or Administrators can have created it.
func RepairFileOwner(path string) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	if err := checkPrivateDACL(sd, false); err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if isPrivilegedSID(owner) {
		return nil
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, admins, nil, nil, nil); err != nil {
		return fmt.Errorf("set owner of %s: %w", path, err)
	}
	return VerifyPrivateFile(path)
}
