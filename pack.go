package main

// One-click realistic pack: Fabric + Fabric API + Iris + Sodium +
// Complementary Unbound (default on) + BSL (spare) + Ragdolls.
// Everything comes from the official Modrinth CDN. Shaders and ragdolls
// are client-side: the Paper server does not need (and cannot use) them,
// they just work when joining it.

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
	logf("[整合包] %s %s -> %s", slug, v.VersionNumber, filename)
	return filename, nil
}

// removeOldJars deletes previous jars of the same mods so duplicates of
// different versions never end up in mods/ together.
func removeOldJars(dir string, prefixes []string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		low := strings.ToLower(e.Name())
		if !strings.HasSuffix(low, ".jar") && !strings.HasSuffix(low, ".jar.disabled") {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(low, p) {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

// enableShader writes Iris config so the pack is on at first launch.
func enableShader(profileID, packFile string) error {
	cfgDir := filepath.Join(instanceDir(profileID), "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return err
	}
	content := "# Yousj Launcher 一键真实光影\n" +
		"enableShaders=true\n" +
		"shaderPack=" + packFile + "\n"
	return os.WriteFile(filepath.Join(cfgDir, "iris.properties"), []byte(content), 0o644)
}

// installRealisticPack installs Fabric for baseID (downloading the game
// first if needed), then the client mods and shader packs into that Fabric
// profile. Returns the profile id to launch.
func installRealisticPack(baseID string) (string, error) {
	if baseID == "" {
		return "", fmt.Errorf("先选一个游戏版本")
	}
	setJob("running", "一键真实光影+布娃娃", "安装 Fabric（"+baseID+"）", 5)
	if err := installFabric(baseID); err != nil {
		return "", err
	}
	profileID := ""
	for _, iv := range scanInstalled() {
		if iv.Loader == "fabric" && iv.Base == baseID {
			profileID = iv.ID
		}
	}
	if profileID == "" {
		return "", fmt.Errorf("Fabric 装完了但没找到档案，重启启动器再试")
	}
	mods := modsDir(profileID)
	shaders := filepath.Join(instanceDir(profileID), "shaderpacks")
	os.MkdirAll(mods, 0o755)
	os.MkdirAll(shaders, 0o755)
	removeOldJars(mods, []string{"fabric-api", "sodium", "iris", "ragdoll"})

	steps := []struct {
		label    string
		slugs    []string
		pct      int
		optional bool
	}{
		{"Fabric API", []string{"fabric-api"}, 25, false},
		{"Sodium 优化", []string{"sodium"}, 40, false},
		{"Iris 光影引擎", []string{"iris"}, 55, false},
		// Ragdolls has no 26.4.1 build yet (26.3 / 1.21.11 yes): optional so
		// the shader pack still installs, and the done message says so.
		{"Ragdolls 布娃娃", []string{"ragdolls-fentbuscoding", "ragdoll-deaths"}, 70, true},
	}
	ragdollOK := true
	for _, s := range steps {
		setJob("running", "一键真实光影+布娃娃", "下载 "+s.label, s.pct)
		if _, err := installModrinthFile(s.slugs, baseID, "fabric", mods, false); err != nil {
			if !s.optional {
				return profileID, err
			}
			ragdollOK = false
			logf("[整合包] %s 还没有适配 %s 的版本，先跳过: %v", s.label, baseID, err)
		}
	}
	setJob("running", "一键真实光影+布娃娃", "下载 Complementary Unbound 光影包（最真实）", 82)
	unbound, err := installModrinthFile(
		[]string{"complementary-unbound", "complementary-shaders-unbound"},
		baseID, "iris", shaders, true)
	if err != nil {
		return profileID, err
	}
	setJob("running", "一键真实光影+布娃娃", "下载 BSL 光影包（备选）", 92)
	if _, err := installModrinthFile([]string{"bsl-shaders"}, baseID, "iris", shaders, true); err != nil {
		// BSL is only a spare; Unbound already in, do not fail the pack.
		logf("[整合包] BSL 备选光影没下成（不影响 Unbound）: %v", err)
	}
	if err := enableShader(profileID, unbound); err != nil {
		return profileID, err
	}
	done := "完成：" + profileID + " 已装好，Unbound 光影默认开启，进游戏就能看"
	if !ragdollOK {
		done += "；布娃娃还没有适配 " + baseID + " 的版本（1.21.11 和 26.3 有），光影不受影响"
	}
	setJob("done", "一键真实光影+布娃娃", done, 100)
	return profileID, nil
}
