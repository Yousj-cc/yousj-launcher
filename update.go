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
// downloads the EXE installer package and launches it; the user walks the
// install/upgrade wizard themselves (choose path, tick options, overwrite
// the old version). No silent background replacement. The installer
// preserves all data: downloaded Minecraft versions, saves, mods, settings.
func checkAndUpdate() (string, error) {
	cfg, err := fetchRemoteConfigFresh()
	if err != nil {
		return "", fmt.Errorf("检查更新失败：%v", err)
	}
	if cfg.LatestVersion == "" || !versionNewer(cfg.LatestVersion, launcherVersion) {
		return "已是最新版 v" + launcherVersion, nil
	}
	if cfg.DownloadURL == "" {
		return "", fmt.Errorf("有新版 v%s，但远程配置没填安装包地址", cfg.LatestVersion)
	}
	setJob("running", "更新", "下载 v"+cfg.LatestVersion+" 安装包…", 20)
	updDir := filepath.Join(dataDir, "update")
	os.MkdirAll(updDir, 0o755)
	setupPath := filepath.Join(updDir, "YousjLauncher-Setup-v"+cfg.LatestVersion+".exe")
	os.Remove(setupPath)
	if err := downloadFile(cfg.DownloadURL, setupPath, ""); err != nil {
		return "", fmt.Errorf("下载安装包失败：%v", err)
	}
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("自动更新只支持 Windows")
	}
	setJob("running", "更新", "安装包已下载，正在打开安装引导，数据保留…", 90)
	cmd := exec.Command(setupPath)
	cmd.Dir = updDir
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("打开安装包失败：%v", err)
	}
	logf("[更新] v%s 安装包已打开，用户走安装/覆盖升级流程，数据目录 %s 原样保留", cfg.LatestVersion, dataDir)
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
