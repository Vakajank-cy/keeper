package main

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestVersionNewer(t *testing.T) {
	yes := [][2]string{{"1.2.0", "1.1.9"}, {"v2.0", "1.9.9"}, {"1.10.0", "1.9.0"}, {"9.0.0", "1.2.3"}}
	no := [][2]string{{"1.1.0", "1.1.0"}, {"1.0.9", "1.1.0"}, {"v1.2.0", "1.2.0"}}
	for _, c := range yes {
		if !versionNewer(c[0], c[1]) {
			t.Errorf("%s should be newer than %s", c[0], c[1])
		}
	}
	for _, c := range no {
		if versionNewer(c[0], c[1]) {
			t.Errorf("%s should not be newer than %s", c[0], c[1])
		}
	}
}

func TestReleaseNotes(t *testing.T) {
	body := "**New in 1.2:** chat and files.\r\n\r\n## Downloads\r\n| a | b |\r\n|---|---|\r\n| Windows | `x.exe` |\r\n"
	if got := releaseNotes(body); got != "New in 1.2: chat and files." {
		t.Errorf("notes = %q", got)
	}
}

func TestPickAndDownload(t *testing.T) {
	os.Setenv("UPDATE_ANY_OS", "1")
	exe := append([]byte("MZ"), bytes.Repeat([]byte{7}, 5000)...)
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create("Amber.exe")
	w.Write(exe)
	w2, _ := zw.Create("README.md")
	w2.Write([]byte("hi"))
	zw.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".zip") {
			w.Write(zbuf.Bytes())
			return
		}
		w.Write(exe)
	}))
	defer srv.Close()
	rel := Release{Tag: "v1.2.0", URL: "https://github.com/x/y/releases/tag/v1.2.0"}
	rel.Assets = append(rel.Assets, struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	}{"Amber-Windows.zip", srv.URL + "/Amber-Windows.zip", 0})
	info := updateFromRelease(rel, "1.1.0", regexp.MustCompile(`(?i)^Amber-Windows\.zip$`))
	if !info.Newer || info.Latest != "1.2.0" || info.Asset == "" {
		t.Fatalf("info = %+v", info)
	}
	if updateFromRelease(rel, "1.2.0", regexp.MustCompile(`x`)).Newer {
		t.Error("same version is not newer")
	}
	var last float64
	next, err := downloadUpdate(info.Asset, "Amber.exe", func(f float64) { last = f })
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(next)
	got, _ := os.ReadFile(next)
	if !bytes.Equal(got, exe) || last != 1 {
		t.Errorf("zip download: %d bytes, progress %v", len(got), last)
	}
	next2, err := downloadUpdate(srv.URL+"/Islet.exe", "Islet.exe", nil)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(next2)
	if _, err := downloadUpdate(srv.URL+"/Amber-Windows.zip", "Missing.exe", nil); err == nil {
		t.Error("a zip without the program should fail")
	}
}
