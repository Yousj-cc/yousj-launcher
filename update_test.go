package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Simulates the real failure: the launcher lives in a Chinese-named
// folder (迅雷下载) and the downloaded new EXE must replace it.
func TestReplaceExecutableChinesePath(t *testing.T) {
	root := t.TempDir()
	installDir := filepath.Join(root, "迅雷下载", "YousjLauncher-v1.0.5")
	updDir := filepath.Join(installDir, "YousjData", "update")
	if err := os.MkdirAll(updDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(installDir, "YousjLauncher.exe")
	newExe := filepath.Join(updDir, "YousjLauncher-new.exe")
	if err := os.WriteFile(target, []byte("old-version"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newExe, []byte("new-version-1.0.6"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Data beside the EXE must survive the swap untouched.
	dataFile := filepath.Join(installDir, "YousjData", "settings.json")
	if err := os.WriteFile(dataFile, []byte(`{"username":"yousj"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := replaceExecutable(newExe, target); err != nil {
		t.Fatalf("replace in Chinese path failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-version-1.0.6" {
		t.Fatalf("target not replaced, got %q", got)
	}
	data, err := os.ReadFile(dataFile)
	if err != nil || string(data) != `{"username":"yousj"}` {
		t.Fatalf("user data touched: %q %v", data, err)
	}
	if _, err := os.Stat(target + ".update-tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file left behind: %v", err)
	}
}
