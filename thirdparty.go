package main

// Third-party series on the download page: Minecraft rewrites /
// voxel games by other teams. Honest labels matter here:
//   - Pumpkin is a Rust rewrite of the Minecraft *server*, not a client.
//   - Veloren / Luanti / Terasology are voxel games of their own,
//     they cannot join Minecraft servers.
//   - ClassiCube only speaks the 2009 Classic protocol.
//   - Valence is a Rust server framework with no ready-made download.
// Everything downloadable comes from the project's official source,
// is stored under YousjData/thirdparty/<id>, and launches from there.

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type ThirdParty struct {
	ID       string
	Name     string
	Tag      string // language + kind, shown in amber
	Desc     string
	URL      string   // official download; empty = no ready-made build
	FileName string   // saved file name for URL
	Zip      bool     // URL is a zip to extract
	ExeNames []string // preferred main executable names inside the folder
	Size     string
}

var thirdPartyGames = []ThirdParty{
	{
		ID: "pumpkin", Name: "Pumpkin",
		Tag:      "Rust 重写 · 服务端（不是客户端）",
		Desc:     "用 Rust 从零重写的 Minecraft 服务端，不用 Java。点下载并启动会在本机开一个服，再用原版客户端连 localhost:25565 进去玩。还在重度开发中，红石等细节没做完",
		URL:      "https://github.com/Pumpkin-MC/Pumpkin/releases/download/nightly/pumpkin-X64-Windows.exe",
		FileName: "pumpkin.exe", ExeNames: []string{"pumpkin.exe"}, Size: "约 175MB",
	},
	{
		ID: "veloren", Name: "Veloren",
		Tag:      "Rust · 体素 RPG（独立游戏）",
		Desc:     "全 Rust 写的体素冒险 RPG，画面和玩法都像 Minecraft 的亲戚，但不是 Minecraft，连不了 MC 服务器。需要支持 Vulkan/DirectX 12 的显卡",
		URL:      "https://download.veloren.net/latest/windows/x86_64/weekly",
		FileName: "veloren.zip", Zip: true,
		ExeNames: []string{"veloren-voxygen.exe", "voxygen.exe"}, Size: "约 500MB",
	},
	{
		ID: "classicube", Name: "ClassiCube",
		Tag:      "C 重写 · 经典版客户端",
		Desc:     "用 C 从零重写的 2009 年 Minecraft Classic 客户端，极轻量。只能玩经典版单机和经典版服务器，进不了现代版服务器，也没有生存模式",
		URL:      "https://cdn.classicube.net/client/release/win64/ClassiCube.exe",
		FileName: "ClassiCube.exe", ExeNames: []string{"ClassiCube.exe"}, Size: "约 1MB",
	},
	{
		ID: "luanti", Name: "Luanti（原 Minetest）",
		Tag:      "C++ · 体素引擎",
		Desc:     "开源体素游戏引擎，打开后在内置内容浏览器里装 VoxeLibre 等游戏就能玩生存建造。连不了 Minecraft 服务器",
		URL:      "https://github.com/luanti-org/luanti/releases/download/5.18.1/luanti-5.18.1-win64.zip",
		FileName: "luanti.zip", Zip: true,
		ExeNames: []string{"luanti.exe", "minetest.exe"}, Size: "约 18MB",
	},
	{
		ID: "craft", Name: "Craft",
		Tag:      "C · 极简克隆",
		Desc:     "几千行 C 写的极简 Minecraft 克隆，单机挖方块盖房子，启动快。老项目，官方多人服务器已关",
		URL:      "https://www.michaelfogleman.com/static/Craft.zip",
		FileName: "Craft.zip", Zip: true,
		ExeNames: []string{"craft.exe", "Craft.exe"}, Size: "约 2MB",
	},
	{
		ID: "terasology", Name: "Terasology",
		Tag:      "Java · 体素世界",
		Desc:     "Minecraft 启发的开源体素世界，自带启动器，第一次打开在里面下游戏本体。连不了 Minecraft 服务器",
		URL:      "https://github.com/MovingBlocks/TerasologyLauncher/releases/download/v4.9.0/TerasologyLauncher-windows64.zip",
		FileName: "TerasologyLauncher.zip", Zip: true,
		ExeNames: []string{"TerasologyLauncher.exe", "Terasology.exe"}, Size: "约 184MB",
	},
	{
		ID: "valence", Name: "Valence",
		Tag:  "Rust · 服务端框架（无成品下载）",
		Desc: "Rust 写的 Minecraft 服务端开发框架，没有现成程序可下，要自己写代码编译。想直接玩 Rust 重写的服，上面下 Pumpkin",
	},
}

func thirdPartyDir(id string) string {
	return filepath.Join(dataDir, "thirdparty", id)
}

// findThirdPartyExe locates the main executable of an installed
// third-party game: preferred names first, then any .exe that is not
// an uninstaller/helper.
func findThirdPartyExe(tp ThirdParty) string {
	root := thirdPartyDir(tp.ID)
	var found []string
	filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.EqualFold(filepath.Ext(path), ".exe") {
			found = append(found, path)
		}
		return nil
	})
	for _, want := range tp.ExeNames {
		for _, p := range found {
			if strings.EqualFold(filepath.Base(p), want) {
				return p
			}
		}
	}
	for _, p := range found {
		base := strings.ToLower(filepath.Base(p))
		if strings.Contains(base, "uninstall") || strings.Contains(base, "crash") {
			continue
		}
		return p
	}
	return ""
}

func thirdPartyInstalled(tp ThirdParty) bool {
	return tp.URL != "" && findThirdPartyExe(tp) != ""
}

// downloadWithProgress downloads url to dest reporting MB + percent
// through the job status bar. Follows redirects (GitHub/Veloren).
func downloadWithProgress(title, url, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := dlClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d %s", resp.StatusCode, url)
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	var done int64
	buf := make([]byte, 256*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			done += int64(n)
			pct := 0
			if resp.ContentLength > 0 {
				pct = int(done * 100 / resp.ContentLength)
			}
			setJob("running", title, fmt.Sprintf("已下载 %.1f MB", float64(done)/1024/1024), pct)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if done == 0 {
		os.Remove(tmp)
		return fmt.Errorf("下载到的是空文件")
	}
	return os.Rename(tmp, dest)
}

// extractZipSafe extracts a zip into dest, refusing entries that
// would escape dest (zip slip).
func extractZipSafe(zipPath, dest string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	cleanDest := filepath.Clean(dest)
	for _, zf := range r.File {
		target := filepath.Join(cleanDest, zf.Name)
		if target != cleanDest && !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) {
			return fmt.Errorf("压缩包里有越界路径：%s", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return err
		}
		_, err = io.Copy(out, rc)
		out.Close()
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// installAndLaunchThirdParty downloads (official source), extracts
// when needed, then launches the game/server from its own folder.
func installAndLaunchThirdParty(tp ThirdParty) error {
	if tp.URL == "" {
		return fmt.Errorf("%s 没有现成成品可下载", tp.Name)
	}
	dir := thirdPartyDir(tp.ID)
	exe := findThirdPartyExe(tp)
	if exe == "" {
		setJob("running", "下载", "正在从官方源下载 "+tp.Name+"（"+tp.Size+"）…", 1)
		dest := filepath.Join(dir, tp.FileName)
		if err := downloadWithProgress("下载", tp.URL, dest); err != nil {
			return fmt.Errorf("下载 %s 失败：%w", tp.Name, err)
		}
		if tp.Zip {
			setJob("running", "安装", "正在解压 "+tp.Name+"…", 95)
			if err := extractZipSafe(dest, dir); err != nil {
				return fmt.Errorf("解压 %s 失败：%w", tp.Name, err)
			}
		}
		exe = findThirdPartyExe(tp)
		if exe == "" {
			return fmt.Errorf("%s 下好了但没找到主程序，文件夹在 %s", tp.Name, dir)
		}
	}
	logf("[第三方] 启动 %s：%s", tp.Name, exe)
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s 失败：%w", tp.Name, err)
	}
	detail := tp.Name + " 已启动"
	if tp.ID == "pumpkin" {
		detail = "Pumpkin 服务端已启动，用原版客户端连 localhost:25565 进服"
	}
	setJob("done", "第三方", detail, 100)
	return nil
}
