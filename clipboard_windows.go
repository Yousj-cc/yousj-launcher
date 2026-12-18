//go:build windows

package main

import (
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

// copyToClipboard puts text on the Windows clipboard via clip.exe.
// clip.exe reads stdin in the OEM code page, which garbles Chinese
// UTF-8; feeding UTF-16LE with BOM makes it store the text correctly.
func copyToClipboard(text string) error {
	u := utf16.Encode([]rune(text))
	buf := make([]byte, 0, len(u)*2+2)
	buf = append(buf, 0xFF, 0xFE)
	for _, c := range u {
		buf = append(buf, byte(c), byte(c>>8))
	}
	cmd := exec.Command("clip")
	cmd.Stdin = strings.NewReader(string(buf))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

// openURL opens url in the default browser.
func openURL(url string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}
