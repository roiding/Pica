package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/proc"
)

// lsregister is the tool that edits LaunchServices' list of apps; -u on a
// path takes that path off the list, whether or not it still exists.
const lsregister = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"

// unregister has LaunchServices forget an app at path, as best it can: a
// missing tool or a failure leaves things as they were, and never holds
// an update up for long. Tests stand in for it.
var unregister = func(path string) {
	if runtime.GOOS != "darwin" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	proc.CommandContext(ctx, lsregister, "-u", path).Run()
}

// forgotMarker, in magpie's cache, records that ForgetOldStaging has run.
const forgotMarker = "launchservices-forgot-staging"

// ForgetOldStaging has LaunchServices forget the apps updates before
// #3965 left on its list: the new version unpacked as
// .pica-update/app/Pica.app and the old one moved aside to
// .pica-update/old.app, beside bundle or in magpie's cache. Their
// folders are gone, but Spotlight listed each as another magpie. It runs
// once, and nothing waits on it.
func ForgetOldStaging(bundle string) {
	if runtime.GOOS != "darwin" || bundle == "" {
		return
	}
	marker := filepath.Join(appdir.Cache(), forgotMarker)
	dirs := []string{filepath.Join(filepath.Dir(bundle), ".pica-update")}
	if cache, err := appdir.SystemCache(); err == nil {
		dirs = append(dirs, filepath.Join(cache, "update"))
	}
	// Only forget bundles that are already gone. An installed Magpie, or
	// its staging folder beside Pica, is never touched.
	if _, err := os.Stat(marker); err == nil {
		return
	}
	for _, d := range dirs {
		for _, app := range []string{filepath.Join(d, "app", "Pica.app"), filepath.Join(d, "old.app")} {
			if _, err := os.Lstat(app); errors.Is(err, os.ErrNotExist) {
				unregister(app)
			}
		}
	}
	os.MkdirAll(filepath.Dir(marker), 0o755)
	os.WriteFile(marker, nil, 0o644)
}
