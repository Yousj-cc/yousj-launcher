//go:build !windows

package main

import "errors"

func createDesktopShortcut() (string, error) {
	return "", errors.New("桌面快捷方式只支持 Windows")
}
