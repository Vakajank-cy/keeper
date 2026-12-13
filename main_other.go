//go:build !windows

package main

import (
	"fmt"
	"time"
)

// On other systems Keeper runs as a small web page (used for development and tests).
func main() {
	a := &App{}
	a.load()
	url, err := a.serve()
	if err != nil {
		panic(err)
	}
	a.scanSizes()
	fmt.Println(url)
	go func() {
		for {
			info := checkForUpdate(updateRepo, appVersion, assetRx)
			updateMu.Lock()
			upd = info
			updateMu.Unlock()
			time.Sleep(12 * time.Hour)
		}
	}()
	select {}
}
