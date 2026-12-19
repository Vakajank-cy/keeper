package main

// The window's page talks to this small local web server (127.0.0.1 only, secret token).

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed ui/*
var uiFiles embed.FS

type Settings struct {
	Sources   []string `json:"sources"`
	Custom    []string `json:"custom"` // folders the user added by hand
	Drive     string   `json:"drive"`
	SkipCache bool     `json:"skipCache"`
	Auto      bool     `json:"auto"`
	AutoTime  string   `json:"autoTime"` // "20:00"
	Lang      string   `json:"lang"`
	Chosen    bool     `json:"chosen"` // the user has made a choice (otherwise defaults are shown)
}

type LastRun struct {
	When    time.Time `json:"when"`
	Phase   string    `json:"phase"`
	Files   int64     `json:"files"`
	Bytes   int64     `json:"bytes"`
	Errors  int64     `json:"errors"`
	Drive   string    `json:"drive"`
	Target  string    `json:"target"`
	Seen    int64     `json:"seen"`
	Message string    `json:"message"`
}

type sizeInfo struct {
	Size    int64 `json:"size"`
	Files   int64 `json:"files"`
	Done    bool  `json:"done"`
	Working bool  `json:"working"`
}

type App struct {
	mu       sync.Mutex
	set      Settings
	last     LastRun
	job      *Job
	sizes    map[string]*sizeInfo
	stopScan atomic.Bool
	token    string
	extra    func(w http.ResponseWriter, r *http.Request) bool // Windows-only actions
}

func dataDir() string {
	if d := os.Getenv("KEEPER_DATA"); d != "" {
		return d
	}
	if a := os.Getenv("APPDATA"); a != "" {
		return filepath.Join(a, "Keeper")
	}
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "keeper")
}

func (a *App) load() {
	a.set = Settings{SkipCache: true, AutoTime: "20:00"}
	if b, err := os.ReadFile(filepath.Join(dataDir(), "settings.json")); err == nil {
		json.Unmarshal(b, &a.set)
	}
	if b, err := os.ReadFile(filepath.Join(dataDir(), "last-run.json")); err == nil {
		json.Unmarshal(b, &a.last)
	}
	if !a.set.Chosen {
		a.set.Sources = nil
		for _, f := range knownFolders() {
			if fi, err := os.Stat(f); err == nil && fi.IsDir() {
				a.set.Sources = append(a.set.Sources, f)
			}
		}
	}
	if a.set.Drive == "" {
		// suggest the drive with the most free space that is not the system drive
		best := uint64(0)
		for _, d := range listDrives() {
			if !d.IsSystem && d.Free > best {
				best, a.set.Drive = d.Free, d.Root
			}
		}
	}
	a.sizes = map[string]*sizeInfo{}
}

func (a *App) save() {
	os.MkdirAll(dataDir(), 0o755)
	b, _ := json.MarshalIndent(a.set, "", "  ")
	os.WriteFile(filepath.Join(dataDir(), "settings.json"), b, 0o644)
	b, _ = json.MarshalIndent(a.last, "", "  ")
	os.WriteFile(filepath.Join(dataDir(), "last-run.json"), b, 0o644)
}

// folders shown in the list: the usual ones, the ones the user added, and anything still chosen
func (a *App) folderList() []string {
	seen := map[string]bool{}
	var out []string
	add := func(f string) {
		k := strings.ToLower(filepath.Clean(f))
		if f == "" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, f)
	}
	for _, f := range knownFolders() {
		if fi, err := os.Stat(f); err == nil && fi.IsDir() {
			add(f)
		}
	}
	for _, f := range a.set.Custom {
		add(f)
	}
	for _, f := range a.set.Sources {
		add(f)
	}
	return out
}

// scanSizes adds up every listed folder in the background ("checks the folders")
func (a *App) scanSizes() {
	a.mu.Lock()
	folders := a.folderList()
	skip := a.set.SkipCache
	var todo []string
	for _, f := range folders {
		if s := a.sizes[f]; s == nil || (!s.Done && !s.Working) {
			a.sizes[f] = &sizeInfo{Working: true}
			todo = append(todo, f)
		}
	}
	a.mu.Unlock()
	for _, f := range todo {
		go func(f string) {
			size, files := FolderSize(f, skip, &a.stopScan)
			a.mu.Lock()
			a.sizes[f] = &sizeInfo{Size: size, Files: files, Done: true}
			a.mu.Unlock()
		}(f)
	}
}

func (a *App) start() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.job != nil {
		if p := a.job.Snapshot(); p.Phase == "scan" || p.Phase == "copy" {
			return "already running"
		}
	}
	if len(a.set.Sources) == 0 {
		return "no folders"
	}
	if a.set.Drive == "" {
		return "no drive"
	}
	if _, err := os.Stat(a.set.Drive); err != nil {
		return "drive missing"
	}
	j := &Job{Sources: append([]string(nil), a.set.Sources...), Drive: a.set.Drive, PC: computerName(), SkipCache: a.set.SkipCache}
	a.job = j
	go func() {
		j.Run()
		p := j.Snapshot()
		a.mu.Lock()
		a.last = LastRun{When: time.Now(), Phase: p.Phase, Files: p.FilesDone, Bytes: p.BytesDone, Errors: p.ErrorCount,
			Drive: j.Drive, Target: p.Target, Seen: p.FilesSeen, Message: p.Message}
		a.save()
		a.mu.Unlock()
		notifyDone(p)
	}()
	return ""
}

func (a *App) state() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	type folder struct {
		Path   string    `json:"path"`
		Name   string    `json:"name"`
		On     bool      `json:"on"`
		Custom bool      `json:"custom"`
		Size   *sizeInfo `json:"size"`
	}
	on := map[string]bool{}
	for _, s := range a.set.Sources {
		on[strings.ToLower(filepath.Clean(s))] = true
	}
	custom := map[string]bool{}
	for _, s := range a.set.Custom {
		custom[strings.ToLower(filepath.Clean(s))] = true
	}
	var fl []folder
	for _, f := range a.folderList() {
		k := strings.ToLower(filepath.Clean(f))
		fl = append(fl, folder{Path: f, Name: filepath.Base(f), On: on[k], Custom: custom[k], Size: a.sizes[f]})
	}
	drives := listDrives()
	sort.SliceStable(drives, func(i, j int) bool { return drives[i].Root < drives[j].Root })
	var prog any
	if a.job != nil {
		p := a.job.Snapshot()
		prog = p
	}
	updateMu.Lock()
	u := upd
	updateMu.Unlock()
	return map[string]any{"settings": a.set, "folders": fl, "drives": drives, "progress": prog, "last": a.last,
		"version": appVersion, "pc": computerName(), "update": u, "scheduled": scheduleExists()}
}

func (a *App) handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fsSub(uiFiles, "ui")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	api := func(path string, f func(w http.ResponseWriter, r *http.Request)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Keeper") != a.token {
				http.Error(w, "forbidden", 403)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			f(w, r)
		})
	}
	out := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	api("/api/state", func(w http.ResponseWriter, r *http.Request) { out(w, a.state()) })
	api("/api/settings", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]json.RawMessage
		json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req)
		a.mu.Lock()
		cur, _ := json.Marshal(a.set)
		var merged map[string]json.RawMessage
		json.Unmarshal(cur, &merged)
		for k, v := range req {
			merged[k] = v
		}
		b, _ := json.Marshal(merged)
		var s Settings
		if json.Unmarshal(b, &s) == nil {
			if _, ok := req["sources"]; ok {
				s.Chosen = true
			}
			schedChanged := s.Auto != a.set.Auto || s.AutoTime != a.set.AutoTime
			a.set = s
			a.save()
			if schedChanged {
				go setSchedule(s.Auto, s.AutoTime)
			}
		}
		a.mu.Unlock()
		if _, ok := req["skipCache"]; ok {
			a.mu.Lock()
			a.sizes = map[string]*sizeInfo{}
			a.mu.Unlock()
		}
		a.scanSizes()
		out(w, a.state())
	})
	api("/api/scan", func(w http.ResponseWriter, r *http.Request) { a.scanSizes(); out(w, map[string]bool{"ok": true}) })
	api("/api/backup", func(w http.ResponseWriter, r *http.Request) {
		if msg := a.start(); msg != "" {
			out(w, map[string]string{"error": msg})
			return
		}
		out(w, map[string]bool{"ok": true})
	})
	api("/api/cancel", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		if a.job != nil {
			a.job.Cancel()
		}
		a.mu.Unlock()
		out(w, map[string]bool{"ok": true})
	})
	api("/api/remove-folder", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Path string }
		json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req)
		a.mu.Lock()
		keep := a.set.Custom[:0]
		for _, c := range a.set.Custom {
			if !strings.EqualFold(c, req.Path) {
				keep = append(keep, c)
			}
		}
		a.set.Custom = keep
		src := []string{}
		for _, c := range a.set.Sources {
			if !strings.EqualFold(c, req.Path) {
				src = append(src, c)
			}
		}
		a.set.Sources, a.set.Chosen = src, true
		a.save()
		a.mu.Unlock()
		out(w, a.state())
	})
	api("/api/", func(w http.ResponseWriter, r *http.Request) {
		if a.extra != nil && a.extra(w, r) {
			return
		}
		http.NotFound(w, r)
	})
	return mux
}

// addFolder adds a folder chosen in the folder picker and turns it on.
func (a *App) addFolder(p string) {
	a.mu.Lock()
	a.set.Custom = append(a.set.Custom, p)
	a.set.Sources = append(a.set.Sources, p)
	a.set.Chosen = true
	a.save()
	a.mu.Unlock()
	a.scanSizes()
}

// httpWrap lets the Mac / Linux version notice when its window has been closed
var httpWrap = func(h http.Handler) http.Handler { return h }

func (a *App) serve() (string, error) {
	b := make([]byte, 16)
	rand.Read(b)
	a.token = hex.EncodeToString(b)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	go http.Serve(ln, httpWrap(a.handler()))
	return "http://" + ln.Addr().String() + "/#" + a.token, nil
}
