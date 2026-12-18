package main

// Native Gio window UI. No local HTTP server, no browser/WebView shell:
// the EXE opens a real native window with real controls.

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

//go:embed font-sc.otf
var fontSC []byte

var (
	colBG     = color.NRGBA{0x13, 0x12, 0x09, 0xff}
	colCard   = color.NRGBA{0x1c, 0x1a, 0x12, 0xff}
	colAmber  = color.NRGBA{0xf0, 0xb4, 0x29, 0xff}
	colCream  = color.NRGBA{0xf5, 0xef, 0xe0, 0xff}
	colMuted  = color.NRGBA{0xa8, 0xa0, 0x8a, 0xff}
	colLine   = color.NRGBA{0x33, 0x2e, 0x1d, 0xff}
	colDarkTx = color.NRGBA{0x1a, 0x16, 0x05, 0xff}
)

type modHit struct {
	ID, Slug, Title, Author, Desc, IconURL, Type string
	Downloads, Followers                         int
	icon                                         paint.ImageOp
	iconOK                                       bool
}

type guiState struct {
	win    *app.Window
	th     *material.Theme
	page   int
	nav    [6]widget.Clickable
	winBtn [3]widget.Clickable
	drag   widget.Clickable

	username  widget.Editor
	msBtn     widget.Clickable
	launchBtn widget.Clickable
	joinBtn   widget.Clickable

	installed  []InstalledVersion
	instClicks []widget.Clickable
	selected   string
	homeList   widget.List

	versions    []string
	verClicks   []widget.Clickable
	verList     widget.List
	loader      string
	loaderBtns  [4]widget.Clickable
	thirdClicks []widget.Clickable
	verLoaded   bool
	verErr      string

	modQuery     widget.Editor
	modSearchBtn widget.Clickable
	modHits      []modHit
	modHitClicks []widget.Clickable
	localMods    []ModFile
	modClicks    []widget.Clickable
	modList      widget.List
	modMsg       string

	pending       []PendingMod
	pendingClicks []widget.Clickable
	pendingIcons  []paint.ImageOp
	pendingIconOK []bool
	installFor    string // pending project id awaiting target choice in settings
	installClicks []widget.Clickable
	settingsList  widget.List
	pageList      widget.List // whole settings page scroll
	updateBtn     widget.Clickable

	uninstallClicks []widget.Clickable
	uninstallFor    string // version awaiting uninstall confirmation
	uninstallKeep   widget.Clickable
	uninstallAll    widget.Clickable
	uninstallCancel widget.Clickable
	gamesList       widget.List

	serverClicks []widget.Clickable
	serverList   widget.List

	memEd, javaEd, azureEd widget.Editor
	saveBtn                widget.Clickable
	saveMsg                string
	shortcutBtn            widget.Clickable
	shortcutMsg            string
	importBtn              widget.Clickable
	importMsg              string
	joinPick               bool
	joinClicks             []widget.Clickable
	joinCancel             widget.Clickable

	logList    widget.List
	copyLogBtn widget.Clickable
	copyLogMsg string
	status     string
}

func runGUI() {
	go func() {
		w := new(app.Window)
		w.Option(app.Title("Yousj Launcher"), app.Size(unit.Dp(1180), unit.Dp(760)),
			app.MinSize(unit.Dp(900), unit.Dp(560)), app.Decorated(false))
		g := newGUI(w)
		go func() {
			for {
				time.Sleep(600 * time.Millisecond)
				w.Invalidate()
			}
		}()
		var ops op.Ops
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				return
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				g.frame(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()
	app.Main()
}

func newGUI(w *app.Window) *guiState {
	th := material.NewTheme()
	face, err := opentype.Parse(fontSC)
	if err == nil {
		th.Shaper = text.NewShaper(text.WithCollection([]font.FontFace{{Font: font.Font{Typeface: "SC"}, Face: face}}))
		th.Face = "SC"
	}
	th.Palette.Bg = colBG
	th.Palette.Fg = colCream
	th.Palette.ContrastBg = colAmber
	th.Palette.ContrastFg = colDarkTx
	g := &guiState{win: w, th: th, loader: "vanilla"}
	g.username.SingleLine = true
	g.username.SetText(settings.Username)
	g.modQuery.SingleLine = true
	g.memEd.SingleLine = true
	g.memEd.SetText(strconv.Itoa(settings.MemoryMB))
	g.javaEd.SingleLine = true
	g.javaEd.SetText(settings.JavaPath)
	g.azureEd.SingleLine = true
	g.azureEd.SetText(settings.AzureClientID)
	g.homeList.Axis = layout.Vertical
	g.verList.Axis = layout.Vertical
	g.modList.Axis = layout.Vertical
	g.serverList.Axis = layout.Vertical
	g.logList.Axis = layout.Vertical
	g.settingsList.Axis = layout.Vertical
	g.pageList.Axis = layout.Vertical
	g.gamesList.Axis = layout.Vertical
	g.selected = settings.Selected
	g.refreshInstalled()
	return g
}

func (g *guiState) refreshInstalled() {
	g.installed = scanInstalled()
	if len(g.instClicks) < len(g.installed) {
		g.instClicks = make([]widget.Clickable, len(g.installed))
	}
	if len(g.uninstallClicks) < len(g.installed) {
		g.uninstallClicks = make([]widget.Clickable, len(g.installed))
	}
	found := false
	for _, iv := range g.installed {
		if iv.ID == g.selected {
			found = true
		}
	}
	if !found && len(g.installed) > 0 {
		g.selected = g.installed[0].ID
	}
	if g.selected != "" {
		g.localMods = listMods(g.selected)
		if len(g.modClicks) < len(g.localMods) {
			g.modClicks = make([]widget.Clickable, len(g.localMods))
		}
	}
}

func bg(gtx layout.Context, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: gtx.Constraints.Max}.Op())
}

func (g *guiState) label(gtx layout.Context, size float32, c color.NRGBA, s string) layout.Dimensions {
	l := material.Label(g.th, unit.Sp(size), s)
	l.Color = c
	return l.Layout(gtx)
}

func (g *guiState) btn(gtx layout.Context, click *widget.Clickable, s string, primary bool) layout.Dimensions {
	b := material.Button(g.th, click, s)
	b.TextSize = unit.Sp(15)
	b.CornerRadius = unit.Dp(10)
	b.Inset = layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(16), Right: unit.Dp(16)}
	if primary {
		b.Background = colAmber
		b.Color = colDarkTx
	} else {
		b.Background = colCard
		b.Color = colCream
	}
	return b.Layout(gtx)
}

func (g *guiState) editor(gtx layout.Context, ed *widget.Editor, hint string) layout.Dimensions {
	e := material.Editor(g.th, ed, hint)
	e.Color = colCream
	e.HintColor = colMuted
	e.TextSize = unit.Sp(15)
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, colCard, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(8)).Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(10)).Layout(gtx, e.Layout)
		})
}

func (g *guiState) frame(gtx layout.Context) layout.Dimensions {
	bg(gtx, colBG)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(g.titleBar),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(g.sidebar),
				layout.Flexed(1, g.content),
			)
		}),
		layout.Rigid(g.statusBar),
	)
}

func (g *guiState) titleBar(gtx layout.Context) layout.Dimensions {
	if g.winBtn[0].Clicked(gtx) {
		g.win.Perform(system.ActionMinimize)
	}
	if g.winBtn[1].Clicked(gtx) {
		g.win.Perform(system.ActionMaximize)
	}
	if g.winBtn[2].Clicked(gtx) {
		g.win.Perform(system.ActionClose)
	}
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, colBG, clip.Rect{Max: gtx.Constraints.Min}.Op())
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8), Top: unit.Dp(8), Bottom: unit.Dp(8)}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return g.label(gtx, 17, colAmber, "Y  ")
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							// Draggable title area: real native window move.
							return g.drag.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								if g.drag.Pressed() {
									g.win.Perform(system.ActionMove)
								}
								return g.label(gtx, 16, colCream, "Yousj Launcher  v"+launcherVersion+" · 离线 + 正版登录")
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.btn(gtx, &g.winBtn[0], "—", false) }),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.btn(gtx, &g.winBtn[1], "□", false) }),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.btn(gtx, &g.winBtn[2], "✕", false) }),
					)
				})
		})
}

var navNames = []string{"▶ 开始游戏", "↓ 版本下载", "✿ 模组", "◎ 服务器", "⚙ 设置", "☰ 日志"}

func (g *guiState) sidebar(gtx layout.Context) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Dp(220)
	gtx.Constraints.Max.X = gtx.Dp(220)
	children := []layout.FlexChild{}
	for i, name := range navNames {
		i, name := i, name
		if g.nav[i].Clicked(gtx) {
			g.page = i
			if i == 0 || i == 2 || i == 4 {
				g.refreshInstalled()
				g.refreshPending()
			}
			if i == 1 && !g.verLoaded {
				g.loadVersions()
			}
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return g.btn(gtx, &g.nav[i], name, g.page == i)
			})
		}))
	}
	children = append(children,
		layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 13, colMuted, "离线账号（名字随便填）")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.editor(gtx, &g.username, "玩家名字") }),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(g.msButton),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 12, colMuted, msStatusText())
		}),
	)
	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(8), Top: unit.Dp(12)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
}

func msStatusText() string {
	switch msLoginState["status"] {
	case "logged_in":
		return "正版已登录：" + fmt.Sprint(msLoginState["name"])
	case "waiting":
		return "代码已复制，去浏览器 Ctrl+V 粘贴按回车登录"
	case "error":
		return "登录失败：" + fmt.Sprint(msLoginState["message"])
	case "unconfigured":
		return "未配置 Azure Client ID，在设置里填"
	}
	return "离线单机和我们自己的服务器能玩"
}

func (g *guiState) msButton(gtx layout.Context) layout.Dimensions {
	waiting := msLoginState["status"] == "waiting"
	loggedIn := msLoginState["status"] == "logged_in"
	if g.msBtn.Clicked(gtx) {
		switch {
		case loggedIn:
			msLogout()
		case waiting:
			reopenMSLogin()
		default:
			g.saveFromEditors()
			go func() {
				if err := startMSLogin(); err != nil {
					logf("[微软登录] %v", err)
				}
			}()
		}
	}
	text := "微软正版登录"
	if waiting {
		text = "复制代码并打开浏览器"
	} else if loggedIn {
		text = "退出微软登录"
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return g.btn(gtx, &g.msBtn, text, true)
}

func (g *guiState) saveFromEditors() {
	if n := strings.TrimSpace(g.username.Text()); n != "" {
		settings.Username = n
	}
	if v, err := strconv.Atoi(strings.TrimSpace(g.memEd.Text())); err == nil && v >= 512 {
		settings.MemoryMB = v
	}
	settings.JavaPath = strings.TrimSpace(g.javaEd.Text())
	if id := strings.TrimSpace(g.azureEd.Text()); id != "" {
		settings.AzureClientID = id
	}
	settings.Selected = g.selected
	saveSettings()
}

func (g *guiState) statusBar(gtx layout.Context) layout.Dimensions {
	jobMu.Lock()
	j := job
	jobMu.Unlock()
	text := g.status
	if j.State == "running" {
		text = fmt.Sprintf("%s %d%% %s", j.Title, j.Percent, j.Detail)
	} else if j.State == "done" {
		text = j.Title + "：" + j.Detail
	} else if j.State == "error" {
		text = "出错：" + j.Detail
	}
	if remoteConfig.Announcement != "" && text == "" {
		text = "公告：" + remoteConfig.Announcement
	}
	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(16), Top: unit.Dp(8), Bottom: unit.Dp(10)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					gtx.Constraints.Min.Y = gtx.Dp(6)
					gtx.Constraints.Max.Y = gtx.Dp(6)
					paint.FillShape(gtx.Ops, colLine, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(3)).Op(gtx.Ops))
					if j.Percent > 0 {
						w := gtx.Constraints.Max.X * j.Percent / 100
						paint.FillShape(gtx.Ops, colAmber, clip.UniformRRect(image.Rectangle{Max: image.Pt(w, gtx.Constraints.Min.Y)}, gtx.Dp(3)).Op(gtx.Ops))
					}
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if g.updateBtn.Clicked(gtx) {
						g.status = "正在检查更新…"
						go func() {
							msg, err := checkAndUpdate()
							if err != nil {
								g.status = err.Error()
								failJob("检查更新", err)
							} else if msg != "" {
								g.status = msg
							}
						}()
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return g.label(gtx, 13, colMuted, text)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return g.btn(gtx, &g.updateBtn, "检查更新", false)
						}),
					)
				}),
			)
		})
}

func (g *guiState) content(gtx layout.Context) layout.Dimensions {
	return layout.Inset{Left: unit.Dp(16), Right: unit.Dp(20), Top: unit.Dp(12), Bottom: unit.Dp(8)}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			switch g.page {
			case 1:
				return g.pageVersions(gtx)
			case 2:
				return g.pageMods(gtx)
			case 3:
				return g.pageServers(gtx)
			case 4:
				return g.pageSettings(gtx)
			case 5:
				return g.pageLogs(gtx)
			default:
				return g.pageHome(gtx)
			}
		})
}

func (g *guiState) heading(gtx layout.Context, s string) layout.Dimensions {
	return layout.Inset{Bottom: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return g.label(gtx, 26, colCream, s)
	})
}

func (g *guiState) rowBtn(gtx layout.Context, click *widget.Clickable, s string, primary bool) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return g.btn(gtx, click, s, primary)
	})
}

func typeName(t string) string {
	switch t {
	case "shader":
		return "光影包"
	case "resourcepack":
		return "资源包"
	case "modpack":
		return "整合包"
	}
	return "模组"
}

func loaderName(l string) string {
	switch l {
	case "fabric":
		return "Fabric"
	case "forge":
		return "Forge"
	}
	return "原版"
}

func (g *guiState) pageHome(gtx layout.Context) layout.Dimensions {
	if g.launchBtn.Clicked(gtx) && g.selected != "" {
		g.saveFromEditors()
		id := g.selected
		go func() {
			if err := launchGame(id, false); err != nil {
				logf("[启动] %v", err)
				failJob("启动游戏", err)
			}
		}()
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.heading(gtx, "Minecraft") }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 14, colMuted, "游戏在启动器里直接下载，下完自动识别，点一下就能打开玩")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if g.selected == "" {
				return g.label(gtx, 15, colCream, "还没装游戏，去「版本下载」选一个")
			}
			return g.btn(gtx, &g.launchBtn, "▶ 启动游戏  "+g.selected, true)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(18)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 18, colCream, "已安装版本（自动扫描）")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(g.installed) == 0 {
				return g.label(gtx, 14, colMuted, "暂无已安装版本")
			}
			return material.List(g.th, &g.homeList).Layout(gtx, len(g.installed), func(gtx layout.Context, i int) layout.Dimensions {
				iv := g.installed[i]
				if g.instClicks[i].Clicked(gtx) {
					g.selected = iv.ID
					g.refreshInstalled()
				}
				return g.rowBtn(gtx, &g.instClicks[i],
					fmt.Sprintf("%s   %s · 模组 %d 个", iv.ID, loaderName(iv.Loader), iv.Mods),
					g.selected == iv.ID)
			})
		}),
	)
}

func (g *guiState) loadVersions() {
	g.verLoaded = true
	go func() {
		m, err := fetchManifest()
		if err != nil {
			g.verErr = err.Error()
			return
		}
		var out []string
		for _, v := range m.Versions {
			if v.Type == "release" {
				out = append(out, v.ID)
			}
			if len(out) >= 120 {
				break
			}
		}
		g.versions = out
		g.verClicks = make([]widget.Clickable, len(out))
	}()
}

func (g *guiState) pageVersions(gtx layout.Context) layout.Dimensions {
	loaders := []string{"vanilla", "fabric", "forge", "thirdparty"}
	loaderLabels := []string{"原版", "Fabric", "Forge", "第三方"}
	for i, l := range loaders {
		if g.loaderBtns[i].Clicked(gtx) {
			g.loader = l
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.heading(gtx, "版本下载") }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{}
			for i := range loaders {
				i := i
				children = append(children,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return g.btn(gtx, &g.loaderBtns[i], loaderLabels[i], g.loader == loaders[i])
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout))
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if g.loader == "thirdparty" {
				return g.pageThirdParty(gtx)
			}
			if g.verErr != "" {
				return g.label(gtx, 14, colAmber, "版本列表拉取失败："+g.verErr)
			}
			if len(g.versions) == 0 {
				return g.label(gtx, 14, colMuted, "正在拉版本列表…")
			}
			installed := map[string]bool{}
			for _, iv := range g.installed {
				installed[iv.ID] = true
			}
			return material.List(g.th, &g.verList).Layout(gtx, len(g.versions), func(gtx layout.Context, i int) layout.Dimensions {
				id := g.versions[i]
				if i < len(g.verClicks) && g.verClicks[i].Clicked(gtx) {
					loader := g.loader
					runJobAsync("安装", func() error {
						var err error
						switch loader {
						case "fabric":
							err = installFabric(id)
						case "forge":
							err = installForge(id)
						default:
							err = installVanilla(id)
						}
						g.refreshInstalled()
						return err
					})
				}
				suffix := "  点这里下载"
				if installed[id] {
					suffix = "  已安装"
				}
				return g.rowBtn(gtx, &g.verClicks[i], id+suffix, installed[id])
			})
		}),
	)
}

// pageThirdParty lists third-party rewrites / voxel games. Each card
// says plainly what it is (server vs client vs independent game) and
// whether it can join Minecraft servers; downloadable ones install
// from the official source into YousjData/thirdparty and launch.
func (g *guiState) pageThirdParty(gtx layout.Context) layout.Dimensions {
	if len(g.thirdClicks) < len(thirdPartyGames) {
		g.thirdClicks = make([]widget.Clickable, len(thirdPartyGames))
	}
	return material.List(g.th, &g.verList).Layout(gtx, len(thirdPartyGames), func(gtx layout.Context, i int) layout.Dimensions {
		tp := thirdPartyGames[i]
		installed := thirdPartyInstalled(tp)
		if g.thirdClicks[i].Clicked(gtx) {
			if tp.URL == "" {
				g.status = tp.Name + " 没有现成成品可下载，要自己写代码编译；想玩 Rust 重写的服下 Pumpkin"
			} else {
				runJobAsync("第三方", func() error { return installAndLaunchThirdParty(tp) })
			}
		}
		btnText := "下载并启动"
		if installed {
			btnText = "启动"
		} else if tp.URL == "" {
			btnText = "无成品"
		}
		return layout.Inset{Bottom: unit.Dp(8), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Background{}.Layout(gtx,
				func(gtx layout.Context) layout.Dimensions {
					paint.FillShape(gtx.Ops, colCard, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(12)).Op(gtx.Ops))
					return layout.Dimensions{Size: gtx.Constraints.Min}
				},
				func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								tag := tp.Tag
								if tp.Size != "" {
									tag += " · " + tp.Size
								}
								if installed {
									tag += " · 已下载"
								}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return g.label(gtx, 17, colCream, tp.Name)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return g.label(gtx, 13, colAmber, tag)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return g.label(gtx, 13, colMuted, tp.Desc)
									}),
								)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return g.btn(gtx, &g.thirdClicks[i], btnText, tp.URL != "")
							}),
						)
					})
				})
		})
	})
}

func formatDownloads(n int) string {
	switch {
	case n >= 100000000:
		return fmt.Sprintf("%.1f亿", float64(n)/100000000)
	case n >= 10000:
		return fmt.Sprintf("%.1f万", float64(n)/10000)
	default:
		return strconv.Itoa(n)
	}
}

func (g *guiState) refreshPending() {
	g.pending = listPendingMods()
	g.pendingClicks = make([]widget.Clickable, len(g.pending))
	g.pendingIcons = make([]paint.ImageOp, len(g.pending))
	g.pendingIconOK = make([]bool, len(g.pending))
	for i, pm := range g.pending {
		i, pm := i, pm
		go func() {
			if op, ok := loadModIcon(pm.ProjectID, pm.IconURL); ok && i < len(g.pendingIcons) {
				g.pendingIcons[i] = op
				g.pendingIconOK[i] = true
			}
		}()
	}
}

// loadModIcon fetches the project avatar from Modrinth's CDN.
func loadModIcon(projectID, iconURL string) (paint.ImageOp, bool) {
	urls := []string{}
	if iconURL != "" {
		urls = append(urls, iconURL)
	}
	urls = append(urls, "https://cdn.modrinth.com/data/"+projectID+"/icon.png")
	for _, u := range urls {
		b, err := httpGet(u)
		if err != nil || len(b) == 0 {
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(b))
		if err == nil {
			return paint.NewImageOp(img), true
		}
	}
	return paint.ImageOp{}, false
}

func (g *guiState) modIcon(gtx layout.Context, op paint.ImageOp, ok bool, title string) layout.Dimensions {
	size := gtx.Dp(52)
	gtx.Constraints.Min = image.Pt(size, size)
	gtx.Constraints.Max = image.Pt(size, size)
	if ok {
		return widget.Image{Src: op, Fit: widget.Contain}.Layout(gtx)
	}
	paint.FillShape(gtx.Ops, colAmber, clip.UniformRRect(image.Rectangle{Max: image.Pt(size, size)}, gtx.Dp(10)).Op(gtx.Ops))
	letter := "M"
	if r := []rune(title); len(r) > 0 {
		letter = strings.ToUpper(string(r[0]))
	}
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return g.label(gtx, 22, colDarkTx, letter)
	})
}

func (g *guiState) pageMods(gtx layout.Context) layout.Dimensions {
	if g.modSearchBtn.Clicked(gtx) {
		g.searchMods()
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.heading(gtx, "模组") }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return g.editor(gtx, &g.modQuery, "搜模组，中英文都行，比如 sodium / 光影 / 小地图")
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return g.btn(gtx, &g.modSearchBtn, "搜索", true)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			s := g.modMsg
			if s == "" {
				s = "点「下载」直接从 Modrinth 官方源下到待安装区，再去「设置」里的模组页选版本安装"
				if len(g.pending) > 0 {
					s = fmt.Sprintf("待安装区有 %d 个模组，去「设置」里的模组页安装", len(g.pending))
				} else if g.selected != "" {
					s += "；当前版本 " + g.selected + " 已装模组在下面，点一下启用/禁用"
				}
			}
			return g.label(gtx, 13, colMuted, s)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(g.modHits) > 0 {
				return material.List(g.th, &g.modList).Layout(gtx, len(g.modHits), func(gtx layout.Context, i int) layout.Dimensions {
					h := g.modHits[i]
					if i < len(g.modHitClicks) && g.modHitClicks[i].Clicked(gtx) {
						pm := PendingMod{ProjectID: h.ID, Slug: h.Slug, Title: h.Title, Author: h.Author, IconURL: h.IconURL, Type: h.Type}
						g.modMsg = "正在从官方源下载 " + h.Title + "…"
						sel := g.selected
						runJobAsync("下载", func() error {
							// Shader / resource packs go straight into the
							// selected profile's own folder.
							if (h.Type == "shader" || h.Type == "resourcepack") && sel != "" {
								folder, loader := "shaderpacks", "iris"
								if h.Type == "resourcepack" {
									folder, loader = "resourcepacks", "minecraft"
								}
								base := readProfileMeta(sel).Base
								fn, err := installModrinthFile([]string{h.ID}, base, loader,
									filepath.Join(instanceDir(sel), folder), true)
								if err == nil {
									g.modMsg = h.Title + " 已下载到 " + sel + " 的 " + folder + "（" + fn + "）"
									setJob("done", "下载", g.modMsg, 100)
								}
								return err
							}
							err := modrinthDownloadPending(pm)
							g.refreshPending()
							if err == nil {
								g.modMsg = h.Title + " 已下载，去「设置」里的模组页安装"
							}
							return err
						})
					}
					return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Background{}.Layout(gtx,
							func(gtx layout.Context) layout.Dimensions {
								paint.FillShape(gtx.Ops, colCard, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(12)).Op(gtx.Ops))
								return layout.Dimensions{Size: gtx.Constraints.Min}
							},
							func(gtx layout.Context) layout.Dimensions {
								return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return g.modIcon(gtx, h.icon, h.iconOK, h.Title)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											desc := h.Desc
											if r := []rune(desc); len(r) > 90 {
												desc = string(r[:90]) + "…"
											}
											return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return g.label(gtx, 17, colCream, h.Title)
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return g.label(gtx, 13, colAmber,
														fmt.Sprintf("[%s] 作者 %s · 下载 %s · 关注 %s", typeName(h.Type), h.Author, formatDownloads(h.Downloads), formatDownloads(h.Followers)))
												}),
												layout.Rigid(func(gtx layout.Context) layout.Dimensions {
													return g.label(gtx, 13, colMuted, desc)
												}),
											)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											return g.btn(gtx, &g.modHitClicks[i], "下载", true)
										}),
									)
								})
							})
					})
				})
			}
			if len(g.localMods) == 0 {
				return g.label(gtx, 14, colMuted, "这个版本还没装模组，上面搜一个下载，再去设置里安装")
			}
			return material.List(g.th, &g.modList).Layout(gtx, len(g.localMods), func(gtx layout.Context, i int) layout.Dimensions {
				m := g.localMods[i]
				if i < len(g.modClicks) && g.modClicks[i].Clicked(gtx) {
					toggleMod(g.selected, m.Name)
					g.refreshInstalled()
				}
				state := "已启用"
				if !m.Enabled {
					state = "已禁用"
				}
				return g.rowBtn(gtx, &g.modClicks[i], m.Name+"   "+state, m.Enabled)
			})
		}),
	)
}

func (g *guiState) searchMods() {
	q := strings.TrimSpace(g.modQuery.Text())
	g.modMsg = "正在搜…"
	go func() {
		raw, sentQ, fallback, err := modrinthSearch(q)
		if err != nil {
			g.modMsg = "搜索失败：" + err.Error()
			return
		}
		var out struct {
			Hits []struct {
				ProjectID string `json:"project_id"`
				Slug      string `json:"slug"`
				Title     string `json:"title"`
				Author    string `json:"author"`
				Desc      string `json:"description"`
				IconURL   string `json:"icon_url"`
				Downloads int    `json:"downloads"`
				Followers int    `json:"follows"`
				Type      string `json:"project_type"`
			} `json:"hits"`
		}
		if json.Unmarshal(raw, &out) != nil || len(out.Hits) == 0 {
			g.modMsg = "没搜到，换个英文名试试，比如 sodium、iris、jei"
			g.modHits = nil
			return
		}
		g.modHits = nil
		for _, h := range out.Hits {
			g.modHits = append(g.modHits, modHit{
				ID: h.ProjectID, Slug: h.Slug, Title: h.Title, Author: h.Author,
				Desc: h.Desc, IconURL: h.IconURL, Downloads: h.Downloads, Followers: h.Followers,
				Type: h.Type,
			})
		}
		g.modHitClicks = make([]widget.Clickable, len(g.modHits))
		for i := range g.modHits {
			i := i
			go func() {
				if op, ok := loadModIcon(g.modHits[i].ID, g.modHits[i].IconURL); ok && i < len(g.modHits) {
					g.modHits[i].icon = op
					g.modHits[i].iconOK = true
				}
			}()
		}
		switch {
		case fallback:
			g.modMsg = "这个中文词没对应上，先给你热门模组，也可以直接搜英文名"
		case sentQ != "" && sentQ != q:
			g.modMsg = fmt.Sprintf("搜到 %d 个（已按「%s」搜），点下载进待安装区", len(g.modHits), sentQ)
		case q == "":
			g.modMsg = fmt.Sprintf("热门模组 %d 个，点下载进待安装区", len(g.modHits))
		default:
			g.modMsg = fmt.Sprintf("搜到 %d 个，点下载进待安装区，再去设置里安装", len(g.modHits))
		}
	}()
}

func (g *guiState) pageServers(gtx layout.Context) layout.Dimensions {
	servers := remoteConfig.Servers
	if len(g.serverClicks) < len(servers) {
		g.serverClicks = make([]widget.Clickable, len(servers))
	}
	if g.joinPick {
		// Pick which installed version to launch into the server.
		if len(g.joinClicks) < len(g.installed) {
			g.joinClicks = make([]widget.Clickable, len(g.installed))
		}
		if g.joinCancel.Clicked(gtx) {
			g.joinPick = false
		}
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.heading(gtx, "用哪个版本进服务器") }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return g.label(gtx, 14, colMuted, "选一个已装版本，自动下载光影（Complementary Unbound）后进 yousj.cc:25565")
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		}
		if len(g.installed) == 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return g.label(gtx, 15, colCream, "还没装游戏版本，先去「版本下载」下一个，或在设置里检测导入已有版本")
			}))
		}
		for i := range g.installed {
			i := i
			iv := g.installed[i]
			if g.joinClicks[i].Clicked(gtx) {
				g.joinPick = false
				g.selected = iv.ID
				g.saveFromEditors()
				id := iv.ID
				go func() {
					// 进服前自动检查下载光影（Fabric+Iris+Sodium+Complementary
					// Unbound），装好启用再启动；已装的只校验跳过。
					profileID, err := ensureShaderForJoin(id)
					if err != nil {
						failJob("进服光影", err)
						return
					}
					if err := launchGame(profileID, true); err != nil {
						failJob("进服务器", err)
					}
				}()
			}
			label := iv.ID + "（" + iv.Loader + "）"
			if iv.Mods > 0 {
				label += " · 模组 " + strconv.Itoa(iv.Mods) + " 个"
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return g.rowBtn(gtx, &g.joinClicks[i], label, iv.ID == g.selected)
				})
			}))
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.btn(gtx, &g.joinCancel, "取消", false) }),
		)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.heading(gtx, "服务器") }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 14, colMuted, "点服务器先选版本，每次进服自动检查下载光影（Fabric+Iris+Sodium+Complementary Unbound），装好启用再进联机，离线账号也能进")
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(g.th, &g.serverList).Layout(gtx, len(servers), func(gtx layout.Context, i int) layout.Dimensions {
				s := servers[i]
				if g.serverClicks[i].Clicked(gtx) {
					g.refreshInstalled()
					g.joinPick = true
				}
				return g.rowBtn(gtx, &g.serverClicks[i],
					fmt.Sprintf("%s   %s:%d   %s", s.Name, s.Host, s.Port, s.Desc), true)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 13, colMuted, "只可以加这一个服务器，其他服务器想加入启动器列表，联系邮箱 yousj@yousj.cc")
		}),
	)
}

// pageSettings is ONE scrollable list for the whole page (fields,
// uninstall section, pending mods, footer) so the wheel and the
// scrollbar can always reach the bottom buttons, however many mods
// or installed versions there are. Nested lists used to trap the
// scroll and hide the lower buttons.
func (g *guiState) pageSettings(gtx layout.Context) layout.Dimensions {
	if g.saveBtn.Clicked(gtx) {
		g.saveFromEditors()
		g.saveMsg = "已保存"
	}
	if g.importBtn.Clicked(gtx) {
		g.importMsg = "正在检测官方启动器 / PCL / HMCL 的已有版本…"
		go func() {
			imported := importExistingVersions()
			if len(imported) == 0 {
				g.importMsg = "没检测到新的已有版本"
			} else {
				g.importMsg = "已导入：" + joinComma(imported)
			}
			g.refreshInstalled()
		}()
	}
	if g.shortcutBtn.Clicked(gtx) {
		if lnk, err := createDesktopShortcut(); err != nil {
			g.shortcutMsg = err.Error()
			logf("[快捷方式] %v", err)
		} else {
			g.shortcutMsg = "已创建桌面快捷方式：" + lnk
			logf("[快捷方式] 已创建 %s", lnk)
		}
	}
	field := func(label string, ed *widget.Editor, hint string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.label(gtx, 14, colMuted, label) }),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.editor(gtx, ed, hint) }),
				)
			})
		}
	}
	section := func(title, sub string) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.label(gtx, 20, colCream, title) }),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.label(gtx, 13, colMuted, sub) }),
				)
			})
		}
	}
	items := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions { return g.heading(gtx, "设置") },
		field("内存 MB（4096 = 4GB）", &g.memEd, "4096"),
		field("Java 路径（留空自动找/自动下载）", &g.javaEd, "留空即可"),
		field("Azure Client ID（已内置默认，可改成自己的）", &g.azureEd, defaultAzureClientID),
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.btn(gtx, &g.saveBtn, "保存设置", true) }),
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.label(gtx, 14, colAmber, g.saveMsg) }),
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return g.btn(gtx, &g.shortcutBtn, "在桌面创建快捷方式", false)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						msg := g.shortcutMsg
						if msg == "" {
							msg = "在桌面生成「Yousj Launcher」图标，双击就能打开"
						}
						return g.label(gtx, 13, colMuted, msg)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return g.btn(gtx, &g.importBtn, "检测导入已有版本", false)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						msg := g.importMsg
						if msg == "" {
							msg = "检测官方启动器、PCL、HMCL 等目录里已下载的版本，导入后直接启动不用重下"
						}
						return g.label(gtx, 13, colMuted, msg)
					}),
				)
			})
		},
		section("已装游戏（卸载）", "卸载只删这个版本和它的实例，不影响其他版本和账号；存档默认保留"),
	}
	if g.uninstallFor != "" {
		items = append(items, g.uninstallConfirm)
	} else if len(g.installed) == 0 {
		items = append(items, func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 14, colMuted, "还没装游戏，去「版本下载」选一个")
		})
	} else {
		for i := range g.installed {
			i := i
			items = append(items, func(gtx layout.Context) layout.Dimensions {
				return g.uninstallRow(gtx, i)
			})
		}
	}
	items = append(items, section("模组（待安装）", "在「模组」页下载的模组先到这里，点安装再选装到哪个版本"))
	if g.installFor != "" {
		title := g.installFor
		for _, pm := range g.pending {
			if pm.ProjectID == g.installFor {
				title = pm.Title
			}
		}
		items = append(items, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return g.label(gtx, 16, colCream, "把 "+title+" 装到哪个版本？")
			})
		})
		for i := range g.installed {
			i := i
			items = append(items, func(gtx layout.Context) layout.Dimensions {
				return g.installTargetRow(gtx, i)
			})
		}
	} else if len(g.pending) == 0 {
		items = append(items, func(gtx layout.Context) layout.Dimensions {
			return g.label(gtx, 14, colMuted, "待安装区是空的，去「模组」页搜一个下载")
		})
	} else {
		for i := range g.pending {
			i := i
			items = append(items, func(gtx layout.Context) layout.Dimensions {
				return g.pendingRow(gtx, i)
			})
		}
	}
	items = append(items,
		func(gtx layout.Context) layout.Dimensions { return layout.Spacer{Height: unit.Dp(18)}.Layout(gtx) },
		func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Bottom: unit.Dp(24)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return g.label(gtx, 13, colMuted, "数据目录："+dataDir+"（更新只换 EXE，这里面的账号、存档、模组、设置全保留）")
			})
		},
	)
	// Right inset keeps content clear of the draggable scrollbar.
	return layout.Inset{Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return material.List(g.th, &g.pageList).Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
			return items[i](gtx)
		})
	})
}

func (g *guiState) pendingRow(gtx layout.Context, i int) layout.Dimensions {
	pm := g.pending[i]
	if i < len(g.pendingClicks) && g.pendingClicks[i].Clicked(gtx) {
		if len(g.installed) == 0 {
			g.saveMsg = "先下载一个游戏版本"
		} else {
			g.installFor = pm.ProjectID
			g.installClicks = make([]widget.Clickable, len(g.installed))
		}
	}
	var icon paint.ImageOp
	var iconOK bool
	if i < len(g.pendingIcons) {
		icon, iconOK = g.pendingIcons[i], g.pendingIconOK[i]
	}
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				paint.FillShape(gtx.Ops, colCard, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(12)).Op(gtx.Ops))
				return layout.Dimensions{Size: gtx.Constraints.Min}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return g.modIcon(gtx, icon, iconOK, pm.Title)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return g.label(gtx, 17, colCream, pm.Title)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return g.label(gtx, 13, colAmber, "作者 "+pm.Author+" · "+pm.VersionNumber)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return g.label(gtx, 13, colMuted, pm.Filename)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return g.btn(gtx, &g.pendingClicks[i], "安装", true)
						}),
					)
				})
			})
	})
}

func (g *guiState) installTargetRow(gtx layout.Context, i int) layout.Dimensions {
	iv := g.installed[i]
	if i < len(g.installClicks) && g.installClicks[i].Clicked(gtx) {
		pid, target := g.installFor, iv.ID
		g.installFor = ""
		runJobAsync("安装模组", func() error {
			err := installPendingMod(pid, target)
			g.refreshPending()
			g.refreshInstalled()
			if err == nil {
				g.saveMsg = "已装到 " + target + "，去「模组」页可启用/禁用"
				g.modMsg = ""
			}
			return err
		})
	}
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return g.rowBtn(gtx, &g.installClicks[i],
			fmt.Sprintf("装到 %s   %s · 已有模组 %d 个", iv.ID, loaderName(iv.Loader), iv.Mods), true)
	})
}

func (g *guiState) doUninstall(deleteSaves bool) {
	id := g.uninstallFor
	g.uninstallFor = ""
	runJobAsync("卸载游戏", func() error {
		err := uninstallVersion(id, deleteSaves)
		g.refreshInstalled()
		if err == nil {
			if deleteSaves {
				g.saveMsg = id + " 已卸载，存档一并删除"
			} else {
				g.saveMsg = id + " 已卸载，存档已保留，重装这个版本还能接着玩"
			}
		} else {
			g.saveMsg = err.Error()
		}
		return err
	})
}

// uninstallConfirm is the confirmation panel for one version (keep
// saves by default, optionally delete saves too, or cancel).
func (g *guiState) uninstallConfirm(gtx layout.Context) layout.Dimensions {
	if g.uninstallKeep.Clicked(gtx) {
		g.doUninstall(false)
	}
	if g.uninstallAll.Clicked(gtx) {
		g.doUninstall(true)
	}
	if g.uninstallCancel.Clicked(gtx) {
		g.uninstallFor = ""
	}
	id := g.uninstallFor
	return layout.Background{}.Layout(gtx,
		func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, colCard, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(12)).Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return g.label(gtx, 17, colCream, "确定卸载 "+id+"？")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return g.label(gtx, 13, colMuted, "会删除这个版本的游戏文件和实例（模组、配置一起删），不影响其他版本和账号数据。存档默认保留，重装这个版本还能接着玩；选「连存档一起删」则存档也删掉，删了找不回。")
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return g.btn(gtx, &g.uninstallKeep, "卸载，保留存档", true)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return g.btn(gtx, &g.uninstallAll, "卸载，连存档一起删", false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return g.btn(gtx, &g.uninstallCancel, "取消", false)
							}),
						)
					}),
				)
			})
		})
}

func (g *guiState) uninstallRow(gtx layout.Context, i int) layout.Dimensions {
	iv := g.installed[i]
	if i < len(g.uninstallClicks) && g.uninstallClicks[i].Clicked(gtx) {
		g.uninstallFor = iv.ID
		g.saveMsg = ""
	}
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Background{}.Layout(gtx,
			func(gtx layout.Context) layout.Dimensions {
				paint.FillShape(gtx.Ops, colCard, clip.UniformRRect(image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(12)).Op(gtx.Ops))
				return layout.Dimensions{Size: gtx.Constraints.Min}
			},
			func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return g.label(gtx, 17, colCream, iv.ID)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return g.label(gtx, 13, colMuted,
										fmt.Sprintf("%s · 模组 %d 个", loaderName(iv.Loader), iv.Mods))
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return g.btn(gtx, &g.uninstallClicks[i], "卸载", false)
						}),
					)
				})
			})
	})
}

func (g *guiState) pageLogs(gtx layout.Context) layout.Dimensions {
	logMu.Lock()
	lines := append([]string{}, logLines...)
	logMu.Unlock()
	if g.copyLogBtn.Clicked(gtx) {
		if err := copyToClipboard(strings.Join(lines, "\r\n")); err != nil {
			g.copyLogMsg = "复制失败：" + err.Error()
		} else {
			g.copyLogMsg = fmt.Sprintf("已复制全部日志（%d 行），Ctrl+V 粘贴发送", len(lines))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return g.heading(gtx, "日志") }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.label(gtx, 13, colAmber, g.copyLogMsg) }),
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return g.btn(gtx, &g.copyLogBtn, "复制日志", true) }),
			)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if len(lines) == 0 {
				return g.label(gtx, 14, colMuted, "暂无日志")
			}
			g.logList.ScrollToEnd = true
			return material.List(g.th, &g.logList).Layout(gtx, len(lines), func(gtx layout.Context, i int) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return g.label(gtx, 13, colMuted, lines[i])
				})
			})
		}),
	)
}
