package app

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// gtk4Feed names the manifests of the Cloudy that draws with GTK 4.14, on
// MyGo 1.0: update-linux-<arch>-gtk4.json. This one draws with GTK 3, and
// update-linux-<arch>.json stays at the last that does, for the systems
// where the next cannot start (Ubuntu 22.04, Debian 12).
const gtk4Feed = "-gtk4"

// useUpdateFeed has the checks of a Linux with GTK 4.14 look for that
// Cloudy, and find this one's updates while there is none. The system is
// asked once, at the first check.
var useUpdateFeed = sync.OnceFunc(func() {
	if runtime.GOOS == "linux" && hasGTK414() {
		mygo.Updater.SetFeedVariant(gtk4Feed)
	}
})

// hasGTK414 reports whether the system has GTK 4.14 or later, by its cache
// of libraries: GTK 4 is not loaded, as the two GTKs don't go into one
// process. A system that doesn't tell (no ldconfig, as NixOS) counts as one
// without, and stays on the version that runs there.
func hasGTK414() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, ldconfig := range []string{"ldconfig", "/sbin/ldconfig", "/usr/sbin/ldconfig"} {
		out, err := exec.CommandContext(ctx, ldconfig, "-p").Output()
		if err != nil {
			continue
		}
		file, err := filepath.EvalSymlinks(gtk4Library(string(out), runtime.GOARCH))
		return err == nil && gtk414(file)
	}
	return false
}

// gtk4Library returns the path of GTK 4 for goarch in what ldconfig -p
// prints, or "" for none: a system may have the one of another
// architecture beside it, or alone.
func gtk4Library(libs, goarch string) string {
	arch := map[string]string{"amd64": "x86-64", "arm64": "AArch64"}[goarch]
	for line := range strings.Lines(libs) {
		name, path, ok := strings.Cut(strings.TrimSpace(line), " => ")
		if ok && arch != "" && strings.HasPrefix(name, "libgtk-4.so.1 (") && strings.Contains(name, arch) {
			return path
		}
	}
	return ""
}

// gtk4File is the file of GTK 4, named by GTK's build after its version:
// libgtk-4.so.1.1400.2 is 4.14.2, and libgtk-4.so.1.1307.0 4.13.7, of the
// versions on the way to 4.14.
var gtk4File = regexp.MustCompile(`^libgtk-4\.so\.1\.(\d+)\.\d+$`)

func gtk414(file string) bool {
	m := gtk4File.FindStringSubmatch(filepath.Base(file))
	if m == nil {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err == nil && n >= 1400
}
