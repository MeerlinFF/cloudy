package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"netease-music-mygo/internal/player"
)

// Set only by Run. The test binary must never inherit Cloudy's folders,
// previous app migrations, global key bindings, or Windows media session.
var multiBuild bool

const multiPortableDir = "Cloudy-P3-Data"

var multiStartupAlert = func(string) {}

var multiFolders = map[mygo.PathName]string{
	mygo.PathUserData: "data", mygo.PathCache: "cache", mygo.PathLogs: "logs",
	mygo.PathTemp: "temp", mygo.PathDownloads: "downloads", mygo.PathMusic: "music",
}

func prepareMultiBuild() error {
	multiBuild = true
	player.UseSeparateInstance()
	mygo.App.SetName("Cloudy Multi P3")
	if os.Getenv("CLOUDY_MCP_PROFILE") != "" {
		return nil // prepareIsolatedProfile supplies all of these for QA.
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	local, _ := os.UserCacheDir()
	root, err := multiProfileRoot(filepath.Dir(exe), local)
	if err != nil {
		return fmt.Errorf("无法创建测试版数据目录。请将整个文件夹解压到可写位置再打开。\n\n%w", err)
	}
	for key, sub := range multiFolders {
		mygo.App.SetPath(key, filepath.Join(root, sub))
	}
	// The stream spool and MyGo instance lock also use the process temp
	// folder directly. Do not change the user's Windows environment.
	if runtime.GOOS == "windows" {
		temp := filepath.Join(root, "temp")
		// MyGo uses the first runtime path where the full Unix domain
		// socket is shorter than 100 bytes. On Windows the generic /tmp
		// fallback is usually unavailable. Prefer a short writable path.
		for _, dir := range []string{temp, root, filepath.Dir(exe), os.TempDir()} {
			if len(filepath.Join(dir, "mygo--1-000000000000.sock")) >= 100 {
				continue
			}
			if dir != temp && dir != root {
				probe, e := os.CreateTemp(dir, ".multi-lock-*")
				if e != nil {
					continue
				}
				probe.Close()
				os.Remove(probe.Name())
			}
			if err := os.Setenv("XDG_RUNTIME_DIR", dir); err != nil {
				return err
			}
			break
		}
		for _, key := range []string{"TMP", "TEMP"} {
			if err := os.Setenv(key, temp); err != nil {
				return err
			}
		}
	}
	return nil
}

// A prior portable build may already be running without the MyGo lock.
// Only check this installation's own control socket. Skip dev, test and
// redirected sockets. Never read or copy the listener's account state.
func existingMultiWindow() bool {
	if !multiBuild || isolatedProfile || os.Getenv("CLOUDY_AUTOMATION_SOCKET") != "" {
		return false
	}
	dir, err := mygo.App.Path(mygo.PathTemp)
	if err != nil {
		return false
	}
	path := filepath.Join(dir, "cloudy-multi-p3.sock")
	if _, err = os.Stat(path); err != nil {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err != nil {
		return false
	}
	defer conn.Close()
	return showExistingMulti(conn, exe, !hasArg(os.Args, "--hidden"))
}

func showExistingMulti(conn net.Conn, exe string, show bool) bool {
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	send, receive := json.NewEncoder(conn), json.NewDecoder(conn)
	var hello struct {
		App struct {
			Name, Exe string
			Isolated  bool
		}
	}
	if send.Encode(automationRequest{Action: "hello"}) != nil || receive.Decode(&hello) != nil {
		return false
	}
	if hello.App.Isolated || hello.App.Name != "Cloudy Multi P3" || !strings.EqualFold(filepath.Clean(hello.App.Exe), filepath.Clean(exe)) {
		return false
	}
	if show {
		if send.Encode(automationRequest{Action: "show", Window: "main", Focus: true}) == nil {
			var ack struct{ Error string }
			_ = receive.Decode(&ack)
		}
	}
	return true
}

// Prefer a portable profile relative to the executable, never the working
// directory. Preserve an existing P3 user profile, and tolerate an app
// folder that is read-only. Neither candidate belongs to regular Cloudy.
func multiProfileRoot(exeDir, local string) (string, error) {
	portable := filepath.Join(exeDir, multiPortableDir)
	roots := []string{portable}
	if filepath.IsAbs(local) {
		previous := filepath.Join(local, "Cloudy-MultiListen-P3")
		roots = append(roots, previous)
		_, old := os.Stat(filepath.Join(previous, "data"))
		_, current := os.Stat(filepath.Join(portable, "data"))
		if old == nil && os.IsNotExist(current) {
			roots[0], roots[1] = roots[1], roots[0]
		}
	}
	var failures []error
	for _, root := range roots {
		if err := createMultiProfile(root); err != nil {
			failures = append(failures, err)
			continue
		}
		return root, nil
	}
	return "", errors.Join(failures...)
}

func createMultiProfile(root string) error {
	for _, sub := range multiFolders {
		dir := filepath.Join(root, sub)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		// MkdirAll also succeeds when an existing folder is read-only.
		f, err := os.CreateTemp(dir, ".cloudy-write-*")
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		if err := os.Remove(f.Name()); err != nil {
			return err
		}
	}
	return nil
}
