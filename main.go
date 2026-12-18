package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	manifestURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"
	fabricMeta  = "https://meta.fabricmc.net/v2"
	modrinthAPI = "https://api.modrinth.com/v2"
	// 大阪代理：国内直连 Modrinth 搜不到/下不动时走我们服务器转发
	modrinthProxy    = "https://yousj.cc/launcher-api/modrinth"
	modrinthCDNProxy = "https://yousj.cc/launcher-api/modrinth-cdn"
	userAgent        = "YousjLauncher/1.0.13 (yousj.cc)"
	launcherVersion  = "1.0.13"
	// Default Azure app for Microsoft sign-in (personal accounts,
	// public client flow). Users can override it in settings.
	defaultAzureClientID = "3b46c882-2f59-410a-837a-08ab40995fe8"
)

var dlClient = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 64, MaxConnsPerHost: 64}}

var (
	dataDir  string
	settings Settings
	jobMu    sync.Mutex
	job      = Job{State: "idle"}
	logMu    sync.Mutex
	logLines []string
	gameCmd  *exec.Cmd
)

type Settings struct {
	AzureClientID string `json:"azureClientId"`
	Username      string `json:"username"`
	MemoryMB      int    `json:"memoryMB"`
	JavaPath      string `json:"javaPath"`
	Selected      string `json:"selected"`
}

type Job struct {
	State   string `json:"state"` // idle|running|done|error
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Percent int    `json:"percent"`
	Error   string `json:"error,omitempty"`
}

func logf(format string, a ...any) {
	line := time.Now().Format("15:04:05") + " " + fmt.Sprintf(format, a...)
	logMu.Lock()
	logLines = append(logLines, line)
	if len(logLines) > 2000 {
		logLines = logLines[len(logLines)-2000:]
	}
	logMu.Unlock()
	fmt.Println(line)
}

func setJob(state, title, detail string, pct int) {
	jobMu.Lock()
	job = Job{State: state, Title: title, Detail: detail, Percent: pct}
	jobMu.Unlock()
	if detail != "" {
		logf("[%s] %s", title, detail)
	}
}

func failJob(title string, err error) {
	jobMu.Lock()
	job = Job{State: "error", Title: title, Detail: err.Error(), Percent: 0, Error: err.Error()}
	jobMu.Unlock()
	logf("[错误] %s: %v", title, err)
}

var apiClient = &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 16}, Timeout: 20 * time.Second}

func httpGet(u string) ([]byte, error) {
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := apiClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, u)
	}
	return io.ReadAll(resp.Body)
}

func getJSON(u string, v any) error {
	b, err := httpGet(u)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// modrinthGet fetches a Modrinth API path (e.g. "search?query=iris"),
// direct first, then via our Osaka proxy when direct fails or returns
// something that is not JSON (国内直连常被拦成空结果/拦截页).
func modrinthGet(path string) ([]byte, error) {
	b, err := httpGet(modrinthAPI + "/" + path)
	if err == nil && json.Valid(b) {
		return b, nil
	}
	logf("[模组] Modrinth 直连失败，走大阪代理：%v", err)
	b2, err2 := httpGet(modrinthProxy + "/" + path)
	if err2 != nil {
		if err != nil {
			return nil, err
		}
		return nil, err2
	}
	return b2, nil
}

// downloadFile downloads with sha1 (40 hex) or sha512 (128 hex) verification when given.
func downloadFile(u, dest, sha string) error {
	if st, err := os.Stat(dest); err == nil && st.Size() > 0 {
		if sha == "" || verifyHash(dest, sha) {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := dest + ".part"
	// Modrinth CDN 直连失败时走大阪代理镜像（校验照常，代理给错文件过不了 sha）。
	urls := []string{u, u}
	if strings.HasPrefix(u, "https://cdn.modrinth.com/") {
		urls = append(urls, modrinthCDNProxy+"/"+strings.TrimPrefix(u, "https://cdn.modrinth.com/"),
			modrinthCDNProxy+"/"+strings.TrimPrefix(u, "https://cdn.modrinth.com/"))
	}
	var lastErr error
	for attempt := 0; attempt < len(urls); attempt++ {
		u = urls[attempt]
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("User-Agent", userAgent)
		resp, err := dlClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d %s", resp.StatusCode, u)
			continue
		}
		f, err := os.Create(tmp)
		if err != nil {
			resp.Body.Close()
			return err
		}
		_, err = io.Copy(f, resp.Body)
		f.Close()
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if sha != "" && !verifyHash(tmp, sha) {
			lastErr = fmt.Errorf("校验失败 %s", filepath.Base(dest))
			os.Remove(tmp)
			continue
		}
		return os.Rename(tmp, dest)
	}
	return lastErr
}

func verifyHash(path, sha string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var h io.Writer
	var sum func() string
	if len(sha) == 128 {
		hh := sha512.New()
		h = hh
		sum = func() string { return hex.EncodeToString(hh.Sum(nil)) }
	} else {
		hh := sha1.New()
		h = hh
		sum = func() string { return hex.EncodeToString(hh.Sum(nil)) }
	}
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return strings.EqualFold(sum(), sha)
}

// ---------- Mojang version structures ----------

type Manifest struct {
	Latest struct {
		Release  string `json:"release"`
		Snapshot string `json:"snapshot"`
	} `json:"latest"`
	Versions []struct {
		ID          string `json:"id"`
		Type        string `json:"type"`
		URL         string `json:"url"`
		ReleaseTime string `json:"releaseTime"`
		Sha1        string `json:"sha1"`
	} `json:"versions"`
}

type Rule struct {
	Action string `json:"action"`
	OS     *struct {
		Name string `json:"name"`
		Arch string `json:"arch"`
	} `json:"os"`
	Features map[string]bool `json:"features"`
}

func osName() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "osx"
	default:
		return "linux"
	}
}

func rulesAllow(rules []Rule) bool {
	if len(rules) == 0 {
		return true
	}
	allowed := false
	for _, r := range rules {
		match := true
		if r.OS != nil {
			if r.OS.Name != "" && r.OS.Name != osName() {
				match = false
			}
			if r.OS.Arch != "" && r.OS.Arch != runtime.GOARCH && !(r.OS.Arch == "x86" && runtime.GOARCH == "386") {
				match = false
			}
		}
		if len(r.Features) > 0 {
			match = false // demo / custom resolution etc. not enabled
		}
		if match {
			allowed = r.Action == "allow"
		}
	}
	return allowed
}

// nativeLibMatchesArch reports whether a natives classifier library is for
// this machine. Mojang lists e.g. natives-windows AND natives-windows-arm64
// with the same windows rule; extracting both flattens to the same DLL name
// and the arm64 build overwrites the x64 one, which makes LWJGL fail to
// initialize (26.x crash). Only the matching arch may be used.
func nativeLibMatchesArch(name string) bool {
	parts := strings.Split(name, ":")
	if len(parts) < 4 || !strings.HasPrefix(parts[3], "natives-") {
		return true
	}
	cls := parts[3]
	switch runtime.GOARCH {
	case "amd64":
		return !strings.HasSuffix(cls, "-arm64") && !strings.HasSuffix(cls, "-x86") && !strings.HasSuffix(cls, "-arm32")
	case "arm64":
		return strings.HasSuffix(cls, "-arm64")
	case "386":
		return strings.HasSuffix(cls, "-x86")
	}
	return true
}

type Artifact struct {
	Path string `json:"path"`
	URL  string `json:"url"`
	Sha1 string `json:"sha1"`
	Size int64  `json:"size"`
}

type Library struct {
	Name      string            `json:"name"`
	URL       string            `json:"url"`
	Rules     []Rule            `json:"rules"`
	Natives   map[string]string `json:"natives"`
	Downloads *struct {
		Artifact    *Artifact            `json:"artifact"`
		Classifiers map[string]*Artifact `json:"classifiers"`
	} `json:"downloads"`
}

type VersionJSON struct {
	ID                 string `json:"id"`
	Type               string `json:"type"`
	MainClass          string `json:"mainClass"`
	InheritsFrom       string `json:"inheritsFrom"`
	MinecraftArguments string `json:"minecraftArguments"`
	Arguments          *struct {
		Game []json.RawMessage `json:"game"`
		JVM  []json.RawMessage `json:"jvm"`
	} `json:"arguments"`
	AssetIndex *struct {
		ID        string `json:"id"`
		URL       string `json:"url"`
		Sha1      string `json:"sha1"`
		TotalSize int64  `json:"totalSize"`
	} `json:"assetIndex"`
	Assets      string               `json:"assets"`
	Downloads   map[string]*Artifact `json:"downloads"`
	Libraries   []Library            `json:"libraries"`
	JavaVersion *struct {
		Component    string `json:"component"`
		MajorVersion int    `json:"majorVersion"`
	} `json:"javaVersion"`
	Logging *struct {
		Client *struct {
			Argument string    `json:"argument"`
			File     *Artifact `json:"file"`
		} `json:"client"`
	} `json:"logging"`
}

func mavenPath(name string) string {
	// group:artifact:version[:classifier][@ext]
	ext := "jar"
	if i := strings.Index(name, "@"); i >= 0 {
		ext = name[i+1:]
		name = name[:i]
	}
	p := strings.Split(name, ":")
	if len(p) < 3 {
		return strings.ReplaceAll(name, ":", "/")
	}
	file := p[1] + "-" + p[2]
	if len(p) > 3 {
		file += "-" + p[3]
	}
	file += "." + ext
	return strings.ReplaceAll(p[0], ".", "/") + "/" + p[1] + "/" + p[2] + "/" + file
}

func libArtifact(lib Library) (path, u, sha string) {
	if lib.Downloads != nil && lib.Downloads.Artifact != nil {
		a := lib.Downloads.Artifact
		p := a.Path
		if p == "" {
			p = mavenPath(lib.Name)
		}
		return p, a.URL, a.Sha1
	}
	base := lib.URL
	if base == "" {
		base = "https://libraries.minecraft.net/"
	}
	p := mavenPath(lib.Name)
	return p, strings.TrimSuffix(base, "/") + "/" + p, ""
}

func versionsDir() string  { return filepath.Join(dataDir, "versions") }
func librariesDir() string { return filepath.Join(dataDir, "libraries") }
func assetsDir() string    { return filepath.Join(dataDir, "assets") }
func instanceDir(id string) string {
	return filepath.Join(dataDir, "instances", id)
}

func loadVersionJSON(id string) (*VersionJSON, error) {
	b, err := os.ReadFile(filepath.Join(versionsDir(), id, id+".json"))
	if err != nil {
		return nil, err
	}
	var v VersionJSON
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

// mergedVersion resolves inheritsFrom (Fabric/Forge profiles).
func mergedVersion(id string) (*VersionJSON, error) {
	v, err := loadVersionJSON(id)
	if err != nil {
		return nil, err
	}
	if v.InheritsFrom == "" {
		return v, nil
	}
	parent, err := mergedVersion(v.InheritsFrom)
	if err != nil {
		return nil, fmt.Errorf("缺少父版本 %s，请先下载原版", v.InheritsFrom)
	}
	out := *parent
	out.ID = v.ID
	out.InheritsFrom = v.InheritsFrom
	if v.MainClass != "" {
		out.MainClass = v.MainClass
	}
	// child libraries first so loader versions win on classpath
	out.Libraries = append(append([]Library{}, v.Libraries...), parent.Libraries...)
	if v.Arguments != nil {
		args := *parent.Arguments
		if parent.Arguments == nil {
			args = struct {
				Game []json.RawMessage `json:"game"`
				JVM  []json.RawMessage `json:"jvm"`
			}{}
		}
		args.Game = append(append([]json.RawMessage{}, args.Game...), v.Arguments.Game...)
		args.JVM = append(append([]json.RawMessage{}, args.JVM...), v.Arguments.JVM...)
		out.Arguments = &args
	}
	if v.MinecraftArguments != "" {
		out.MinecraftArguments = v.MinecraftArguments
	}
	return &out, nil
}

func baseVersionID(id string) string {
	v, err := loadVersionJSON(id)
	if err != nil {
		return id
	}
	if v.InheritsFrom != "" {
		return baseVersionID(v.InheritsFrom)
	}
	return id
}

// ---------- install ----------

var manifestCache *Manifest

func fetchManifest() (*Manifest, error) {
	if manifestCache != nil {
		return manifestCache, nil
	}
	var m Manifest
	if err := getJSON(manifestURL, &m); err != nil {
		return nil, err
	}
	manifestCache = &m
	return &m, nil
}

type dlTask struct{ url, dest, sha string }

func runDownloads(tasks []dlTask, title string) error {
	// dedupe
	seen := map[string]bool{}
	var uniq []dlTask
	for _, t := range tasks {
		if t.url == "" || seen[t.dest] {
			continue
		}
		seen[t.dest] = true
		uniq = append(uniq, t)
	}
	total := len(uniq)
	var done int64
	var mu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	for _, t := range uniq {
		wg.Add(1)
		sem <- struct{}{}
		go func(t dlTask) {
			defer wg.Done()
			defer func() { <-sem }()
			if err := downloadFile(t.url, t.dest, t.sha); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
			mu.Lock()
			done++
			d := done
			mu.Unlock()
			if d%25 == 0 || int(d) == total {
				setJob("running", title, fmt.Sprintf("下载文件 %d/%d", d, total), int(d*100/int64(max(total, 1))))
			}
		}(t)
	}
	wg.Wait()
	return firstErr
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// installVanilla downloads version json, client jar, libraries, natives, assets.
func installVanilla(id string) error {
	m, err := fetchManifest()
	if err != nil {
		return err
	}
	var entry *struct {
		ID          string `json:"id"`
		Type        string `json:"type"`
		URL         string `json:"url"`
		ReleaseTime string `json:"releaseTime"`
		Sha1        string `json:"sha1"`
	}
	for i := range m.Versions {
		if m.Versions[i].ID == id {
			entry = &m.Versions[i]
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("官方清单里没有版本 %s", id)
	}
	setJob("running", "下载 "+id, "获取版本清单", 1)
	vdir := filepath.Join(versionsDir(), id)
	os.MkdirAll(vdir, 0o755)
	jsonPath := filepath.Join(vdir, id+".json")
	if err := downloadFile(entry.URL, jsonPath, entry.Sha1); err != nil {
		return err
	}
	v, err := loadVersionJSON(id)
	if err != nil {
		return err
	}
	var tasks []dlTask
	if c := v.Downloads["client"]; c != nil {
		tasks = append(tasks, dlTask{c.URL, filepath.Join(vdir, id+".jar"), c.Sha1})
	}
	for _, lib := range v.Libraries {
		if !rulesAllow(lib.Rules) || !nativeLibMatchesArch(lib.Name) {
			continue
		}
		p, u, sha := libArtifact(lib)
		tasks = append(tasks, dlTask{u, filepath.Join(librariesDir(), filepath.FromSlash(p)), sha})
		if lib.Natives != nil && lib.Downloads != nil {
			if cls, ok := lib.Natives[osName()]; ok {
				cls = strings.ReplaceAll(cls, "${arch}", "64")
				if a := lib.Downloads.Classifiers[cls]; a != nil {
					tasks = append(tasks, dlTask{a.URL, filepath.Join(librariesDir(), filepath.FromSlash(a.Path)), a.Sha1})
				}
			}
		}
	}
	if err := runDownloads(tasks, "下载 "+id); err != nil {
		return err
	}
	// assets
	if v.AssetIndex != nil {
		idxPath := filepath.Join(assetsDir(), "indexes", v.AssetIndex.ID+".json")
		if err := downloadFile(v.AssetIndex.URL, idxPath, v.AssetIndex.Sha1); err != nil {
			return err
		}
		b, _ := os.ReadFile(idxPath)
		var idx struct {
			Objects map[string]struct {
				Hash string `json:"hash"`
				Size int64  `json:"size"`
			} `json:"objects"`
		}
		if err := json.Unmarshal(b, &idx); err != nil {
			return err
		}
		var atasks []dlTask
		for _, o := range idx.Objects {
			atasks = append(atasks, dlTask{
				"https://resources.download.minecraft.net/" + o.Hash[:2] + "/" + o.Hash,
				filepath.Join(assetsDir(), "objects", o.Hash[:2], o.Hash), o.Hash})
		}
		setJob("running", "下载 "+id, fmt.Sprintf("资源文件共 %d 个", len(atasks)), 50)
		if err := runDownloads(atasks, "下载 "+id+" 资源"); err != nil {
			return err
		}
	}
	if v.Logging != nil && v.Logging.Client != nil && v.Logging.Client.File != nil {
		f := v.Logging.Client.File
		downloadFile(f.URL, filepath.Join(assetsDir(), "log_configs", f.Path), f.Sha1)
	}
	os.MkdirAll(filepath.Join(instanceDir(id), "mods"), 0o755)
	os.MkdirAll(filepath.Join(instanceDir(id), "saves"), 0o755)
	writeProfileMeta(id, id, "vanilla", "")
	setJob("done", "下载 "+id, "完成，已自动识别为已安装版本", 100)
	return nil
}

type ProfileMeta struct {
	ID            string `json:"id"`
	Base          string `json:"base"`
	Loader        string `json:"loader"` // vanilla|fabric|forge
	LoaderVersion string `json:"loaderVersion,omitempty"`
}

func writeProfileMeta(id, base, loader, lv string) {
	os.MkdirAll(filepath.Join(versionsDir(), id), 0o755)
	b, _ := json.Marshal(ProfileMeta{id, base, loader, lv})
	os.WriteFile(filepath.Join(versionsDir(), id, "yousj-profile.json"), b, 0o644)
}

func readProfileMeta(id string) ProfileMeta {
	b, err := os.ReadFile(filepath.Join(versionsDir(), id, "yousj-profile.json"))
	if err == nil {
		var p ProfileMeta
		if json.Unmarshal(b, &p) == nil && p.ID != "" {
			return p
		}
	}
	loader := "vanilla"
	low := strings.ToLower(id)
	if strings.Contains(low, "fabric") {
		loader = "fabric"
	} else if strings.Contains(low, "forge") {
		loader = "forge"
	}
	return ProfileMeta{ID: id, Base: baseVersionID(id), Loader: loader}
}

type InstalledVersion struct {
	ID            string `json:"id"`
	Base          string `json:"base"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loaderVersion,omitempty"`
	Ready         bool   `json:"ready"`
	Mods          int    `json:"mods"`
}

func scanInstalled() []InstalledVersion {
	entries, _ := os.ReadDir(versionsDir())
	out := []InstalledVersion{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		if _, err := os.Stat(filepath.Join(versionsDir(), id, id+".json")); err != nil {
			continue
		}
		meta := readProfileMeta(id)
		base := meta.Base
		_, jarErr := os.Stat(filepath.Join(versionsDir(), base, base+".jar"))
		mods := listMods(id)
		out = append(out, InstalledVersion{id, base, meta.Loader, meta.LoaderVersion, jarErr == nil, len(mods)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// uninstallVersion removes one installed version and its instance.
// Saves are kept by default (instances/<id>/saves stays in place, so
// reinstalling the same version picks them up again); deleteSaves=true
// removes the whole instance including saves. Other versions, account
// data and settings are untouched. Refuses when another installed
// profile (Fabric/Forge) still inherits from this version.
func uninstallVersion(id string, deleteSaves bool) error {
	if id == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return fmt.Errorf("版本名不对：%s", id)
	}
	vdir := filepath.Join(versionsDir(), id)
	if _, err := os.Stat(filepath.Join(vdir, id+".json")); err != nil {
		return fmt.Errorf("没找到已安装版本 %s", id)
	}
	var dependents []string
	for _, iv := range scanInstalled() {
		if iv.ID != id && iv.Base == id {
			dependents = append(dependents, iv.ID)
		}
	}
	if len(dependents) > 0 {
		return fmt.Errorf("%s 还被 %s 依赖，先卸载依赖它的版本", id, strings.Join(dependents, "、"))
	}
	if err := os.RemoveAll(vdir); err != nil {
		return fmt.Errorf("删除版本文件失败：%v", err)
	}
	idir := instanceDir(id)
	if deleteSaves {
		if err := os.RemoveAll(idir); err != nil {
			return fmt.Errorf("删除实例失败：%v", err)
		}
	} else if entries, err := os.ReadDir(idir); err == nil {
		// Keep only saves/; drop mods, config, logs and the rest.
		for _, e := range entries {
			if e.Name() == "saves" {
				continue
			}
			if err := os.RemoveAll(filepath.Join(idir, e.Name())); err != nil {
				return fmt.Errorf("清理实例失败：%v", err)
			}
		}
	}
	if settings.Selected == id {
		settings.Selected = ""
		saveSettings()
	}
	logf("[卸载] %s 已卸载（删除存档=%v）", id, deleteSaves)
	return nil
}

// ---------- Fabric ----------

func installFabric(mcID string) error {
	if _, err := os.Stat(filepath.Join(versionsDir(), mcID, mcID+".jar")); err != nil {
		if err := installVanilla(mcID); err != nil {
			return err
		}
	}
	setJob("running", "安装 Fabric", "查询 Fabric 加载器版本", 5)
	var loaders []struct {
		Loader struct {
			Version string `json:"version"`
			Stable  bool   `json:"stable"`
		} `json:"loader"`
	}
	if err := getJSON(fmt.Sprintf("%s/versions/loader/%s", fabricMeta, mcID), &loaders); err != nil {
		return err
	}
	if len(loaders) == 0 {
		return fmt.Errorf("Fabric 不支持版本 %s", mcID)
	}
	lv := loaders[0].Loader.Version
	for _, l := range loaders {
		if l.Loader.Stable {
			lv = l.Loader.Version
			break
		}
	}
	profileURL := fmt.Sprintf("%s/versions/loader/%s/%s/profile/json", fabricMeta, mcID, lv)
	b, err := httpGet(profileURL)
	if err != nil {
		return err
	}
	var prof VersionJSON
	if err := json.Unmarshal(b, &prof); err != nil {
		return err
	}
	id := prof.ID
	if id == "" {
		id = fmt.Sprintf("fabric-loader-%s-%s", lv, mcID)
		prof.ID = id
	}
	vdir := filepath.Join(versionsDir(), id)
	os.MkdirAll(vdir, 0o755)
	if err := os.WriteFile(filepath.Join(vdir, id+".json"), b, 0o644); err != nil {
		return err
	}
	var tasks []dlTask
	for _, lib := range prof.Libraries {
		p, u, sha := libArtifact(lib)
		tasks = append(tasks, dlTask{u, filepath.Join(librariesDir(), filepath.FromSlash(p)), sha})
	}
	if err := runDownloads(tasks, "安装 Fabric "+lv); err != nil {
		return err
	}
	os.MkdirAll(filepath.Join(instanceDir(id), "mods"), 0o755)
	os.MkdirAll(filepath.Join(instanceDir(id), "saves"), 0o755)
	writeProfileMeta(id, mcID, "fabric", lv)
	setJob("done", "安装 Fabric", "完成："+id, 100)
	return nil
}

// ---------- Forge ----------

func installForge(mcID string) error {
	if _, err := os.Stat(filepath.Join(versionsDir(), mcID, mcID+".jar")); err != nil {
		if err := installVanilla(mcID); err != nil {
			return err
		}
	}
	setJob("running", "安装 Forge", "查询 Forge 版本", 5)
	var promos struct {
		Promos map[string]string `json:"promos"`
	}
	if err := getJSON("https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json", &promos); err != nil {
		return err
	}
	fv := promos.Promos[mcID+"-recommended"]
	if fv == "" {
		fv = promos.Promos[mcID+"-latest"]
	}
	if fv == "" {
		return fmt.Errorf("Forge 不支持版本 %s", mcID)
	}
	full := mcID + "-" + fv
	installerURL := fmt.Sprintf("https://maven.minecraftforge.net/net/minecraftforge/forge/%s/forge-%s-installer.jar", full, full)
	installer := filepath.Join(dataDir, "forge-installer-"+full+".jar")
	setJob("running", "安装 Forge", "下载 Forge 官方安装器 "+fv, 15)
	if err := downloadFile(installerURL, installer, ""); err != nil {
		return err
	}
	java, err := ensureJava(requiredJavaMajor(mcID))
	if err != nil {
		return err
	}
	// Forge installer expects a launcher_profiles.json in target dir
	profPath := filepath.Join(dataDir, "launcher_profiles.json")
	if _, err := os.Stat(profPath); err != nil {
		os.WriteFile(profPath, []byte(`{"profiles":{},"settings":{},"version":3}`), 0o644)
	}
	setJob("running", "安装 Forge", "运行 Forge 安装器（可能要几分钟）", 40)
	cmd := exec.Command(java, "-jar", installer, "--installClient", dataDir)
	out, err := cmd.CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) != "" {
			logf("[Forge] %s", strings.TrimSpace(line))
		}
	}
	if err != nil {
		return fmt.Errorf("Forge 安装器失败: %v", err)
	}
	// find created profile
	found := ""
	for _, iv := range scanInstalled() {
		if iv.Loader == "forge" && iv.Base == mcID {
			found = iv.ID
		}
	}
	if found == "" {
		return fmt.Errorf("Forge 安装器跑完但没找到生成的版本目录")
	}
	os.MkdirAll(filepath.Join(instanceDir(found), "mods"), 0o755)
	os.MkdirAll(filepath.Join(instanceDir(found), "saves"), 0o755)
	writeProfileMeta(found, mcID, "forge", fv)
	setJob("done", "安装 Forge", "完成："+found, 100)
	return nil
}

func requiredJavaMajor(id string) int {
	v, err := mergedVersion(id)
	if err == nil && v.JavaVersion != nil && v.JavaVersion.MajorVersion > 0 {
		return v.JavaVersion.MajorVersion
	}
	return 17
}

// ---------- Java ----------

func javaExeName() string {
	if runtime.GOOS == "windows" {
		return "java.exe"
	}
	return "java"
}

func javaMajor(path string) int {
	cmd := exec.Command(path, "-version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return 0
	}
	m := regexp.MustCompile(`version "([0-9]+)(?:\.([0-9]+))?`).FindStringSubmatch(string(out))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	if n == 1 && m[2] != "" { // 1.8 style
		n, _ = strconv.Atoi(m[2])
	}
	return n
}

func findJava(required int) string {
	var candidates []string
	if settings.JavaPath != "" {
		candidates = append(candidates, settings.JavaPath)
	}
	if jh := os.Getenv("JAVA_HOME"); jh != "" {
		candidates = append(candidates, filepath.Join(jh, "bin", javaExeName()))
	}
	if p, err := exec.LookPath("java"); err == nil {
		candidates = append(candidates, p)
	}
	// downloaded runtimes
	filepath.Walk(filepath.Join(dataDir, "runtime"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == javaExeName() {
			candidates = append(candidates, p)
		}
		return nil
	})
	if runtime.GOOS == "windows" {
		for _, root := range []string{`C:\Program Files\Java`, `C:\Program Files\Eclipse Adoptium`, `C:\Program Files\Microsoft`} {
			entries, _ := os.ReadDir(root)
			for _, e := range entries {
				candidates = append(candidates, filepath.Join(root, e.Name(), "bin", "java.exe"))
			}
		}
	}
	best := ""
	bestMajor := 0
	for _, c := range candidates {
		if _, err := os.Stat(c); err != nil {
			continue
		}
		maj := javaMajor(c)
		if maj >= required {
			return c
		}
		if maj > bestMajor {
			bestMajor, best = maj, c
		}
	}
	_ = best
	return ""
}

func ensureJava(required int) (string, error) {
	if p := findJava(required); p != "" {
		logf("使用 Java %d: %s", javaMajor(p), p)
		return p, nil
	}
	setJob("running", "下载 Java", fmt.Sprintf("没找到 Java %d，下载 Temurin JRE", required), 10)
	osNameDL := runtime.GOOS
	ext := "tar.gz"
	if osNameDL == "windows" {
		ext = "zip"
	}
	u := fmt.Sprintf("https://api.adoptium.net/v3/binary/latest/%d/ga/%s/x64/jre/hotspot/normal/eclipse", required, osNameDL)
	dest := filepath.Join(dataDir, "runtime", fmt.Sprintf("temurin-jre%d.%s", required, ext))
	if err := downloadFile(u, dest, ""); err != nil {
		return "", fmt.Errorf("Java 下载失败: %w", err)
	}
	outDir := filepath.Join(dataDir, "runtime", fmt.Sprintf("jre%d", required))
	os.MkdirAll(outDir, 0o755)
	if err := extractArchive(dest, outDir); err != nil {
		return "", err
	}
	p := findJava(required)
	if p == "" {
		return "", fmt.Errorf("Java 已下载但找不到可执行文件")
	}
	return p, nil
}

func extractArchive(archive, outDir string) error {
	if strings.HasSuffix(archive, ".zip") {
		r, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer r.Close()
		for _, f := range r.File {
			target := filepath.Join(outDir, f.Name)
			if !strings.HasPrefix(target, filepath.Clean(outDir)) {
				continue
			}
			if f.FileInfo().IsDir() {
				os.MkdirAll(target, 0o755)
				continue
			}
			os.MkdirAll(filepath.Dir(target), 0o755)
			rc, err := f.Open()
			if err != nil {
				return err
			}
			w, err := os.Create(target)
			if err != nil {
				rc.Close()
				return err
			}
			io.Copy(w, rc)
			w.Close()
			rc.Close()
			os.Chmod(target, f.Mode())
		}
		return nil
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		target := filepath.Join(outDir, hdr.Name)
		if !strings.HasPrefix(target, filepath.Clean(outDir)) {
			continue
		}
		if hdr.FileInfo().IsDir() {
			os.MkdirAll(target, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0o755)
		w, err := os.Create(target)
		if err != nil {
			return err
		}
		io.Copy(w, tr)
		w.Close()
		os.Chmod(target, hdr.FileInfo().Mode())
	}
	return nil
}

// ---------- launch ----------

func offlineUUID(name string) string {
	h := md5.Sum([]byte("OfflinePlayer:" + name))
	h[6] = (h[6] & 0x0f) | 0x30
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func parseArgList(raw []json.RawMessage) []string {
	var out []string
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) == nil {
			out = append(out, s)
			continue
		}
		var obj struct {
			Rules []Rule          `json:"rules"`
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(r, &obj) == nil && rulesAllow(obj.Rules) {
			var one string
			if json.Unmarshal(obj.Value, &one) == nil {
				out = append(out, one)
			} else {
				var many []string
				if json.Unmarshal(obj.Value, &many) == nil {
					out = append(out, many...)
				}
			}
		}
	}
	return out
}

// buildLaunchCommand returns java path + args; also extracts natives.
func buildLaunchCommand(id string) (string, []string, error) {
	v, err := mergedVersion(id)
	if err != nil {
		return "", nil, err
	}
	base := baseVersionID(id)
	gameDir := instanceDir(id)
	os.MkdirAll(filepath.Join(gameDir, "mods"), 0o755)
	nativesDir := filepath.Join(versionsDir(), id, "natives")
	os.MkdirAll(nativesDir, 0o755)
	// 26.x passes -Djava.library.path=${natives_directory}/java; make
	// sure that exact directory exists and holds the DLLs too.
	os.MkdirAll(filepath.Join(nativesDir, "java"), 0o755)

	sep := ":"
	if runtime.GOOS == "windows" {
		sep = ";"
	}
	var cp []string
	seenLib := map[string]bool{}
	for _, lib := range v.Libraries {
		if !rulesAllow(lib.Rules) || !nativeLibMatchesArch(lib.Name) {
			continue
		}
		// dedupe by group:artifact (child first wins)
		parts := strings.Split(lib.Name, ":")
		key := lib.Name
		if len(parts) >= 2 {
			key = parts[0] + ":" + parts[1]
			if len(parts) > 3 {
				key += ":" + parts[3]
			}
		}
		if seenLib[key] {
			continue
		}
		seenLib[key] = true
		p, _, _ := libArtifact(lib)
		full := filepath.Join(librariesDir(), filepath.FromSlash(p))
		isNative := strings.Contains(lib.Name, "natives-")
		if isNative {
			// Download the x64 natives jar if missing (partial/imported
			// installs), extract DLLs, and also put the jar on the
			// classpath so LWJGL can extract from it as a fallback.
			if _, err := os.Stat(full); err != nil {
				if _, u, sha := libArtifact(lib); u != "" {
					os.MkdirAll(filepath.Dir(full), 0o755)
					downloadFile(u, full, sha)
				}
			}
			extractNatives(full, nativesDir)
			extractNatives(full, filepath.Join(nativesDir, "java"))
			cp = append(cp, full)
			continue
		}
		cp = append(cp, full)
		if lib.Natives != nil && lib.Downloads != nil {
			if cls, ok := lib.Natives[osName()]; ok {
				cls = strings.ReplaceAll(cls, "${arch}", "64")
				if a := lib.Downloads.Classifiers[cls]; a != nil {
					njar := filepath.Join(librariesDir(), filepath.FromSlash(a.Path))
					if _, err := os.Stat(njar); err != nil && a.URL != "" {
						os.MkdirAll(filepath.Dir(njar), 0o755)
						downloadFile(a.URL, njar, a.Sha1)
					}
					extractNatives(njar, nativesDir)
					extractNatives(njar, filepath.Join(nativesDir, "java"))
					cp = append(cp, njar)
				}
			}
		}
	}
	clientJar := filepath.Join(versionsDir(), base, base+".jar")
	cp = append(cp, clientJar)
	classpath := strings.Join(cp, sep)

	username := settings.Username
	if username == "" {
		username = "Yousj"
	}
	authUUID := offlineUUID(username)
	accessToken := "0"
	userType := "legacy"
	if msSession != nil && msSession.AccessToken != "" {
		username = msSession.Name
		authUUID = msSession.UUID
		accessToken = msSession.AccessToken
		userType = "msa"
	}
	assetIndex := ""
	if v.AssetIndex != nil {
		assetIndex = v.AssetIndex.ID
	}
	repl := map[string]string{
		"${auth_player_name}":    username,
		"${version_name}":        id,
		"${game_directory}":      gameDir,
		"${assets_root}":         assetsDir(),
		"${assets_index_name}":   assetIndex,
		"${auth_uuid}":           authUUID,
		"${auth_access_token}":   accessToken,
		"${clientid}":            "",
		"${auth_xuid}":           "",
		"${user_type}":           userType,
		"${version_type}":        v.Type,
		"${natives_directory}":   nativesDir,
		"${launcher_name}":       "YousjLauncher",
		"${launcher_version}":    "1.0",
		"${classpath}":           classpath,
		"${library_directory}":   librariesDir(),
		"${classpath_separator}": sep,
		"${game_assets}":         assetsDir(),
		"${auth_session}":        "0",
		"${user_properties}":     "{}",
	}
	sub := func(s string) string {
		for k, val := range repl {
			s = strings.ReplaceAll(s, k, val)
		}
		return s
	}

	mem := settings.MemoryMB
	if mem <= 0 {
		mem = 4096
	}
	args := []string{fmt.Sprintf("-Xmx%dM", mem), "-Dfile.encoding=UTF-8", "-Dsun.jnu.encoding=UTF-8", "-Dstdout.encoding=UTF-8", "-Dstderr.encoding=UTF-8"}
	var jvmArgs, gameArgs []string
	if v.Arguments != nil {
		jvmArgs = parseArgList(v.Arguments.JVM)
		gameArgs = parseArgList(v.Arguments.Game)
	}
	hasCP := false
	for _, a := range jvmArgs {
		if strings.Contains(a, "${classpath}") || a == "-cp" {
			hasCP = true
		}
		if strings.Contains(a, "${path}") {
			continue // logging config placeholder, skip
		}
		args = append(args, sub(a))
	}
	if !hasCP {
		args = append(args, "-cp", classpath)
	}
	// Always set java.library.path ourselves, after the version's JVM
	// args, pointing at the real directory holding the extracted DLLs.
	// (26.x sets ${natives_directory}/java which may not exist.)
	args = append(args, "-Djava.library.path="+nativesDir)
	args = append(args, v.MainClass)
	if len(gameArgs) > 0 {
		for _, a := range gameArgs {
			args = append(args, sub(a))
		}
	} else if v.MinecraftArguments != "" {
		for _, a := range strings.Fields(v.MinecraftArguments) {
			args = append(args, sub(a))
		}
	}
	java, err := ensureJava(requiredJavaMajor(id))
	if err != nil {
		return "", nil, err
	}
	return java, args, nil
}

func extractNatives(jar, dest string) {
	r, err := zip.OpenReader(jar)
	if err != nil {
		return
	}
	defer r.Close()
	for _, f := range r.File {
		// Jar entries live under e.g. windows/x64/... or windows/arm64/...;
		// never let a wrong-arch DLL land in the natives dir.
		slashed := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		if runtime.GOARCH == "amd64" && (strings.Contains(slashed, "/arm64/") || strings.Contains(slashed, "/x86/")) {
			continue
		}
		if runtime.GOARCH == "arm64" && strings.Contains(slashed, "/x64/") {
			continue
		}
		name := filepath.Base(f.Name)
		low := strings.ToLower(name)
		if !(strings.HasSuffix(low, ".dll") || strings.HasSuffix(low, ".so") || strings.HasSuffix(low, ".dylib")) {
			continue
		}
		target := filepath.Join(dest, name)
		// Always re-extract: a previous crashed run may have left a
		// truncated DLL behind, which makes LWJGL fail to initialize.
		rc, err := f.Open()
		if err != nil {
			continue
		}
		w, err := os.Create(target)
		if err == nil {
			io.Copy(w, rc)
			w.Close()
		}
		rc.Close()
	}
}

func launchGame(id string, joinServer bool) error {
	java, args, err := buildLaunchCommand(id)
	if err == nil && joinServer {
		// Only our own server is allowed; no user-added servers.
		base := baseVersionID(id)
		if versionAtLeast(base, 1, 20) {
			args = append(args, "--quickPlayMultiplayer", "yousj.cc:25565")
		} else {
			args = append(args, "--server", "yousj.cc", "--port", "25565")
		}
		logf("自动进服 yousj.cc:25565")
	}
	if err != nil {
		return err
	}
	logf("启动 %s（离线账号 %s）", id, settings.Username)
	logf("命令: %s %s", java, strings.Join(args, " "))
	cmd := exec.Command(java, args...)
	cmd.Dir = instanceDir(id)
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	gameCmd = cmd
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 1024*1024), 1024*1024)
		for sc.Scan() {
			logf("[游戏] %s", sc.Text())
		}
		err := cmd.Wait()
		logf("[游戏] 已退出: %v", err)
		gameCmd = nil
	}()
	return nil
}

// ---------- mods (local) ----------

type ModFile struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Size    int64  `json:"size"`
}

func modsDir(id string) string { return filepath.Join(instanceDir(id), "mods") }

func listMods(id string) []ModFile {
	entries, _ := os.ReadDir(modsDir(id))
	var out []ModFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		low := strings.ToLower(name)
		info, _ := e.Info()
		var size int64
		if info != nil {
			size = info.Size()
		}
		if strings.HasSuffix(low, ".jar") {
			out = append(out, ModFile{name, true, size})
		} else if strings.HasSuffix(low, ".jar.disabled") {
			out = append(out, ModFile{name, false, size})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if out == nil {
		out = []ModFile{}
	}
	return out
}

func toggleMod(id, name string) error {
	if strings.Contains(name, "/") || strings.Contains(name, "\\") || strings.Contains(name, "..") {
		return fmt.Errorf("文件名不合法")
	}
	src := filepath.Join(modsDir(id), name)
	var dst string
	if strings.HasSuffix(strings.ToLower(name), ".disabled") {
		dst = strings.TrimSuffix(src, ".disabled")
	} else {
		dst = src + ".disabled"
	}
	return os.Rename(src, dst)
}

func openFolder(path string) error {
	os.MkdirAll(path, 0o755)
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer", path).Start()
	case "darwin":
		return exec.Command("open", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}

// ---------- Modrinth ----------

// Chinese keywords have almost no hits on Modrinth (English index), so map
// common Chinese mod terms to the English words players actually search.
var modKeywordMap = []struct{ zh, en string }{
	{"光影前置", "iris"}, {"光影", "iris"}, {"钠", "sodium"},
	{"锂", "lithium"}, {"实体优化", "entity culling"}, {"性能优化", "sodium"},
	{"优化", "sodium"}, {"帧数", "fps performance"}, {"画质", "graphics"},
	{"小地图", "xaeros minimap"}, {"世界地图", "xaero world map"}, {"地图", "xaeros minimap"},
	{"合成表", "jei"}, {"查合成", "jei"}, {"物品显示", "jei"}, {"背包整理", "inventory sorting"},
	{"旅行背包", "travelers backpack"}, {"连锁挖矿", "veinminer"}, {"暮色森林", "twilight forest"},
	{"机械动力", "create"}, {"血量显示", "health indicator"}, {"耐久显示", "durability"},
	{"模组菜单", "mod menu"}, {"汉化", "chinese"}, {"中文", "chinese"},
	{"家具", "furniture"}, {"枪械", "guns"}, {"魔法", "magic"}, {"科技", "technology"},
	{"工业", "industrial"}, {"农业", "farming"}, {"钓鱼", "fishing"}, {"附魔", "enchanting"},
	{"村民", "villager"}, {"宠物", "pets"}, {"坐骑", "mount"}, {"飞行", "flight"},
	{"传送", "teleport"}, {"墓碑", "gravestone"}, {"死亡不掉落", "keep inventory"},
	{"皮肤", "skin"}, {"动作", "animation"}, {"生物群系", "biomes"}, {"世界生成", "worldgen"},
	{"洞穴", "caves"}, {"维度", "dimension"}, {"下界", "nether"}, {"末地", "the end"},
	{"红石", "redstone"}, {"建筑", "building"}, {"装饰", "decoration"}, {"食物", "food"},
	{"武器", "weapons"}, {"盔甲", "armor"}, {"工具", "tools"}, {"矿石", "ores"},
	{"结构", "structures"}, {"村庄", "villages"}, {"怪物", "monsters"}, {"生物", "mobs"},
	{"区块", "chunk"}, {"前置", "api"}, {"配置", "config"}, {"性能", "performance"},
}

// normalizeModQuery returns the query actually sent to Modrinth and whether
// it fell back to popular mods because the Chinese term had no mapping.
func normalizeModQuery(query string) (string, bool) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", false
	}
	out := q
	// Longest Chinese terms first so 光影前置 wins over 光影.
	terms := append([]struct{ zh, en string }{}, modKeywordMap...)
	sort.Slice(terms, func(i, j int) bool { return len(terms[i].zh) > len(terms[j].zh) })
	for _, t := range terms {
		out = strings.ReplaceAll(out, t.zh, " "+t.en+" ")
	}
	// Drop any remaining CJK characters Modrinth cannot match.
	var b strings.Builder
	for _, r := range out {
		if r < 0x2e80 {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	out = strings.ToLower(strings.Join(strings.Fields(b.String()), " "))
	if out == "" {
		return "", true
	}
	return out, false
}

// modrinthSearch searches all mods with no game-version / loader filter:
// filtering by the currently selected profile hid almost everything
// (e.g. Sodium on a vanilla profile). Compatibility is checked at
// install time instead.
func modrinthSearch(query string) (json.RawMessage, string, bool, error) {
	q, fallback := normalizeModQuery(query)
	// Mods AND shader packs AND resource packs: Complementary Unbound / BSL
	// are project_type=shader on Modrinth, searching mod-only hid them.
	facets := [][]string{{"project_type:mod", "project_type:shader", "project_type:resourcepack"}}
	fb, _ := json.Marshal(facets)
	path := fmt.Sprintf("search?query=%s&limit=30&index=downloads&facets=%s",
		url.QueryEscape(q), url.QueryEscape(string(fb)))
	raw, err := modrinthGet(path)
	if err == nil && q != "" {
		// 直连返回空结果也可能是被拦，换大阪代理再搜一次。
		var probe struct {
			TotalHits int `json:"total_hits"`
		}
		if json.Unmarshal(raw, &probe) != nil || probe.TotalHits == 0 {
			if raw2, err2 := httpGet(modrinthProxy + "/" + path); err2 == nil && json.Valid(raw2) {
				raw = raw2
			}
		}
	}
	return raw, q, fallback, err
}

type modrinthVersion struct {
	VersionNumber string   `json:"version_number"`
	VersionType   string   `json:"version_type"`
	Loaders       []string `json:"loaders"`
	GameVersions  []string `json:"game_versions"`
	Files         []struct {
		URL      string            `json:"url"`
		Filename string            `json:"filename"`
		Primary  bool              `json:"primary"`
		Hashes   map[string]string `json:"hashes"`
	} `json:"files"`
}

func (v modrinthVersion) primaryFile() (url, filename, sha512 string, ok bool) {
	for _, f := range v.Files {
		if f.Primary {
			return f.URL, f.Filename, f.Hashes["sha512"], true
		}
	}
	if len(v.Files) > 0 {
		f := v.Files[0]
		return f.URL, f.Filename, f.Hashes["sha512"], true
	}
	return "", "", "", false
}

func modrinthVersions(projectID, mcVersion, loader string) ([]modrinthVersion, error) {
	path := fmt.Sprintf("project/%s/version", url.PathEscape(projectID))
	if mcVersion != "" && loader != "" {
		path += fmt.Sprintf("?game_versions=%s&loaders=%s",
			url.QueryEscape(fmt.Sprintf(`["%s"]`, mcVersion)),
			url.QueryEscape(fmt.Sprintf(`["%s"]`, loader)))
	}
	raw, err := modrinthGet(path)
	if err != nil {
		return nil, err
	}
	var versions []modrinthVersion
	if err := json.Unmarshal(raw, &versions); err != nil {
		return nil, err
	}
	return versions, nil
}

func modrinthInstall(projectID, profileID string) error {
	meta := readProfileMeta(profileID)
	if meta.Loader == "" || meta.Loader == "vanilla" {
		return fmt.Errorf("%s 是原版，没有模组加载器，先下载 Fabric 或 Forge 版再装模组", profileID)
	}
	versions, err := modrinthVersions(projectID, meta.Base, meta.Loader)
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		return fmt.Errorf("这个模组没有适用于 %s + %s 的版本", meta.Base, meta.Loader)
	}
	fileURL, filename, sha, ok := versions[0].primaryFile()
	if !ok {
		return fmt.Errorf("这个模组没有可下载文件")
	}
	setJob("running", "下载模组", filename, 30)
	dest := filepath.Join(modsDir(profileID), filename)
	if err := downloadFile(fileURL, dest, sha); err != nil {
		return err
	}
	setJob("done", "安装模组", "完成："+filename+" 已放入 "+profileID+" 的 mods", 100)
	return nil
}

// ---------- pending mods (download first, install from settings) ----------

type PendingMod struct {
	ProjectID     string   `json:"projectId"`
	Type          string   `json:"type,omitempty"` // mod|shader|resourcepack
	Slug          string   `json:"slug"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	IconURL       string   `json:"iconUrl"`
	VersionNumber string   `json:"versionNumber"`
	Filename      string   `json:"filename"`
	Loaders       []string `json:"loaders"`
	GameVersions  []string `json:"gameVersions"`
}

func pendingModsDir() string { return filepath.Join(dataDir, "pending-mods") }

func listPendingMods() []PendingMod {
	entries, err := os.ReadDir(pendingModsDir())
	if err != nil {
		return nil
	}
	var out []PendingMod
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(pendingModsDir(), e.Name(), "meta.json"))
		if err != nil {
			continue
		}
		var pm PendingMod
		if json.Unmarshal(b, &pm) == nil && pm.Filename != "" {
			if _, err := os.Stat(filepath.Join(pendingModsDir(), e.Name(), pm.Filename)); err == nil {
				out = append(out, pm)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

// modrinthDownloadPending downloads the latest release straight from the
// official Modrinth CDN into the pending area. No version is asked here;
// the user picks the target profile later in settings.
func modrinthDownloadPending(pm PendingMod) error {
	versions, err := modrinthVersions(pm.ProjectID, "", "")
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		return fmt.Errorf("这个模组没有可下载版本")
	}
	v := versions[0]
	for _, cand := range versions {
		if cand.VersionType == "release" {
			v = cand
			break
		}
	}
	fileURL, filename, sha, ok := v.primaryFile()
	if !ok {
		return fmt.Errorf("这个模组没有可下载文件")
	}
	if !strings.HasPrefix(fileURL, "https://cdn.modrinth.com/") {
		return fmt.Errorf("下载地址不是 Modrinth 官方源，已拦下：%s", fileURL)
	}
	setJob("running", "下载模组", filename, 30)
	dir := filepath.Join(pendingModsDir(), pm.ProjectID)
	if err := downloadFile(fileURL, filepath.Join(dir, filename), sha); err != nil {
		return err
	}
	pm.VersionNumber = v.VersionNumber
	pm.Filename = filename
	pm.Loaders = v.Loaders
	pm.GameVersions = v.GameVersions
	b, _ := json.MarshalIndent(pm, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), b, 0o644); err != nil {
		return err
	}
	setJob("done", "下载模组", "完成："+pm.Title+" 已下载，去「设置」里的模组页安装", 100)
	return nil
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// installPendingMod installs a downloaded mod into the chosen profile.
// If the pending file does not match that profile's version/loader, the
// matching build is fetched from Modrinth instead.
func installPendingMod(projectID, profileID string) error {
	dir := filepath.Join(pendingModsDir(), projectID)
	b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return fmt.Errorf("待安装模组找不到了，重新下载一次")
	}
	var pm PendingMod
	if err := json.Unmarshal(b, &pm); err != nil {
		return err
	}
	meta := readProfileMeta(profileID)
	// Shader / resource packs go to their own folders, not mods/.
	if pm.Type == "shader" || pm.Type == "resourcepack" {
		folder, loader := "shaderpacks", "iris"
		if pm.Type == "resourcepack" {
			folder, loader = "resourcepacks", "minecraft"
		}
		dest := filepath.Join(instanceDir(profileID), folder)
		if _, err := installModrinthFile([]string{pm.ProjectID}, meta.Base, loader, dest, true); err != nil {
			return err
		}
		os.RemoveAll(dir)
		setJob("done", "安装", "完成："+pm.Title+" 已放入 "+profileID+" 的 "+folder, 100)
		return nil
	}
	if meta.Loader == "" || meta.Loader == "vanilla" {
		return fmt.Errorf("%s 是原版，没有模组加载器，先下载 Fabric 或 Forge 版再装模组", profileID)
	}
	if containsStr(pm.Loaders, meta.Loader) && containsStr(pm.GameVersions, meta.Base) {
		src := filepath.Join(dir, pm.Filename)
		dst := filepath.Join(modsDir(profileID), pm.Filename)
		if err := copyFile(src, dst); err != nil {
			return err
		}
		setJob("done", "安装模组", "完成："+pm.Filename+" 已放入 "+profileID+" 的 mods", 100)
	} else {
		if err := modrinthInstall(projectID, profileID); err != nil {
			return err
		}
	}
	os.RemoveAll(dir)
	return nil
}

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// ---------- settings / server ----------

func settingsPath() string { return filepath.Join(dataDir, "settings.json") }

func loadSettings() {
	settings = Settings{Username: "Yousj", MemoryMB: 4096, AzureClientID: defaultAzureClientID}
	b, err := os.ReadFile(settingsPath())
	if err == nil {
		json.Unmarshal(b, &settings)
	}
	if settings.MemoryMB <= 0 {
		settings.MemoryMB = 4096
	}
	if strings.TrimSpace(settings.AzureClientID) == "" {
		settings.AzureClientID = defaultAzureClientID
	}
}

func saveSettings() {
	os.MkdirAll(dataDir, 0o755)
	b, _ := json.MarshalIndent(settings, "", "  ")
	os.WriteFile(settingsPath(), b, 0o644)
}

func runJobAsync(title string, fn func() error) {
	go func() {
		if err := fn(); err != nil {
			failJob(title, err)
		}
	}()
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func isASCIIPath(p string) bool {
	for i := 0; i < len(p); i++ {
		if p[i] >= 0x80 {
			return false
		}
	}
	return true
}

// asciiDataDir returns a pure-ASCII data directory on Windows.
func asciiDataDir() string {
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		d := filepath.Join(la, "YousjLauncher", "YousjData")
		if isASCIIPath(d) {
			return d
		}
	}
	drive := os.Getenv("SystemDrive")
	if drive == "" {
		drive = "C:"
	}
	return filepath.Join(drive+`\`, "YousjLauncherData")
}

// migrateDataDir copies the old beside-EXE YousjData into the new ASCII
// location. Existing newer files in the destination win; the old copy is
// left in place as a backup.
func migrateDataDir(src, dst string) {
	if src == dst {
		return
	}
	if _, err := os.Stat(src); err != nil {
		return
	}
	copied := 0
	filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return nil
		}
		// Skip natives: they are re-extracted fresh at launch and a
		// stale copy is exactly what crashed LWJGL.
		if info.IsDir() && info.Name() == "natives" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			os.MkdirAll(target, 0o755)
			return nil
		}
		if st, err := os.Stat(target); err == nil && !info.ModTime().After(st.ModTime()) {
			return nil
		}
		os.MkdirAll(filepath.Dir(target), 0o755)
		in, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer in.Close()
		tmp := target + ".migrating"
		out, err := os.Create(tmp)
		if err != nil {
			return nil
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			os.Remove(tmp)
			return nil
		}
		out.Close()
		os.Chtimes(tmp, info.ModTime(), info.ModTime())
		if os.Rename(tmp, target) == nil {
			copied++
		} else {
			os.Remove(tmp)
		}
		return nil
	})
	if copied > 0 {
		logf("已把旧数据目录迁移到纯英文路径 %s（%d 个文件，旧目录保留作备份）", dst, copied)
	}
}

func main() {
	if maybeRunUpdateHelper() {
		return
	}
	if d := os.Getenv("YOUSJ_LAUNCHER_DATA"); d != "" {
		dataDir = d
	} else {
		exe, _ := os.Executable()
		local := filepath.Join(filepath.Dir(exe), "YousjData")
		dataDir = local
		// LWJGL/JVM native loading breaks under non-ASCII paths on
		// Windows (GBK system encoding mangles e.g. a Chinese download
		// folder, natives fail with NoClassDefFoundError). When the EXE
		// sits in such a path, keep all game data in a pure-ASCII
		// directory under %LOCALAPPDATA% and migrate the old YousjData.
		if runtime.GOOS == "windows" && !isASCIIPath(local) {
			if ascii := asciiDataDir(); ascii != "" {
				dataDir = ascii
				migrateDataDir(local, ascii)
			}
		}
		// Installed under a read-only location (e.g. Program Files):
		// data beside the EXE would fail to write, fall back to the
		// per-user ASCII data directory.
		if runtime.GOOS == "windows" && dataDir == local {
			if err := os.MkdirAll(local, 0o755); err != nil {
				dataDir = asciiDataDir()
			} else if probe, err := os.CreateTemp(local, ".write-probe-*"); err != nil {
				dataDir = asciiDataDir()
			} else {
				probe.Close()
				os.Remove(probe.Name())
			}
		}
	}
	os.MkdirAll(versionsDir(), 0o755)
	os.MkdirAll(librariesDir(), 0o755)
	os.MkdirAll(assetsDir(), 0o755)
	loadSettings()
	loadMSSession()
	go fetchRemoteConfig()
	maybeImportOnFirstRun()
	logf("Yousj Launcher 启动，数据目录 %s", dataDir)
	logf("原生窗口版：离线单机和我们自己的服务器能玩，正版登录后可进正版服务器")

	runGUI()
}

func versionAtLeast(id string, major, minor int) bool {
	parts := strings.Split(id, ".")
	if len(parts) < 2 {
		return false
	}
	a, err1 := strconv.Atoi(parts[0])
	bStr := ""
	for _, c := range parts[1] {
		if c >= '0' && c <= '9' {
			bStr += string(c)
		} else {
			break
		}
	}
	b, err2 := strconv.Atoi(bStr)
	if err1 != nil || err2 != nil {
		return false
	}
	return a > major || (a == major && b >= minor)
}
