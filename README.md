# Yousj Launcher

![icon](icon.png)

一个简单好用的 Minecraft Java 版启动器，Windows 原生窗口程序（Go + Gio），不是本地网站，不开 127.0.0.1。

## 下载

- 最新版安装包：https://yousj.cc/etWUq2wfYHVs （v1.0.14，自有传文件，48 小时有效）；便携版：https://yousj.cc/emXysLOSRv7r
- 或到本仓库 Releases 下载 `YousjLauncher-v1.0.14.zip`，解压双击 `YousjLauncher.exe` 即可，免安装

## 功能

- 离线账号：填个名字就能玩单机和我们自己的服务器
- 微软正版登录：点一下自动复制设备码并打开浏览器，Ctrl+V 粘贴按回车登录
- 版本下载：原版 / Fabric / Forge，游戏文件走 Mojang 官方源，加载器走各自官方源，下完自动识别
- 第三方系列：「版本下载」里的「第三方」页有 Pumpkin（Rust 重写 Minecraft 服务端，本机开服后原版连 localhost:25565）、Veloren（Rust 体素 RPG）、ClassiCube（C 重写经典版客户端）、Luanti、Craft、Terasology，官方源下载并启动；Valence 是 Rust 服务端框架、无成品下载，卡片里标明。第三方游戏连不了 Minecraft 服务器，卡片里都写清楚
- 模组：中英文搜索（sodium / 光影 / 小地图），结果带头像、作者、下载量；点下载从 Modrinth 官方源下到待安装区，再去「设置」里的模组页选版本安装，可启用/禁用
- 一键真实光影+布娃娃：选好版本点一下，自动装 Fabric+Iris+Sodium+Complementary Unbound（最真实，默认开启）+BSL 备选+Ragdolls 布娃娃，全走 Modrinth 官方源；光影和布娃娃是客户端的，Paper 服务器不用装，进服照样生效
- 模组搜索同时搜模组/光影包/资源包，结果标类型，光影包直接下到 shaderpacks
- 服务器：点一下直接启动游戏并自动进联机，离线账号也能进
- 卸载游戏：「设置」里每个已装版本有卸载按钮，二次确认，存档默认保留，也可选连存档一起删，不影响其他版本和账号
- 检查更新：右下角按钮，有新版直接下载并重启，只换 EXE，账号/存档/模组/设置全保留
- 每个版本独立实例目录，存档和模组互不干扰；Java 自动找，找不到自动下载 Temurin JRE
- 无边框深色窗口，任务栏和窗口图标是 Y 标，高 DPI 清晰渲染

## 服务器

启动器里目前只有我们自己的服务器 `yousj.cc:25565`，不开放自己添加其他服务器。
其他服务器想加入启动器列表，联系邮箱：yousj@yousj.cc

## 数据目录

游戏、存档、模组都在 EXE 旁边的 `YousjData` 文件夹，拷走整个文件夹就能带走。

## 从源码构建

需要 Go 和 mingw-w64（Windows 交叉编译）：

```sh
x86_64-w64-mingw32-windres -O coff app.rc rsrc_windows_amd64.syso
GOOS=windows GOARCH=amd64 CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc \
  go build -ldflags "-H windowsgui -s -w" -o YousjLauncher.exe .
```

## 说明

- 需要 Windows 10/11
- 本项目与 Mojang、微软、网易无任何关联，Minecraft 是 Mojang 的商标
- 支持正版：正版登录后可进正版服务器

## License

MIT + NO CLAUDE License (MITNC-1.0) — see [LICENSE](LICENSE). No Claude / Anthropic use permitted.
