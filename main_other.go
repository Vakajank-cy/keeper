//go:build !windows

package main

// Keeper on a Mac or Linux computer: the same page in its own window.
// "Keeper --auto" makes the daily backup without a window (started by launchd / cron).

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var app *App

func L(ltText, en string) string {
	if lt {
		return ltText
	}
	return en
}

var lt = strings.HasPrefix(strings.ToLower(os.Getenv("LANG")), "lt")

func main() {
	cleanupOldUpdate()
	app = &App{}
	app.load()
	if app.set.Lang != "" {
		lt = app.set.Lang == "lt"
	}
	if len(os.Args) > 1 && os.Args[1] == "--auto" {
		runAuto()
		return
	}
	app.extra = extraAPI
	url, err := app.serve()
	if err != nil {
		os.Stderr.WriteString("Keeper: " + err.Error() + "\n")
		os.Exit(1)
	}
	app.scanSizes()
	go updateLoop()
	home, _ := os.UserHomeDir()
	lang := "en"
	if v := strings.ToLower(os.Getenv("LANG")); strings.HasPrefix(v, "lt") {
		lang = "lt"
	} else if strings.HasPrefix(v, "ru") || strings.HasPrefix(v, "uk") || strings.HasPrefix(v, "be") {
		lang = "ru"
	}
	if app.set.Lang != "" {
		lang = app.set.Lang
	}
	closed := openAppWindow(strings.Replace(url, "/#", "/?lang="+lang+"#", 1), filepath.Join(configDir(home), "window"), 980, 720)
	<-closed
	// the window is closed; a backup that is still running is finished first
	for runningJob() {
		time.Sleep(2 * time.Second)
	}
	time.Sleep(time.Second)
}

func configDir(home string) string {
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "Keeper")
	}
	return filepath.Join(home, ".keeper")
}

func runningJob() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.job == nil {
		return false
	}
	p := app.job.Snapshot()
	return p.Phase == "scan" || p.Phase == "copy"
}

func runAuto() {
	if msg := app.start(); msg != "" {
		return
	}
	for {
		time.Sleep(2 * time.Second)
		if !runningJob() {
			time.Sleep(time.Second)
			return
		}
	}
}

// extraAPI: actions that need the computer itself
func extraAPI(w http.ResponseWriter, r *http.Request) bool {
	out := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
	switch r.URL.Path {
	case "/api/pick":
		if p := pickFolder(); p != "" {
			app.addFolder(p)
		}
		out(app.state())
	case "/api/open":
		var req struct{ Path string }
		json.NewDecoder(r.Body).Decode(&req)
		if req.Path != "" {
			if _, err := os.Stat(req.Path); err == nil {
				openPath(req.Path)
			}
		}
		out(map[string]bool{"ok": true})
	case "/api/lang":
		var req struct{ Lang string }
		json.NewDecoder(r.Body).Decode(&req)
		lt = req.Lang == "lt"
		out(map[string]bool{"ok": true})
	case "/api/update/check":
		info := checkForUpdate(updateRepo, appVersion, assetRx)
		updateMu.Lock()
		upd = info
		updateMu.Unlock()
		out(info)
	case "/api/update/install":
		// the Mac and Linux versions are updated by downloading them again
		updateMu.Lock()
		info := upd
		updateMu.Unlock()
		page := info.Page
		if page == "" {
			page = "https://github.com/" + updateRepo + "/releases/latest"
		}
		openPath(page)
		out(map[string]bool{"ok": true})
	default:
		return false
	}
	return true
}

func updateLoop() {
	time.Sleep(20 * time.Second)
	for {
		info := checkForUpdate(updateRepo, appVersion, assetRx)
		if info.Error == "" {
			updateMu.Lock()
			upd = info
			updateMu.Unlock()
		}
		time.Sleep(12 * time.Hour)
	}
}
