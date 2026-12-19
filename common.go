package main

import (
	"io/fs"
	"regexp"
	"sync"
)

const (
	appVersion = "1.1.0"
	updateRepo = "Vakajank-cy/keeper"
)

var (
	assetRx  = regexp.MustCompile(`(?i)^Keeper\.exe$`)
	upd      UpdateInfo
	updateMu sync.Mutex
)

func fsSub(f fs.FS, dir string) (fs.FS, error) { return fs.Sub(f, dir) }
