package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type Drive struct {
	Root     string `json:"root"`
	Label    string `json:"label"`
	Kind     string `json:"kind"` // "fixed", "usb", "network"
	Total    uint64 `json:"total"`
	Free     uint64 `json:"free"`
	IsSystem bool   `json:"isSystem"`
}

func freeSpace(path string) (uint64, bool) {
	var free, total, all uint64
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, false
	}
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &all); err != nil {
		return 0, false
	}
	return free, true
}

func listDrives() []Drive {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	sys := strings.ToUpper(filepath.VolumeName(os.Getenv("SystemRoot")))
	var out []Drive
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		root := fmt.Sprintf("%c:\\", 'A'+i)
		rp, _ := windows.UTF16PtrFromString(root)
		t := windows.GetDriveType(rp)
		kind := ""
		switch t {
		case windows.DRIVE_FIXED:
			kind = "fixed"
		case windows.DRIVE_REMOVABLE:
			kind = "usb"
		case windows.DRIVE_REMOTE:
			kind = "network"
		default:
			continue // CD drives and the like
		}
		var free, total, all uint64
		if windows.GetDiskFreeSpaceEx(rp, &free, &total, &all) != nil {
			continue // empty card reader etc.
		}
		label := make([]uint16, 261)
		fsName := make([]uint16, 261)
		windows.GetVolumeInformation(rp, &label[0], uint32(len(label)), nil, nil, nil, &fsName[0], uint32(len(fsName)))
		d := Drive{Root: root, Label: windows.UTF16ToString(label), Kind: kind, Total: total, Free: free,
			IsSystem: strings.EqualFold(root[:2], sys)}
		if kind == "fixed" && isUSB(root) {
			d.Kind = "usb" // USB hard drives report themselves as fixed
		}
		out = append(out, d)
	}
	return out
}

// isUSB asks Windows how the drive is connected.
func isUSB(root string) bool {
	h, err := windows.CreateFile(windows.StringToUTF16Ptr(`\\.\`+root[:2]), 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	type query struct {
		PropertyId, QueryType uint32
		Extra                 [4]byte
	}
	q := query{}
	buf := make([]byte, 1024)
	var n uint32
	const ioctlStorageQueryProperty = 0x2D1400
	if windows.DeviceIoControl(h, ioctlStorageQueryProperty, (*byte)(unsafe.Pointer(&q)), uint32(unsafe.Sizeof(q)), &buf[0], uint32(len(buf)), &n, nil) != nil || n < 32 {
		return false
	}
	// STORAGE_DEVICE_DESCRIPTOR: BusType is the DWORD at offset 28; 7 = USB
	return buf[28] == 7
}

// knownFolders are the user's usual folders, where Windows really keeps them (OneDrive too).
func knownFolders() []string {
	names := []struct{ reg, fallback string }{
		{"Desktop", "Desktop"}, {"Personal", "Documents"}, {"{374DE290-123F-4565-9164-39C4925E467B}", "Downloads"},
		{"My Pictures", "Pictures"}, {"My Music", "Music"}, {"My Video", "Videos"},
	}
	home := os.Getenv("USERPROFILE")
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders`, registry.QUERY_VALUE)
	var out []string
	for _, n := range names {
		p := ""
		if err == nil {
			if v, _, e := k.GetStringValue(n.reg); e == nil {
				p, _ = registry.ExpandString(v)
			}
		}
		if p == "" {
			p = filepath.Join(home, n.fallback)
		}
		out = append(out, p)
	}
	if err == nil {
		k.Close()
	}
	return out
}

func computerName() string {
	n, err := os.Hostname()
	if err != nil || n == "" {
		return "PC"
	}
	return n
}

// ---- automatic daily backup: a Windows scheduled task that runs "Keeper.exe --auto" ----

const taskName = "Keeper backup"

func schtasks(args ...string) error {
	c := exec.Command("schtasks.exe", args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c.Run()
}

var schedOn atomic.Bool

func refreshSchedule() { schedOn.Store(schtasks("/Query", "/TN", taskName) == nil) }

func setSchedule(on bool, at string) {
	defer refreshSchedule()
	if !on {
		schtasks("/Delete", "/TN", taskName, "/F")
		return
	}
	if len(at) != 5 {
		at = "20:00"
	}
	exe, _ := os.Executable()
	schtasks("/Create", "/F", "/TN", taskName, "/SC", "DAILY", "/ST", at, "/TR", `"`+exe+`" --auto`)
}

func scheduleExists() bool { return schedOn.Load() }

// longPath lets Windows open names that end in a dot or a space ("ex.") and paths longer than 260 characters.
func longPath(p string) string {
	if strings.HasPrefix(p, `\\?\`) || !filepath.IsAbs(p) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + filepath.Clean(p)
}

func plainPath(p string) string {
	if strings.HasPrefix(p, `\\?\UNC\`) {
		return `\\` + p[8:]
	}
	return strings.TrimPrefix(p, `\\?\`)
}
