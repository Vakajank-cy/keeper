//go:build !windows

package main

// Disks, notifications and the daily backup on a Mac or Linux computer.

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func freeSpace(path string) (uint64, bool) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0, false
	}
	return uint64(s.Bavail) * uint64(s.Bsize), true
}

type Drive struct {
	Root     string `json:"root"`
	Label    string `json:"label"`
	Kind     string `json:"kind"` // "fixed", "usb", "network"
	Total    uint64 `json:"total"`
	Free     uint64 `json:"free"`
	IsSystem bool   `json:"isSystem"`
}

func drive(root, label, kind string, system bool) (Drive, bool) {
	var s syscall.Statfs_t
	if syscall.Statfs(root, &s) != nil || s.Blocks == 0 {
		return Drive{}, false
	}
	return Drive{Root: root, Label: label, Kind: kind, Total: uint64(s.Blocks) * uint64(s.Bsize),
		Free: uint64(s.Bavail) * uint64(s.Bsize), IsSystem: system}, true
}

// listDrives: where a backup can go. The computer's own disk is marked as the system disk;
// USB sticks, external and network disks are the usual choice.
func listDrives() []Drive {
	home, _ := os.UserHomeDir()
	var out []Drive
	if d, ok := drive(home, "This computer", "fixed", true); ok {
		d.Root = home
		out = append(out, d)
	}
	if runtime.GOOS == "darwin" {
		ents, _ := os.ReadDir("/Volumes")
		for _, e := range ents {
			p := filepath.Join("/Volumes", e.Name())
			if fi, err := os.Lstat(p); err != nil || fi.Mode()&os.ModeSymlink != 0 {
				continue // the system disk appears here as a link
			}
			if d, ok := drive(p, e.Name(), "usb", false); ok {
				out = append(out, d)
			}
		}
		return out
	}
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return out
	}
	defer f.Close()
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 3 {
			continue
		}
		dev, mnt, typ := fs[0], strings.ReplaceAll(fs[1], `\040`, " "), fs[2]
		kind := ""
		switch {
		case typ == "nfs" || typ == "nfs4" || typ == "cifs" || typ == "smb3" || strings.HasPrefix(typ, "fuse.sshfs"):
			kind = "network"
		case strings.HasPrefix(dev, "/dev/") && (strings.HasPrefix(mnt, "/media/") || strings.HasPrefix(mnt, "/run/media/") || (strings.HasPrefix(mnt, "/mnt/") && strings.Count(mnt, "/") == 2)):
			kind = "usb"
		}
		if kind == "" || seen[mnt] {
			continue
		}
		seen[mnt] = true
		if d, ok := drive(mnt, filepath.Base(mnt), kind, false); ok {
			out = append(out, d)
		}
	}
	return out
}

func knownFolders() []string {
	h, _ := os.UserHomeDir()
	var out []string
	names := []string{"Desktop", "Documents", "Downloads", "Pictures", "Music", "Videos"}
	if runtime.GOOS == "darwin" {
		names[5] = "Movies"
	}
	for _, n := range names {
		p := filepath.Join(h, n)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out = append(out, p)
		}
	}
	return out
}

func computerName() string {
	if runtime.GOOS == "darwin" {
		if b, err := exec.Command("scutil", "--get", "ComputerName").Output(); err == nil && len(b) > 1 {
			return strings.TrimSpace(string(b))
		}
	}
	n, _ := os.Hostname()
	return n
}

// notifyDone shows a system notification when a backup has finished
func notifyDone(p Progress) {
	msg := L("Atsarginė kopija baigta", "Backup finished")
	if p.Phase != "done" {
		msg = L("Atsarginė kopija sustojo", "Backup stopped")
	}
	if runtime.GOOS == "darwin" {
		exec.Command("osascript", "-e", `display notification "`+msg+`" with title "Keeper"`).Start()
		return
	}
	exec.Command("notify-send", "-i", "drive-harddisk", "Keeper", msg).Start()
}

// ---------------------------------------------------------------- daily backup
const launchLabel = "com.vakajank.keeper.daily"

func selfPath() string {
	if ai := os.Getenv("APPIMAGE"); ai != "" {
		return ai
	}
	exe, _ := os.Executable()
	return exe
}

func launchFile() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Library", "LaunchAgents", launchLabel+".plist")
}

// setSchedule makes the computer start "Keeper --auto" every day at the given time (HH:MM)
func setSchedule(on bool, at string) {
	if len(at) != 5 {
		at = "20:00"
	}
	hour, min := strings.TrimLeft(at[:2], "0"), strings.TrimLeft(at[3:], "0")
	if hour == "" {
		hour = "0"
	}
	if min == "" {
		min = "0"
	}
	if runtime.GOOS == "darwin" {
		f := launchFile()
		exec.Command("launchctl", "unload", f).Run()
		if !on {
			os.Remove(f)
			return
		}
		os.MkdirAll(filepath.Dir(f), 0o755)
		plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + launchLabel + `</string>
<key>ProgramArguments</key><array><string>` + selfPath() + `</string><string>--auto</string></array>
<key>StartCalendarInterval</key><dict><key>Hour</key><integer>` + hour + `</integer><key>Minute</key><integer>` + min + `</integer></dict>
</dict></plist>
`
		os.WriteFile(f, []byte(plist), 0o644)
		exec.Command("launchctl", "load", f).Run()
		return
	}
	// Linux: one line in the user's crontab
	cur, _ := exec.Command("crontab", "-l").Output()
	var keep []string
	for _, l := range strings.Split(string(cur), "\n") {
		if l != "" && !strings.Contains(l, "# keeper-daily") {
			keep = append(keep, l)
		}
	}
	if on {
		keep = append(keep, min+" "+hour+` * * * "`+selfPath()+`" --auto # keeper-daily`)
	}
	c := exec.Command("crontab", "-")
	c.Stdin = strings.NewReader(strings.Join(keep, "\n") + "\n")
	c.Run()
}

func scheduleExists() bool {
	if runtime.GOOS == "darwin" {
		_, err := os.Stat(launchFile())
		return err == nil
	}
	cur, _ := exec.Command("crontab", "-l").Output()
	return strings.Contains(string(cur), "# keeper-daily")
}

func longPath(p string) string  { return p }
func plainPath(p string) string { return p }
