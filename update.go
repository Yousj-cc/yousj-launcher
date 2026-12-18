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
	if cfg.DownloadURL == "" {
		return "", fmt.Errorf("有新版 v%s，但远程配置没填下载地址", cfg.LatestVersion)
	}
	setJob("running", "更新", "下载 v"+cfg.LatestVersion+"…", 20)
	updDir := filepath.Join(dataDir, "update")
	os.MkdirAll(updDir, 0o755)
	zipPath := filepath.Join(updDir, "YousjLauncher-v"+cfg.LatestVersion+".zip")
	// Always fetch fresh; remove any stale partial from a previous try.
	os.Remove(zipPath)
	if err := downloadFile(cfg.DownloadURL, zipPath, ""); err != nil {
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
	// Helper batch: wait for this process to exit, replace only the EXE
	// (YousjData beside it is untouched), then start the new version.
	bat := filepath.Join(updDir, "apply-update.bat")
	script := "@echo off\r\n" +
		"ping -n 3 127.0.0.1 >nul\r\n" +
		fmt.Sprintf("copy /y \"%s\" \"%s\" >nul\r\n", newExe, exePath) +
		fmt.Sprintf("start \"\" \"%s\"\r\n", exePath) +
		"del \"%~f0\"\r\n"
	if err := os.WriteFile(bat, []byte(script), 0o644); err != nil {
		return "", err
	}
	cmd := exec.Command("cmd", "/c", "start", "/min", "", bat)
	cmd.Dir = updDir
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动更新脚本失败：%v", err)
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
