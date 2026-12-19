package main

// Updates from GitHub Releases, shared by Vakajank-cy's Go programs (Islet, Amber, Veil Server).
// It only reads public release information.

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type Release struct {
	Tag    string `json:"tag_name"`
	Body   string `json:"body"`
	URL    string `json:"html_url"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

// UpdateInfo is what the program shows to the user.
type UpdateInfo struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	Newer   bool   `json:"newer"`
	Notes   string `json:"notes"`
	Page    string `json:"page"`
	Asset   string `json:"asset"` // download address of the file this computer needs ("" = open the page)
	Error   string `json:"error,omitempty"`
}

var updateHTTP = &http.Client{Timeout: 10 * time.Minute}

// versionNewer reports whether version a is newer than b ("v1.10.0" > "1.9.2").
func versionNewer(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func versionParts(v string) [3]int {
	var out [3]int
	f := strings.FieldsFunc(strings.TrimPrefix(strings.TrimSpace(v), "v"), func(r rune) bool { return r == '.' || r == '-' })
	for i := 0; i < 3 && i < len(f); i++ {
		out[i], _ = strconv.Atoi(f[i])
	}
	return out
}

// releaseNotes keeps the "what's new" part of the release text, without the download table.
func releaseNotes(body string) string {
	body = strings.ReplaceAll(body, "\r", "")
	if i := regexp.MustCompile(`(?mi)^#{1,3}\s*(downloads?|atsisiųsti|files)\b`).FindStringIndex(body); i != nil {
		body = body[:i[0]]
	}
	lines := []string{}
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "|") {
			continue
		}
		lines = append(lines, strings.ReplaceAll(l, "**", ""))
	}
	s := strings.TrimSpace(regexp.MustCompile(`\n{3,}`).ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
	if len(s) > 700 {
		s = s[:700] + "…"
	}
	return s
}

// checkForUpdate asks GitHub for the latest release of repo ("Vakajank-cy/islet") and picks
// the release file whose name matches assetRx.
func checkForUpdate(repo, current string, assetRx *regexp.Regexp) UpdateInfo {
	info := UpdateInfo{Current: strings.TrimPrefix(current, "v")}
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", filepath.Base(repo)+"-updater")
	c := &http.Client{Timeout: 15 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		info.Error = "GitHub: HTTP " + strconv.Itoa(resp.StatusCode)
		return info
	}
	var rel Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		info.Error = err.Error()
		return info
	}
	return updateFromRelease(rel, current, assetRx)
}

func updateFromRelease(rel Release, current string, assetRx *regexp.Regexp) UpdateInfo {
	info := UpdateInfo{Current: strings.TrimPrefix(current, "v"), Latest: strings.TrimPrefix(rel.Tag, "v"), Page: rel.URL, Notes: releaseNotes(rel.Body)}
	info.Newer = versionNewer(info.Latest, info.Current)
	if runtime.GOOS == "windows" || os.Getenv("UPDATE_ANY_OS") == "1" {
		for _, a := range rel.Assets {
			if assetRx.MatchString(a.Name) {
				info.Asset = a.URL
				break
			}
		}
	}
	return info
}

// downloadUpdate fetches the new program next to the running one (name.exe.new).
// A .zip release is unpacked: the file called exeName inside it is used.
func downloadUpdate(url, exeName string, progress func(float64)) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	resp, err := updateHTTP.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	var buf bytes.Buffer
	total := resp.ContentLength
	chunk := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(chunk)
		buf.Write(chunk[:n])
		if progress != nil && total > 0 {
			progress(float64(buf.Len()) / float64(total))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	if total > 0 && int64(buf.Len()) != total {
		return "", errors.New("download incomplete")
	}
	data := buf.Bytes()
	if strings.HasSuffix(strings.ToLower(url), ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return "", err
		}
		data = nil
		for _, f := range zr.File {
			if strings.EqualFold(filepath.Base(f.Name), exeName) {
				rc, err := f.Open()
				if err != nil {
					return "", err
				}
				data, err = io.ReadAll(io.LimitReader(rc, 512<<20))
				rc.Close()
				if err != nil {
					return "", err
				}
			}
		}
		if data == nil {
			return "", errors.New(exeName + " not found in the download")
		}
	}
	if len(data) < 2 || (runtime.GOOS == "windows" && string(data[:2]) != "MZ") {
		return "", errors.New("the download is not a program")
	}
	next := self + ".new"
	if err := os.WriteFile(next, data, 0o755); err != nil {
		return "", err
	}
	return next, nil
}

// swapInUpdate puts the downloaded program in place of the running one:
// the running file is renamed to .old (Windows allows that), the new one takes its name.
func swapInUpdate(next string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	old := self + ".old"
	os.Remove(old)
	if err := os.Rename(self, old); err != nil {
		return "", err
	}
	if err := os.Rename(next, self); err != nil {
		os.Rename(old, self) // put the working one back
		return "", err
	}
	return self, nil
}

// restartAfterUpdate starts the new program once this one has closed, then exits.
// The short wait lets single-instance programs (one Amber at a time) start cleanly.
// (ping, not timeout: timeout fails at once when there is no console window.)
func restartAfterUpdate(self string, args []string) {
	if runtime.GOOS == "windows" {
		q := `"` + self + `"`
		for _, a := range args {
			q += ` "` + strings.ReplaceAll(a, `"`, ``) + `"`
		}
		cmd := exec.Command("cmd.exe", "/c", "ping -n 4 127.0.0.1 >nul & start \"\" "+q)
		hideWindow(cmd)
		cmd.Start()
	} else {
		cmd := exec.Command(self, args...)
		cmd.Start()
	}
}

// cleanupOldUpdate removes the previous program file left by an update.
func cleanupOldUpdate() {
	if self, err := os.Executable(); err == nil {
		os.Remove(self + ".old")
		os.Remove(self + ".new")
	}
}
