package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Self-update: only the EXE is replaced. All user data (account, installed
// versions, saves, mods, settings, pending mods) lives in YousjData next
// to the EXE and is never touched by the update; settings are also backed
// up before replacing.

func fetchRemoteConfigFresh() (RemoteConfig, error) {
	b, err := httpGet("https://yousj.cc/launcher-api/config.json")
	if err != nil {
		return RemoteConfig{}, err
	}
	var c RemoteConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return RemoteConfig{}, err
	}
	if len(c.Servers) > 0 {
		remoteConfig = c
	}
	return c, nil
}

func versionNewer(latest, current string) bool {
	parse := func(v string) []int {
		var out []int
		for _, p := range strings.Split(strings.TrimPrefix(v, "v"), ".") {
			n, _ := strconv.Atoi(p)
			out = append(out, n)
		}
		return out
	}
	a, b := parse(latest), parse(current)
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// checkAndUpdate returns a status message. When a newer version exists it
// downloads it, swaps the EXE and restarts (this process exits).
func checkAndUpdate() (string, error) {
	cfg, err := fetchRemoteConfigFresh()
	if err != nil {
		return "", fmt.Errorf("检查更新失败：%v", err)
	}
	if cfg.LatestVersion == "" || !versionNewer(cfg.LatestVersion, launcherVersion) {
		return "已是最新版 v" + launcherVersion, nil
	}
	// downloadUrl points at the installer; auto-update swaps the EXE from
	// the portable zip when available.
	updateURL := cfg.PortableURL
	if updateURL == "" {
		updateURL = cfg.DownloadURL
	}
	if updateURL == "" {
		return "", fmt.Errorf("有新版 v%s，但远程配置没填下载地址", cfg.LatestVersion)
	}
	setJob("running", "更新", "下载 v"+cfg.LatestVersion+"…", 20)
	updDir := filepath.Join(dataDir, "update")
	os.MkdirAll(updDir, 0o755)
	zipPath := filepath.Join(updDir, "YousjLauncher-v"+cfg.LatestVersion+".zip")
	// Always fetch fresh; remove any stale partial from a previous try.
	os.Remove(zipPath)
	if err := downloadFile(updateURL, zipPath, ""); err != nil {
		return "", fmt.Errorf("下载更新失败：%v", err)
	}
	newExe := filepath.Join(updDir, "YousjLauncher-new.exe")
	if err := extractExeFromZip(zipPath, newExe); err != nil {
		return "", err
	}
	// Back up account/settings before swapping (data dir itself is kept).
	backupDir := filepath.Join(updDir, "backup-data")
	os.MkdirAll(backupDir, 0o755)
	for _, name := range []string{"settings.json", "microsoft-session.json"} {
		copyFile(filepath.Join(dataDir, name), filepath.Join(backupDir, name))
	}
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	setJob("running", "更新", "v"+cfg.LatestVersion+" 下载完成，正在重启新版，数据保留…", 90)
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("自动更新只支持 Windows")
	}
	// No batch script: cmd.exe reads .bat files in the legacy code page,
	// which garbles Chinese install paths (e.g. 迅雷下载). Instead the
	// freshly downloaded EXE runs in helper mode; paths travel as native
	// Unicode process arguments, so any install folder works.
	cmd := exec.Command(newExe, applyUpdateArg, exePath)
	cmd.Dir = updDir
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动更新助手失败：%v", err)
	}
	logf("[更新] 新版 v%s 已下载，重启中，数据目录 %s 原样保留", cfg.LatestVersion, dataDir)
	os.Exit(0)
	return "", nil
}

func extractExeFromZip(zipPath, dest string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("更新包打不开：%v", err)
	}
	defer r.Close()
	for _, f := range r.File {
		if strings.EqualFold(filepath.Base(f.Name), "YousjLauncher.exe") {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			os.MkdirAll(filepath.Dir(dest), 0o755)
			out, err := os.Create(dest)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, rc); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		}
	}
	return fmt.Errorf("更新包里没有 YousjLauncher.exe")
}

// applyUpdateArg switches the freshly downloaded EXE into self-update
// helper mode: wait for the old process to exit, replace only the target
// EXE (YousjData beside it is untouched), then start the new version.
const applyUpdateArg = "--yousj-apply-update"

// maybeRunUpdateHelper handles helper mode at process start. It returns
// true when this process was the helper and must not open the GUI.
func maybeRunUpdateHelper() bool {
	if len(os.Args) < 3 || os.Args[1] != applyUpdateArg {
		return false
	}
	target := os.Args[2]
	if err := applyUpdate(target); err != nil {
		// Leave a trace next to the helper and try to start whatever
		// EXE is at the target so the user is not left with nothing.
		if self, e := os.Executable(); e == nil {
			os.WriteFile(filepath.Join(filepath.Dir(self), "update-error.txt"),
				[]byte(err.Error()), 0o644)
		}
		startExe(target)
	}
	return true
}

func applyUpdate(target string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Base(target), "YousjLauncher.exe") {
		return fmt.Errorf("更新目标不对：%s", target)
	}
	if strings.EqualFold(self, target) {
		return startExe(target)
	}
	// The old process exits right after launching us; retry until its
	// EXE is unlocked, then swap atomically via a temp file beside it.
	deadline := time.Now().Add(60 * time.Second)
	for {
		err = replaceExecutable(self, target)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("替换旧版失败：%v", err)
		}
		time.Sleep(300 * time.Millisecond)
	}
	return startExe(target)
}

// replaceExecutable copies src over dst through a temp file in dst's
// folder, so a failed copy never leaves a half-written EXE behind.
func replaceExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".update-tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func startExe(path string) error {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	return cmd.Start()
}
