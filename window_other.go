//go:build !windows

package main

// On a Mac or Linux computer Keeper's page opens in its own app window
// (Chrome, Edge, Chromium or Brave in "app" mode), or in the normal browser if none of those is installed.

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

var lastSeen atomic.Int64

func touch() { lastSeen.Store(time.Now().Unix()) }

// idleFor says how long the page has not asked for anything (it asks every 1.5 s while it is open)
func idleFor() time.Duration { return time.Since(time.Unix(lastSeen.Load(), 0)) }

func init() {
	touch()
	httpWrap = func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			touch()
			h.ServeHTTP(w, r)
		})
	}
}

func browsers() []string {
	if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		var out []string
		for _, app := range []string{"Google Chrome", "Microsoft Edge", "Chromium", "Brave Browser", "Vivaldi"} {
			for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
				out = append(out, filepath.Join(dir, app+".app", "Contents", "MacOS", app))
			}
		}
		return out
	}
	var out []string
	for _, n := range []string{"google-chrome", "google-chrome-stable", "microsoft-edge", "chromium", "chromium-browser", "brave-browser", "vivaldi"} {
		if p, err := exec.LookPath(n); err == nil {
			out = append(out, p)
		}
	}
	for _, f := range []string{"/var/lib/flatpak/exports/bin/com.google.Chrome", "/var/lib/flatpak/exports/bin/org.chromium.Chromium"} {
		out = append(out, f)
	}
	return out
}

// openAppWindow shows url in its own window. It returns a channel that is closed when the window is closed
// (or, when only the normal browser could be used, when the page has not been open for a while).
func openAppWindow(url, profile string, w, h int) <-chan struct{} {
	done := make(chan struct{})
	for _, b := range browsers() {
		if fi, err := os.Stat(b); err != nil || fi.IsDir() {
			continue
		}
		os.MkdirAll(profile, 0o755)
		c := exec.Command(b, "--app="+url, "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check",
			"--window-size="+itoa(w)+","+itoa(h), "--class="+appName())
		if c.Start() == nil {
			go func() { c.Wait(); close(done) }()
			return done
		}
	}
	if runtime.GOOS == "darwin" {
		exec.Command("open", url).Start()
	} else {
		exec.Command("xdg-open", url).Start()
	}
	go func() {
		time.Sleep(30 * time.Second)
		for idleFor() < 20*time.Second {
			time.Sleep(5 * time.Second)
		}
		close(done)
	}()
	return done
}

func itoa(n int) string {
	s := ""
	if n == 0 {
		return "0"
	}
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func appName() string { return strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") }

// openPath opens a folder or file in Finder / the file manager
func openPath(p string) {
	if runtime.GOOS == "darwin" {
		exec.Command("open", p).Start()
		return
	}
	exec.Command("xdg-open", p).Start()
}

// pickFolder asks for a folder with the system's own dialog
func pickFolder() string {
	var outp []byte
	if runtime.GOOS == "darwin" {
		outp, _ = exec.Command("osascript", "-e", `POSIX path of (choose folder with prompt "Keeper")`).Output()
	} else if p, err := exec.LookPath("zenity"); err == nil {
		outp, _ = exec.Command(p, "--file-selection", "--directory", "--title=Keeper").Output()
	} else if p, err := exec.LookPath("kdialog"); err == nil {
		outp, _ = exec.Command(p, "--getexistingdirectory", os.Getenv("HOME")).Output()
	}
	return strings.TrimRight(strings.TrimSpace(string(outp)), "/")
}
