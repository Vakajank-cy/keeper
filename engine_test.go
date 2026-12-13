package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBackupIncrementalAndVersions(t *testing.T) {
	src, drive := t.TempDir(), t.TempDir()
	write(t, filepath.Join(src, "a.txt"), "one")
	write(t, filepath.Join(src, "sub", "b.txt"), "two")
	write(t, filepath.Join(src, "node_modules", "x.js"), "skip me")
	write(t, filepath.Join(src, "sub", "Thumbs.db"), "skip")
	os.Symlink(filepath.Join(src, "sub"), filepath.Join(src, "link"))

	j := &Job{Sources: []string{src}, Drive: drive, PC: "PC1", SkipCache: true}
	j.Run()
	p := j.Snapshot()
	if p.Phase != "done" || p.FilesDone != 2 || p.ErrorCount != 0 {
		t.Fatalf("first run: %+v", p)
	}
	b, err := os.ReadFile(j.dest(filepath.Join(src, "sub", "b.txt")))
	if err != nil || string(b) != "two" {
		t.Fatalf("copy missing: %v %q", err, b)
	}
	if _, err := os.Stat(j.dest(filepath.Join(src, "node_modules", "x.js"))); err == nil {
		t.Fatal("node_modules should be skipped")
	}

	// second run: nothing changed
	j2 := &Job{Sources: []string{src}, Drive: drive, PC: "PC1", SkipCache: true}
	j2.Run()
	if p := j2.Snapshot(); p.FilesToCopy != 0 || p.FilesDone != 0 {
		t.Fatalf("second run should copy nothing: %+v", p)
	}

	// change a file and delete another: new copy, old one kept, deleted one stays in the backup
	time.Sleep(10 * time.Millisecond)
	write(t, filepath.Join(src, "a.txt"), "one changed")
	os.Chtimes(filepath.Join(src, "a.txt"), time.Now(), time.Now().Add(time.Hour))
	os.Remove(filepath.Join(src, "sub", "b.txt"))
	j3 := &Job{Sources: []string{src}, Drive: drive, PC: "PC1", SkipCache: true}
	j3.Run()
	p = j3.Snapshot()
	if p.FilesDone != 1 || p.Versioned != 1 {
		t.Fatalf("third run: %+v", p)
	}
	if b, _ := os.ReadFile(j.dest(filepath.Join(src, "a.txt"))); string(b) != "one changed" {
		t.Fatalf("new version not copied: %q", b)
	}
	if _, err := os.Stat(j.dest(filepath.Join(src, "sub", "b.txt"))); err != nil {
		t.Fatal("a file deleted on the computer must stay in the backup")
	}
	vers, _ := filepath.Glob(filepath.Join(j.Root(), "_versions", "*"))
	if len(vers) != 1 {
		t.Fatalf("expected one versions folder, got %v", vers)
	}
	if _, err := os.Stat(filepath.Join(j.Root(), "keeper-log.txt")); err != nil {
		t.Fatal("log missing")
	}
}

func TestBackupDoesNotCopyItself(t *testing.T) {
	src := t.TempDir()
	write(t, filepath.Join(src, "f.txt"), "x")
	j := &Job{Sources: []string{src}, Drive: src, PC: "PC1"} // backup drive inside the source
	j.Run()
	j2 := &Job{Sources: []string{src}, Drive: src, PC: "PC1"}
	j2.Run()
	if p := j2.Snapshot(); p.FilesToCopy != 0 {
		t.Fatalf("backup copied its own files: %+v", p)
	}
}

func TestCancel(t *testing.T) {
	src, drive := t.TempDir(), t.TempDir()
	for i := 0; i < 50; i++ {
		write(t, filepath.Join(src, "d", string(rune('a'+i%26))+string(rune('a'+i/26))+".txt"), "data")
	}
	j := &Job{Sources: []string{src}, Drive: drive, PC: "PC1"}
	j.Cancel()
	j.Run()
	if p := j.Snapshot(); p.Phase != "cancelled" {
		t.Fatalf("want cancelled, got %s", p.Phase)
	}
}
