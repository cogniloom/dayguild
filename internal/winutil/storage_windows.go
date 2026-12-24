// Package winutil provides Windows-specific local worker facilities.
package winutil

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errPrivate = errors.New("use a private directory on a local Windows drive")

// PrivateDirectory creates a private leaf atomically. Never change the permissions
// of an existing path, which could contain unrelated user files.
func PrivateDirectory(path string) error {
	path = filepath.Clean(path)
	if !local(path) || filepath.Dir(path) == path {
		return errPrivate
	}
	parent := filepath.Dir(path)
	if _, err := os.Lstat(parent); os.IsNotExist(err) {
		if err := PrivateDirectory(parent); err != nil {
			return err
		}
	}
	if !plainPath(parent) {
		return errPrivate
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return errPrivate
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)")
	if err != nil {
		return errPrivate
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errPrivate
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err = windows.CreateDirectory(name, &sa); err != nil && err != windows.ERROR_ALREADY_EXISTS {
		return errPrivate
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !PrivatePath(path) {
		return errPrivate
	}
	return nil
}

func local(path string) bool {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return false
	}
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

func plainPath(path string) bool {
	for {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return false
		}
		attr, err := windows.GetFileAttributes(name)
		if err != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return true
		}
		path = parent
	}
}

// PrivatePath accepts only user-owned files and directories whose DACL
// grants access exclusively to the current account and optionally SYSTEM.
func PrivatePath(path string) bool {
	if !local(path) || !plainPath(path) {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	found := false
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return false
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if sid.Equals(user.User.Sid) {
			const inherit = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
			if !info.IsDir() || ace.Header.AceFlags&inherit == inherit {
				found = true
			}
		} else if !sid.IsWellKnown(windows.WinLocalSystemSid) {
			return false
		}
	}
	return found
}
