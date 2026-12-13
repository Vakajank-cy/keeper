package main

// The backup engine: it looks through the chosen folders, copies files that are new or changed
// to the backup drive and keeps the old copy of a changed file in _versions. Nothing is ever
// deleted from the backup, so a file removed from the computer by mistake is still there.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Progress is what the window shows while a backup runs.
type Progress struct {
	Phase       string    `json:"phase"` // "", "scan", "copy", "done", "cancelled", "error"
	Started     time.Time `json:"started"`
	Finished    time.Time `json:"finished"`
	FilesSeen   int64     `json:"filesSeen"`   // files looked at
	FilesToCopy int64     `json:"filesToCopy"` // new or changed
	BytesToCopy int64     `json:"bytesToCopy"`
	FilesDone   int64     `json:"filesDone"`
	BytesDone   int64     `json:"bytesDone"`
	Versioned   int64     `json:"versioned"` // old copies kept in _versions
	Current     string    `json:"current"`
	Errors      []string  `json:"errors"`
	ErrorCount  int64     `json:"errorCount"`
	Message     string    `json:"message"`
	Target      string    `json:"target"` // the folder that holds this computer's backup
	SpeedBps    float64   `json:"speed"`
	EtaSec      float64   `json:"eta"`
}

type Job struct {
	Sources   []string // folders to back up
	Drive     string   // e.g. "E:\" (or any folder, for tests)
	PC        string   // computer name, the backup folder is <Drive>\Keeper\<PC>
	SkipCache bool     // skip node_modules, caches and temp files

	mu       sync.Mutex
	p        Progress
	cancel   atomic.Bool
	bytes    atomic.Int64
	files    atomic.Int64
	speedAt  time.Time
	speedB   int64
	stamp    string
	logLines []string
}

type copyItem struct {
	src, dst string
	size     int64
	mod      time.Time
	exists   bool // an older version is in the backup
}

func (j *Job) Root() string { return filepath.Join(j.Drive, "Keeper", j.PC) }

// dest maps a computer path to its place in the backup: C:\Users\x\Docs\a.txt -> <root>\C\Users\x\Docs\a.txt
func (j *Job) dest(src string) string {
	src = plainPath(src)
	vol := filepath.VolumeName(src)
	rest := strings.TrimPrefix(src, vol)
	v := strings.TrimSuffix(strings.TrimPrefix(vol, `\\`), ":")
	v = strings.NewReplacer(`\`, "_", "/", "_", ":", "").Replace(v)
	if v == "" {
		v = "root"
	}
	return filepath.Join(j.Root(), v, rest)
}

func (j *Job) Snapshot() Progress {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.p
	p.FilesDone, p.BytesDone = j.files.Load(), j.bytes.Load()
	p.Errors = append([]string(nil), j.p.Errors...)
	if p.Phase == "copy" {
		if el := time.Since(j.speedAt).Seconds(); el > 2 {
			p.SpeedBps = float64(p.BytesDone-j.speedB) / el
		}
		if p.SpeedBps > 0 {
			p.EtaSec = float64(p.BytesToCopy-p.BytesDone) / p.SpeedBps
		}
	}
	return p
}

func (j *Job) Cancel() { j.cancel.Store(true) }

func (j *Job) set(f func(p *Progress)) {
	j.mu.Lock()
	f(&j.p)
	j.mu.Unlock()
}

func (j *Job) fail(msg string) {
	j.set(func(p *Progress) {
		p.ErrorCount++
		if len(p.Errors) < 300 {
			p.Errors = append(p.Errors, msg)
		}
	})
	j.log("ERROR " + msg)
}

func (j *Job) log(s string) {
	j.mu.Lock()
	j.logLines = append(j.logLines, time.Now().Format("15:04:05 ")+s)
	j.mu.Unlock()
}

var cacheDirs = map[string]bool{
	"node_modules": true, "__pycache__": true, ".cache": true, ".gradle": true, ".npm": true,
	"temp": true, "tmp": true, ".tmp": true, "cache": true, "code cache": true, "gpucache": true,
}

// skipName says whether a folder or file is left out.
func (j *Job) skipName(name string, dir bool) bool {
	l := strings.ToLower(name)
	if dir {
		if l == "$recycle.bin" || l == "system volume information" {
			return true
		}
		return j.SkipCache && cacheDirs[l]
	}
	if l == "thumbs.db" || l == "pagefile.sys" || l == "hiberfil.sys" || l == "swapfile.sys" || strings.HasSuffix(l, ".keeper-part") {
		return true
	}
	if j.SkipCache && (strings.HasPrefix(l, "~$") || strings.HasSuffix(l, ".tmp") || strings.HasSuffix(l, ".crdownload") || strings.HasSuffix(l, ".part")) {
		return true
	}
	return false
}

func sameTime(a, b time.Time) bool {
	d := a.Sub(b)
	return d < 2*time.Second && d > -2*time.Second // FAT and exFAT keep times in 2-second steps
}

// Run does the whole backup. It returns when done, cancelled or failed.
func (j *Job) Run() {
	j.set(func(p *Progress) { *p = Progress{Phase: "scan", Started: time.Now(), Target: j.Root()} })
	j.stamp = time.Now().Format("2006-01-02_15-04")
	j.log(fmt.Sprintf("Backup started: %d folders -> %s", len(j.Sources), j.Root()))
	if err := os.MkdirAll(longPath(j.Root()), 0o755); err != nil {
		j.finish("error", "Cannot write to the backup drive: "+err.Error())
		return
	}
	rootAbs, _ := filepath.Abs(j.Root())
	keeperAbs := filepath.Dir(rootAbs)

	// 1. look at every file and decide what has to be copied
	var items []copyItem
	seen := map[string]bool{}
	for _, src := range j.Sources {
		src = filepath.Clean(src)
		if seen[strings.ToLower(src)] {
			continue
		}
		seen[strings.ToLower(src)] = true
		src = longPath(src) // names ending in a dot or a space, and very long paths
		filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
			if j.cancel.Load() {
				return errors.New("cancelled")
			}
			if err != nil {
				j.fail(plainPath(path) + ": " + shortErr(err))
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 { // links and junctions ("My Music" in Documents): skip, they point elsewhere
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if path != src && j.skipName(d.Name(), true) {
					return filepath.SkipDir
				}
				if abs, _ := filepath.Abs(path); strings.EqualFold(abs, keeperAbs) { // never back up the backup itself
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || j.skipName(d.Name(), false) {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			j.set(func(p *Progress) {
				p.FilesSeen++
				if p.FilesSeen%200 == 0 {
					p.Current = plainPath(path)
				}
			})
			dst := longPath(j.dest(path))
			it := copyItem{src: path, dst: dst, size: fi.Size(), mod: fi.ModTime()}
			if bi, err := os.Stat(dst); err == nil {
				if bi.Size() == fi.Size() && sameTime(bi.ModTime(), fi.ModTime()) {
					return nil // already backed up
				}
				it.exists = true
			}
			items = append(items, it)
			j.set(func(p *Progress) { p.FilesToCopy++; p.BytesToCopy += fi.Size() })
			return nil
		})
		if j.cancel.Load() {
			j.finish("cancelled", "")
			return
		}
	}

	// 2. is there enough space?
	snap := j.Snapshot()
	if free, ok := freeSpace(j.Drive); ok && uint64(snap.BytesToCopy) > free {
		j.finish("error", fmt.Sprintf("Not enough space on the backup drive: %s needed, %s free.", human(snap.BytesToCopy), human(int64(free))))
		return
	}

	// 3. copy, small files first so most of the work shows progress quickly
	sort.SliceStable(items, func(a, b int) bool { return items[a].size < items[b].size })
	j.set(func(p *Progress) { p.Phase = "copy" })
	j.speedAt, j.speedB = time.Now(), 0
	buf := make([]byte, 1<<20)
	for _, it := range items {
		if j.cancel.Load() {
			j.finish("cancelled", "")
			return
		}
		j.set(func(p *Progress) { p.Current = plainPath(it.src) })
		if err := j.copyOne(it, buf); err != nil {
			j.fail(plainPath(it.src) + ": " + shortErr(err))
			continue
		}
		j.files.Add(1)
	}
	j.finish("done", "")
}

func (j *Job) copyOne(it copyItem, buf []byte) error {
	if err := os.MkdirAll(filepath.Dir(it.dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(it.src)
	if err != nil {
		return err
	}
	defer in.Close()
	part := it.dst + ".keeper-part"
	out, err := os.Create(part)
	if err != nil {
		return err
	}
	var n int64
	for {
		if j.cancel.Load() {
			out.Close()
			os.Remove(part)
			return errors.New("cancelled")
		}
		k, rerr := in.Read(buf)
		if k > 0 {
			if _, werr := out.Write(buf[:k]); werr != nil {
				out.Close()
				os.Remove(part)
				return werr
			}
			n += int64(k)
			j.bytes.Add(int64(k))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			os.Remove(part)
			return rerr
		}
	}
	if err := out.Close(); err != nil {
		os.Remove(part)
		return err
	}
	if n != it.size {
		// the file changed while it was copied; keep what we have, the next backup takes it again
		j.log(fmt.Sprintf("changed while copying: %s", it.src))
	}
	if it.exists {
		// keep the older copy: <root>\_versions\<date>\C\...\file
		rel, _ := filepath.Rel(j.Root(), plainPath(it.dst))
		old := longPath(filepath.Join(j.Root(), "_versions", j.stamp, rel))
		if err := os.MkdirAll(filepath.Dir(old), 0o755); err == nil && os.Rename(it.dst, old) == nil {
			j.set(func(p *Progress) { p.Versioned++ })
		} else {
			os.Remove(it.dst)
		}
	}
	if err := os.Rename(part, it.dst); err != nil {
		os.Remove(part)
		return err
	}
	os.Chtimes(it.dst, time.Now(), it.mod)
	return nil
}

func (j *Job) finish(phase, msg string) {
	j.set(func(p *Progress) {
		p.Phase, p.Finished, p.Current = phase, time.Now(), ""
		if msg != "" {
			p.Message = msg
		}
	})
	s := j.Snapshot()
	j.log(fmt.Sprintf("Backup %s: %d files looked at, %d copied (%s), %d older copies kept, %d problems. %s",
		phase, s.FilesSeen, s.FilesDone, human(s.BytesDone), s.Versioned, s.ErrorCount, msg))
	j.mu.Lock()
	lines := strings.Join(j.logLines, "\r\n") + "\r\n\r\n"
	j.logLines = nil
	j.mu.Unlock()
	if f, err := os.OpenFile(filepath.Join(j.Root(), "keeper-log.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		f.WriteString(lines)
		f.Close()
	}
}

func shortErr(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	s := err.Error()
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

func human(b int64) string {
	const k = 1024
	switch {
	case b >= k*k*k*k:
		return fmt.Sprintf("%.2f TB", float64(b)/(k*k*k*k))
	case b >= k*k*k:
		return fmt.Sprintf("%.1f GB", float64(b)/(k*k*k))
	case b >= k*k:
		return fmt.Sprintf("%.1f MB", float64(b)/(k*k))
	case b >= k:
		return fmt.Sprintf("%.0f KB", float64(b)/k)
	}
	return fmt.Sprintf("%d B", b)
}

// FolderSize adds up a folder (for the "what takes space" list). It stops early when told to.
func FolderSize(dir string, skipCache bool, stop *atomic.Bool) (size int64, files int64) {
	j := &Job{SkipCache: skipCache}
	dir = longPath(dir)
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if stop != nil && stop.Load() {
			return errors.New("stop")
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if path != dir && j.skipName(d.Name(), true) {
				return filepath.SkipDir
			}
			return nil
		}
		if j.skipName(d.Name(), false) {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			size += fi.Size()
			files++
		}
		return nil
	})
	return
}
