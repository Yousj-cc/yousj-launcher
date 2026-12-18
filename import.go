package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Detect Minecraft versions installed by other launchers (official
// .minecraft, PCL, HMCL, ...) and import them so they launch directly
// without re-downloading. Runs once on first start and on demand from
// Settings. Import merges libraries/assets (missing files only, hardlink
// first) and copies version json/jar plus isolated mods/saves.

func candidateMinecraftRoots() []string {
	var roots []string
	add := func(p string) {
		if p == "" {
			return
		}
		for _, r := range roots {
			if strings.EqualFold(r, p) {
				return
			}
		}
		roots = append(roots, p)
	}
	home, _ := os.UserHomeDir()
	if appData := os.Getenv("APPDATA"); appData != "" {
		add(filepath.Join(appData, ".minecraft"))
	}
	add(filepath.Join(home, ".minecraft"))
	// shallow scan of common places for .minecraft folders (PCL/HMCL keep
	// the game folder next to the launcher or wherever the user put it)
	searchDirs := []string{home,
		filepath.Join(home, "Desktop"), filepath.Join(home, "Documents"),
		filepath.Join(home, "Downloads")}
	if runtime.GOOS == "windows" {
		for _, d := range []string{`C:\`, `D:\`, `E:\`, `F:\`} {
			searchDirs = append(searchDirs, d)
		}
	}
	for _, base := range searchDirs {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			low := strings.ToLower(name)
			if name == ".minecraft" {
				add(filepath.Join(base, name))
				continue
			}
			if strings.Contains(low, "minecraft") || strings.Contains(low, "pcl") ||
				strings.Contains(low, "hmcl") || low == "mc" || strings.Contains(low, "启动器") {
				add(filepath.Join(base, name, ".minecraft"))
				add(filepath.Join(base, name))
				// one more level down
				sub, _ := os.ReadDir(filepath.Join(base, name))
				for _, s := range sub {
					if s.IsDir() && s.Name() == ".minecraft" {
						add(filepath.Join(base, name, s.Name()))
					}
				}
			}
		}
	}
	// keep only real game folders, never our own data dir
	var out []string
	for _, r := range roots {
		if _, err := os.Stat(filepath.Join(r, "versions")); err != nil {
			continue
		}
		if abs, err := filepath.Abs(r); err == nil {
			if dabs, err := filepath.Abs(dataDir); err == nil && strings.EqualFold(abs, dabs) {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// importExistingVersions scans other launchers and imports every version
// not already present. Returns imported version IDs.
func importExistingVersions() []string {
	var imported []string
	for _, root := range candidateMinecraftRoots() {
		entries, err := os.ReadDir(filepath.Join(root, "versions"))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			id := e.Name()
			srcJSON := filepath.Join(root, "versions", id, id+".json")
			b, err := os.ReadFile(srcJSON)
			if err != nil {
				continue
			}
			var v VersionJSON
			if json.Unmarshal(b, &v) != nil || v.MainClass == "" && v.InheritsFrom == "" {
				continue
			}
			dstJSON := filepath.Join(versionsDir(), id, id+".json")
			if _, err := os.Stat(dstJSON); err == nil {
				continue // already have it
			}
			if err := importOneVersion(root, id, &v); err != nil {
				logf("[导入] %s 导入失败：%v", id, err)
				continue
			}
			imported = append(imported, id)
			logf("[导入] 已从 %s 导入版本 %s，可直接启动", root, id)
		}
	}
	if len(imported) > 0 {
		setJob("done", "导入已有版本", fmt.Sprintf("检测到并导入 %d 个已有版本：%s，不用重新下载",
			len(imported), strings.Join(imported, "、")), 100)
	}
	return imported
}

func importOneVersion(root, id string, v *VersionJSON) error {
	srcDir := filepath.Join(root, "versions", id)
	dstDir := filepath.Join(versionsDir(), id)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	// version json + jar (jar may live under the base version for loaders)
	for _, name := range []string{id + ".json", id + ".jar"} {
		src := filepath.Join(srcDir, name)
		if _, err := os.Stat(src); err == nil {
			if err := linkOrCopy(src, filepath.Join(dstDir, name)); err != nil {
				return err
			}
		}
	}
	// parent version for Fabric/Forge profiles
	if v.InheritsFrom != "" {
		parentJSON := filepath.Join(root, "versions", v.InheritsFrom, v.InheritsFrom+".json")
		if b, err := os.ReadFile(parentJSON); err == nil {
			var pv VersionJSON
			if json.Unmarshal(b, &pv) == nil {
				if _, err := os.Stat(filepath.Join(versionsDir(), v.InheritsFrom, v.InheritsFrom+".json")); err != nil {
					importOneVersion(root, v.InheritsFrom, &pv)
				}
			}
		}
	}
	// merge libraries + assets (only missing files)
	mergeTree(filepath.Join(root, "libraries"), librariesDir())
	mergeTree(filepath.Join(root, "assets"), assetsDir())
	// isolated instance content (PCL/HMCL version isolation)
	inst := instanceDir(id)
	os.MkdirAll(filepath.Join(inst, "mods"), 0o755)
	os.MkdirAll(filepath.Join(inst, "saves"), 0o755)
	mergeTree(filepath.Join(srcDir, "mods"), filepath.Join(inst, "mods"))
	mergeTree(filepath.Join(srcDir, "saves"), filepath.Join(inst, "saves"))
	loader := "vanilla"
	low := strings.ToLower(id + " " + v.MainClass)
	if strings.Contains(low, "fabric") {
		loader = "fabric"
	} else if strings.Contains(low, "forge") || strings.Contains(low, "neoforge") {
		loader = "forge"
	}
	base := id
	if v.InheritsFrom != "" {
		base = v.InheritsFrom
	}
	writeProfileMeta(id, base, loader, "")
	return nil
}

// mergeTree links/copies files from src into dst, skipping existing ones.
func mergeTree(src, dst string) {
	filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return nil
		}
		target := filepath.Join(dst, rel)
		if _, err := os.Stat(target); err == nil {
			return nil
		}
		os.MkdirAll(filepath.Dir(target), 0o755)
		linkOrCopy(path, target)
		return nil
	})
}

func linkOrCopy(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".importing"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	out.Close()
	return os.Rename(tmp, dst)
}

// maybeImportOnFirstRun detects other launchers' versions once.
func maybeImportOnFirstRun() {
	flag := filepath.Join(dataDir, ".import-checked")
	if _, err := os.Stat(flag); err == nil {
		return
	}
	os.WriteFile(flag, []byte("1"), 0o644)
	go func() {
		imported := importExistingVersions()
		if len(imported) == 0 {
			logf("[导入] 没检测到其他启动器的已有版本")
		}
	}()
}

func joinComma(items []string) string { return strings.Join(items, "、") }
