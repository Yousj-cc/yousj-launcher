//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// createDesktopShortcut creates "Yousj Launcher.lnk" on the user's Desktop
// (honoring OneDrive-redirected desktops) pointing at the current EXE.
// The EXE embeds the Y icon, so IconLocation "<exe>,0" shows the Y mark.
// Paths travel via environment variables and the PowerShell script is pure
// ASCII, so Chinese install paths (e.g. a "迅雷下载" folder) cannot garble.
func createDesktopShortcut() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("找不到程序路径：%v", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	script := `$ErrorActionPreference='Stop';` +
		`$desktop=[Environment]::GetFolderPath('Desktop');` +
		`if(-not $desktop){throw 'desktop folder not found'};` +
		`$lnk=Join-Path $desktop 'Yousj Launcher.lnk';` +
		`$ws=New-Object -ComObject WScript.Shell;` +
		`$sc=$ws.CreateShortcut($lnk);` +
		`$sc.TargetPath=$env:YOUSJ_EXE;` +
		`$sc.WorkingDirectory=$env:YOUSJ_WORKDIR;` +
		`$sc.IconLocation=$env:YOUSJ_EXE+',0';` +
		`$sc.Description='Yousj Launcher';` +
		`$sc.Save();` +
		`Write-Output $lnk`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.Env = append(os.Environ(),
		"YOUSJ_EXE="+exe,
		"YOUSJ_WORKDIR="+filepath.Dir(exe),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("创建快捷方式失败：%s", strings.TrimSpace(string(out)))
	}
	lnk := strings.TrimSpace(string(out))
	if lnk == "" {
		return "", fmt.Errorf("创建快捷方式失败：没有返回路径")
	}
	if _, err := os.Stat(lnk); err != nil {
		return "", fmt.Errorf("快捷方式没生成：%v", err)
	}
	return lnk, nil
}
