package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	if runtime.GOOS != "windows" {
		return "", fmt.Errorf("自动更新只支持 Windows")
	}
	setJob("running", "更新", "下载 v"+cfg.LatestVersion+" 安装包…", 5)
	updDir := filepath.Join(dataDir, "update")
	os.MkdirAll(updDir, 0o755)
	setupPath := filepath.Join(updDir, "YousjLauncher-Setup-v"+cfg.LatestVersion+".exe")
	os.Remove(setupPath)
	if err := downloadSetup(cfg.DownloadURL, setupPath, cfg.LatestVersion); err != nil {
		return "", err
	}
	// Verify we really got a Windows installer EXE, not an error page or
	// the portable zip (a wrong download used to fail silently on launch).
	if err := verifySetupExe(setupPath); err != nil {
		return "", err
	}
	setJob("running", "更新", "安装包已下载，正在打开安装引导，数据保留…", 95)
	logf("[更新] v%s 安装包 %s 下载完成，正在打开安装引导", cfg.LatestVersion, setupPath)
	cmd := exec.Command(setupPath)
	cmd.Dir = updDir
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("打开安装包失败：%v（安装包在 %s，可手动双击）", err, setupPath)
	}
	// Confirm the installer actually stayed up before we exit; if it died
	// instantly (blocked by antivirus etc.) say so instead of vanishing.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return "", fmt.Errorf("安装引导刚打开就退出了：%v（安装包在 %s，可手动双击，杀毒软件可能拦截）", err, setupPath)
	case <-time.After(1200 * time.Millisecond):
	}
	logf("[更新] v%s 安装引导已打开，旧版将被自动关闭并覆盖，数据目录 %s 原样保留", cfg.LatestVersion, dataDir)
	os.Exit(0)
	return "", nil
}

func httpNewRequest(u string) (*http.Request, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err == nil {
		req.Header.Set("User-Agent", userAgent)
	}
	return req, err
}

// downloadSetup downloads the installer with visible progress so a slow
// link never looks like "nothing happened".
func downloadSetup(u, dest, version string) error {
	tmp := dest + ".part"
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, _ := httpNewRequest(u)
		resp, err := dlClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		f, err := os.Create(tmp)
		if err != nil {
			resp.Body.Close()
			return fmt.Errorf("下载安装包失败：%v", err)
		}
		total := resp.ContentLength
		var got int64
		buf := make([]byte, 256*1024)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				if _, werr := f.Write(buf[:n]); werr != nil {
					f.Close()
					resp.Body.Close()
					return fmt.Errorf("下载安装包失败：%v", werr)
				}
				got += int64(n)
				pct := 50
				if total > 0 {
					pct = 5 + int(85*got/total)
				}
				setJob("running", "更新",
					fmt.Sprintf("下载 v%s 安装包 %.1f/%.1f MB…", version,
						float64(got)/1048576, float64(max64(total, got))/1048576), pct)
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				lastErr = rerr
				break
			}
		}
		f.Close()
		resp.Body.Close()
		if lastErr != nil {
			continue
		}
		if err := os.Rename(tmp, dest); err != nil {
			return fmt.Errorf("下载安装包失败：%v", err)
		}
		return nil
	}
	return fmt.Errorf("下载安装包失败：%v", lastErr)
}

func verifySetupExe(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("安装包下载后打不开：%v", err)
	}
	defer f.Close()
	st, _ := f.Stat()
	head := make([]byte, 2)
	if _, err := io.ReadFull(f, head); err != nil || head[0] != 'M' || head[1] != 'Z' || st.Size() < 1<<20 {
		return fmt.Errorf("下载到的不是安装包（大小 %d 字节），链接可能已过期，稍后再试", st.Size())
	}
	return nil
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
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
