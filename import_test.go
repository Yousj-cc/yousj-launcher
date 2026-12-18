package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Simulates PCL/HMCL/official .minecraft with an existing version:
// import must recognise it without re-downloading.
func TestImportExistingVersions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	mc := filepath.Join(home, ".minecraft")
	vdir := filepath.Join(mc, "versions", "1.21.11")
	os.MkdirAll(vdir, 0o755)
	os.WriteFile(filepath.Join(vdir, "1.21.11.json"),
		[]byte(`{"id":"1.21.11","mainClass":"net.minecraft.client.main.Main","libraries":[]}`), 0o644)
	os.WriteFile(filepath.Join(vdir, "1.21.11.jar"), []byte("jar"), 0o644)
	os.MkdirAll(filepath.Join(vdir, "mods"), 0o755)
	os.WriteFile(filepath.Join(vdir, "mods", "sodium.jar"), []byte("mod"), 0o644)
	os.MkdirAll(filepath.Join(mc, "libraries", "a"), 0o755)
	os.WriteFile(filepath.Join(mc, "libraries", "a", "lib.jar"), []byte("lib"), 0o644)

	old := dataDir
	dataDir = filepath.Join(t.TempDir(), "YousjData")
	defer func() { dataDir = old }()
	os.MkdirAll(versionsDir(), 0o755)

	imported := importExistingVersions()
	if len(imported) != 1 || imported[0] != "1.21.11" {
		t.Fatalf("imported %v", imported)
	}
	if _, err := os.Stat(filepath.Join(versionsDir(), "1.21.11", "1.21.11.jar")); err != nil {
		t.Fatal("jar not imported")
	}
	if _, err := os.Stat(filepath.Join(librariesDir(), "a", "lib.jar")); err != nil {
		t.Fatal("library not merged")
	}
	if _, err := os.Stat(filepath.Join(instanceDir("1.21.11"), "mods", "sodium.jar")); err != nil {
		t.Fatal("isolated mod not imported")
	}
	if got := scanInstalled(); len(got) != 1 || !got[0].Ready {
		t.Fatalf("scanInstalled %+v", got)
	}
	// second run imports nothing new
	if again := importExistingVersions(); len(again) != 0 {
		t.Fatalf("re-import %v", again)
	}
}
