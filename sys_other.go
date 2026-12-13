//go:build !windows

package main

import (
	"os"
	"path/filepath"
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

func listDrives() []Drive {
	h, _ := os.UserHomeDir()
	f, _ := freeSpace(h)
	return []Drive{{Root: filepath.Join(h, "drive"), Label: "test", Kind: "fixed", Free: f}}
}

func knownFolders() []string {
	h, _ := os.UserHomeDir()
	var out []string
	for _, n := range []string{"Desktop", "Documents", "Downloads", "Pictures", "Music", "Videos"} {
		out = append(out, filepath.Join(h, n))
	}
	return out
}

func computerName() string { n, _ := os.Hostname(); return n }

func notifyDone(p Progress)          {}
func setSchedule(on bool, at string) {}
func scheduleExists() bool           { return false }

func longPath(p string) string  { return p }
func plainPath(p string) string { return p }
