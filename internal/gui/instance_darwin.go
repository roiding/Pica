package gui

import (
	"log"
	"os"
	"time"

	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/update"
)

const bundleID = "com.roiding.pica"

// runningAlready is whether another Pica, this same one on this config,
// is running; then this launch hands over to it and ends. Wails has no
// single instance on the Mac, and Pica can be started twice there: by
// its own open at login (a LaunchAgent that runs the binary) and by a
// Login Item the user added, or by the Mac reopening it after a shutdown
// it wasn't quit for. A start at login just ends; one for the window has
// the running Pica show its window (the Dock's reopen), and a pica:// or
// legacy magpie:// link is handed to Pica's bundle, never Magpie's.
func runningAlready(showMain bool, link string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	lock := instanceLock(settings.Dir(), exe)
	held, err := holdInstance(lock)
	if err != nil {
		log.Println("one pica:", err)
		return false
	}
	if held {
		return false
	}
	log.Println("pica is running already; handing over to it")
	switch {
	case link != "":
		// By bundle id: even a legacy magpie:// link reaches Pica, never a
		// separately installed Magpie.
		proc.Command("open", "-b", bundleID, link).Run()
	case showMain:
		// once in a while at most, so an open that started another of
		// these (were the running one not known to the Mac) can't go on
		stamp := lock + ".shown"
		if fi, err := os.Stat(stamp); err == nil && time.Since(fi.ModTime()) < 10*time.Second {
			break
		}
		os.WriteFile(stamp, nil, 0o600)
		os.Chtimes(stamp, time.Now(), time.Now())
		// by its bundle id: the Pica running may be another copy of the
		// app, which opening this one's path wouldn't reach
		if update.Bundle() != "" {
			proc.Command("open", "-b", bundleID).Run()
		}
	}
	return true
}
