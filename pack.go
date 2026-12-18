package main

// Modrinth download helpers for mod / shader pack / resource pack search
// results. Everything comes from the official Modrinth CDN; shader packs
// land in shaderpacks, resource packs in resourcepacks.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// gameVersionCandidates: exact first, then major.minor (e.g. 26.4.1 -> 26.4).
func gameVersionCandidates(mc string) []string {
	out := []string{mc}
	parts := strings.Split(mc, ".")
	// 26.4.1 -> 26.4 is the same drop; 1.21.11 -> 1.21 is NOT, never strip 1.x.
	if len(parts) > 2 && parts[0] != "1" {
		out = append(out, strings.Join(parts[:2], "."))
	}
	return out
}

// modrinthBest finds the newest release of a project for a game version +
// loader. allowOlder lets shader packs fall back to any older game version
// (packs are version-tolerant); mods must match exact or major.minor.
func modrinthBest(slugs []string, mc, loader string, allowOlder bool) (modrinthVersion, string, error) {
	var lastErr error
	for _, slug := range slugs {
		for _, cand := range gameVersionCandidates(mc) {
			versions, err := modrinthVersions(slug, cand, loader)
			if err != nil {
				lastErr = err
				continue
			}
			for _, v := range versions {
				if v.VersionType == "release" {
					return v, slug, nil
				}
			}
			if len(versions) > 0 {
				return versions[0], slug, nil
			}
		}
		if allowOlder {
			versions, err := modrinthVersions(slug, "", "")
			if err == nil {
				for _, v := range versions {
					if v.VersionType == "release" && containsStr(v.Loaders, loader) {
						return v, slug, nil
					}
				}
			} else {
				lastErr = err
			}
		}
	}
	if lastErr != nil {
		return modrinthVersion{}, "", lastErr
	}
	return modrinthVersion{}, "", fmt.Errorf("没有适用于 %s + %s 的版本", mc, loader)
}

// installModrinthFile downloads one project file into destDir, official CDN
// only, sha512 verified by downloadFile. Returns the filename.
func installModrinthFile(slugs []string, mc, loader, destDir string, allowOlder bool) (string, error) {
	v, slug, err := modrinthBest(slugs, mc, loader, allowOlder)
	if err != nil {
		return "", fmt.Errorf("%s: %w", slugs[0], err)
	}
	fileURL, filename, sha, ok := v.primaryFile()
	if !ok {
		return "", fmt.Errorf("%s 没有可下载文件", slug)
	}
	if !strings.HasPrefix(fileURL, "https://cdn.modrinth.com/") {
		return "", fmt.Errorf("%s 下载地址不是 Modrinth 官方源，已拦下", slug)
	}
	if err := downloadFile(fileURL, filepath.Join(destDir, filename), sha); err != nil {
		return "", err
	}
	logf("[下载] %s %s -> %s", slug, v.VersionNumber, filename)
	return filename, nil
}

// ---------- 进服自动光影 ----------
// 点进我们服务器时自动检查并下载 Fabric + Iris + Sodium +
// Complementary Unbound 光影（Modrinth 官方源），装好启用再启动进服。
// 已装的只校验 sha512 跳过下载（downloadFile 本身就是这个行为）。

// fabricProfileFor returns a Fabric profile ID for the base version,
// installing Fabric first when none exists yet.
func fabricProfileFor(base string) (string, error) {
	for _, iv := range scanInstalled() {
		if iv.Loader == "fabric" && iv.Base == base {
			return iv.ID, nil
		}
	}
	if err := installFabric(base); err != nil {
		return "", err
	}
	for _, iv := range scanInstalled() {
		if iv.Loader == "fabric" && iv.Base == base {
			return iv.ID, nil
		}
	}
	return "", fmt.Errorf("Fabric 装完没找到档案（%s）", base)
}

// pruneOld removes older builds of the same project so Fabric never loads
// two Iris/Sodium copies at once. keep is the current filename.
func pruneOld(dir string, prefixes []string, keep string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		low := strings.ToLower(name)
		if name == keep {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(low, p) {
				os.Remove(filepath.Join(dir, name))
				logf("[光影] 清掉旧版 %s", name)
			}
		}
	}
}

// enableIrisShader writes config/iris.properties so the game starts with
// shaders on and Complementary Unbound selected.
func enableIrisShader(profileID, shaderFile string) error {
	dir := filepath.Join(instanceDir(profileID), "config")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "iris.properties")
	lines := []string{}
	if b, err := os.ReadFile(path); err == nil {
		for _, ln := range strings.Split(string(b), "\n") {
			t := strings.TrimSpace(ln)
			if strings.HasPrefix(t, "enableShaders=") || strings.HasPrefix(t, "shaderPack=") {
				continue
			}
			if t != "" {
				lines = append(lines, ln)
			}
		}
	}
	lines = append(lines, "enableShaders=true", "shaderPack="+shaderFile)
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// ensureShaderForJoin makes sure the profile used to join our server has
// Fabric + Iris + Sodium + Complementary Unbound ready and enabled.
// Returns the profile ID to launch (may differ from the picked one when
// the pick was vanilla/Forge: a Fabric profile of the same base is used).
func ensureShaderForJoin(pickedID string) (string, error) {
	meta := readProfileMeta(pickedID)
	base := meta.Base
	if base == "" {
		base = pickedID
	}
	profileID := pickedID
	if meta.Loader != "fabric" {
		setJob("running", "进服光影", "准备 Fabric（"+base+"）", 10)
		id, err := fabricProfileFor(base)
		if err != nil {
			return "", fmt.Errorf("装 Fabric 失败：%w", err)
		}
		profileID = id
	}
	mods := modsDir(profileID)
	shaders := filepath.Join(instanceDir(profileID), "shaderpacks")
	steps := []struct {
		label    string
		slugs    []string
		loader   string
		dir      string
		older    bool
		prefixes []string
		pct      int
	}{
		{"Fabric API", []string{"fabric-api"}, "fabric", mods, false, []string{"fabric-api-"}, 30},
		{"Sodium", []string{"sodium"}, "fabric", mods, false, []string{"sodium-"}, 50},
		{"Iris 光影前置", []string{"iris"}, "fabric", mods, false, []string{"iris-"}, 70},
		{"Complementary Unbound 光影", []string{"complementary-unbound"}, "iris", shaders, true, []string{"complementaryunbound", "complementary-unbound"}, 90},
	}
	shaderFile := ""
	for _, s := range steps {
		setJob("running", "进服光影", "检查下载 "+s.label, s.pct)
		fn, err := installModrinthFile(s.slugs, base, s.loader, s.dir, s.older)
		if err != nil {
			return "", fmt.Errorf("%s 下载失败：%w", s.label, err)
		}
		pruneOld(s.dir, s.prefixes, fn)
		if s.loader == "iris" {
			shaderFile = fn
		}
	}
	if err := enableIrisShader(profileID, shaderFile); err != nil {
		return "", fmt.Errorf("启用光影失败：%w", err)
	}
	setJob("done", "进服光影", "光影已就绪：Complementary Unbound（"+profileID+"）", 100)
	logf("[光影] %s 已启用 Complementary Unbound：%s", profileID, shaderFile)
	return profileID, nil
}
