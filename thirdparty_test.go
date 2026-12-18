package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestThirdPartyCatalog(t *testing.T) {
	seen := map[string]bool{}
	rust := 0
	for _, tp := range thirdPartyGames {
		if tp.ID == "" || tp.Name == "" || tp.Tag == "" || tp.Desc == "" {
			t.Fatalf("incomplete entry: %+v", tp)
		}
		if seen[tp.ID] {
			t.Fatalf("duplicate id %s", tp.ID)
		}
		seen[tp.ID] = true
		if strings.Contains(tp.Tag, "Rust") {
			rust++
		}
		if tp.URL != "" {
			if !strings.HasPrefix(tp.URL, "https://") || tp.FileName == "" || len(tp.ExeNames) == 0 {
				t.Fatalf("downloadable entry missing fields: %+v", tp)
			}
		}
	}
	if rust < 2 {
		t.Fatalf("expected Rust entries (Pumpkin/Veloren), got %d", rust)
	}
}

func TestExtractZipSafeAndFindExe(t *testing.T) {
	dataDir = t.TempDir()
	zipPath := filepath.Join(t.TempDir(), "game.zip")
	f, _ := os.Create(zipPath)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("bin/luanti.exe")
	w.Write([]byte("MZ"))
	w2, _ := zw.Create("readme.txt")
	w2.Write([]byte("hi"))
	zw.Close()
	f.Close()
	tp := ThirdParty{ID: "luanti", ExeNames: []string{"luanti.exe"}}
	if err := extractZipSafe(zipPath, thirdPartyDir(tp.ID)); err != nil {
		t.Fatal(err)
	}
	if exe := findThirdPartyExe(tp); filepath.Base(exe) != "luanti.exe" {
		t.Fatalf("find exe = %q", exe)
	}
	// zip slip must be refused
	bad := filepath.Join(t.TempDir(), "bad.zip")
	bf, _ := os.Create(bad)
	bzw := zip.NewWriter(bf)
	bw, _ := bzw.Create("../evil.exe")
	bw.Write([]byte("MZ"))
	bzw.Close()
	bf.Close()
	if err := extractZipSafe(bad, thirdPartyDir("bad")); err == nil {
		t.Fatal("zip slip not refused")
	}
}
