//go:build windows

package threexui

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fileReadDataMask = 0x0001
	inheritOnlyACE   = 0x08
)

// validateBackupDirectoryACL requires a dedicated directory whose DACL does
// not inherit from a broader parent. This prevents a later ancestor ACL change
// from silently broadening access to sensitive Xray backups.
func validateBackupDirectoryACL(path string) error {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fmt.Errorf("encode backup directory path: %w", err)
	}
	handle, err := windows.CreateFile(
		pathPtr,
		windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return fmt.Errorf("open backup directory security handle: %w", err)
	}
	defer windows.CloseHandle(handle)

	sd, err := windows.GetSecurityInfo(
		handle,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("read backup directory security descriptor: %w", err)
	}
	if sd == nil {
		return errors.New("backup directory security descriptor is unavailable")
	}
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("read backup directory security descriptor control: %w", err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return errors.New("backup directory DACL inheritance is enabled; use a dedicated directory with protected inheritance")
	}
	return validateBackupSecurityDescriptor(sd, false)
}

// validateBackupFileACL checks the DACL on the exact newly-created file handle.
// Windows ignores POSIX mode bits for access decisions, so chmod(0600) is not
// evidence that an Xray backup is private.
func validateBackupFileACL(file *os.File) error {
	if file == nil {
		return errors.New("backup file handle is nil")
	}
	sd, err := windows.GetSecurityInfo(
		windows.Handle(file.Fd()),
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("read backup security descriptor: %w", err)
	}
	if sd == nil {
		return errors.New("backup security descriptor is unavailable")
	}
	return validateBackupSecurityDescriptor(sd, true)
}

func validateBackupSecurityDescriptor(sd *windows.SECURITY_DESCRIPTOR, requireOwnerRead bool) error {
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("read backup owner SID: %w", err)
	}
	if owner == nil {
		return errors.New("backup owner SID is unavailable")
	}
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("read current process user SID: %w", err)
	}
	if tokenUser == nil || tokenUser.User.Sid == nil {
		return errors.New("current process user SID is unavailable")
	}
	systemSID, err := windows.StringToSid("S-1-5-18")
	if err != nil {
		return fmt.Errorf("resolve LocalSystem SID: %w", err)
	}
	adminSID, err := windows.StringToSid("S-1-5-32-544")
	if err != nil {
		return fmt.Errorf("resolve built-in Administrators SID: %w", err)
	}
	if !owner.Equals(tokenUser.User.Sid) {
		groups, groupErr := windows.GetCurrentProcessToken().GetTokenGroups()
		if groupErr != nil {
			return fmt.Errorf("read current process groups for backup owner validation: %w", groupErr)
		}
		adminOwnerAllowed := owner.Equals(adminSID) && tokenHasEnabledGroup(groups, adminSID)
		if !adminOwnerAllowed {
			return fmt.Errorf("backup owner SID %s is neither the process user %s nor the enabled Administrators group", owner.String(), tokenUser.User.Sid.String())
		}
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("backup DACL is unavailable: %w", err)
	}
	if dacl == nil {
		return errors.New("backup has a null DACL and is accessible to everyone")
	}

	ownerCanRead := false
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("read backup DACL entry %d: %w", i, err)
		}
		if ace == nil {
			return fmt.Errorf("backup DACL entry %d is empty", i)
		}
		if ace.Header.AceFlags&inheritOnlyACE != 0 {
			continue
		}

		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			if ace.Mask&(fileReadDataMask|windows.GENERIC_READ|windows.GENERIC_ALL) != 0 {
				return errors.New("backup DACL contains a read-deny ACE; owner read access is not guaranteed")
			}
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			if ace.Mask == 0 {
				continue
			}
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !sid.IsValid() {
				return fmt.Errorf("backup DACL entry %d has an invalid SID", i)
			}
			allowedPrincipal := sid.Equals(owner) || sid.Equals(tokenUser.User.Sid) || sid.Equals(systemSID) || sid.Equals(adminSID)
			if !allowedPrincipal {
				return fmt.Errorf("backup DACL grants access to untrusted principal SID %s", sid.String())
			}
			if requireOwnerRead && (sid.Equals(owner) || sid.Equals(tokenUser.User.Sid)) &&
				ace.Mask&(fileReadDataMask|windows.GENERIC_READ|windows.GENERIC_ALL) != 0 {
				ownerCanRead = true
			}
		default:
			return fmt.Errorf("backup DACL contains unsupported ACE type %d; refusing to assume it is private", ace.Header.AceType)
		}
	}
	if requireOwnerRead && !ownerCanRead {
		return errors.New("backup DACL does not explicitly grant the file owner read access")
	}
	return nil
}

func tokenHasEnabledGroup(groups *windows.Tokengroups, target *windows.SID) bool {
	if groups == nil || target == nil {
		return false
	}
	for _, group := range groups.AllGroups() {
		if group.Sid != nil &&
			group.Sid.Equals(target) &&
			group.Attributes&windows.SE_GROUP_ENABLED != 0 &&
			group.Attributes&windows.SE_GROUP_USE_FOR_DENY_ONLY == 0 {
			return true
		}
	}
	return false
}
