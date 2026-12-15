# netmon

> 跨平台网络监测 TUI —— 单二进制、零运行时依赖，用 Go + [bubbletea](https://github.com/charmbracelet/bubbletea) 重写自 Python/curses 版。

一个命令行下的网络排障与测速工具，把日常要敲的一串命令（`ping` / `nc` / `curl` / `ifconfig` / `route` / `scutil --dns` …）收进一个 TUI，方向键即可切换。

## 截图


<table style="width:100%">
<tr>
<td align="center"><img src="docs/screenshots/01-menu.png" width="100%"><br><sub>主菜单</sub></td>
<td align="center"><img src="docs/screenshots/02-multisel-icmp.png" width="100%"><br><sub>ICMP 多选</sub></td>
</tr>
<tr>
<td align="center"><img src="docs/screenshots/03-multisel-tcp.png" width="100%"><br><sub>TCP 多选</sub></td>
<td align="center"><img src="docs/screenshots/04-ping-icmp.png" width="100%"><br><sub>ICMP Ping</sub></td>
</tr>
<tr>
<td align="center"><img src="docs/screenshots/05-ping-tcp.png" width="100%"><br><sub>TCP Ping</sub></td>
<td align="center"><img src="docs/screenshots/06-ping-multi.png" width="100%"><br><sub>多目标分屏</sub></td>
</tr>
<tr>
<td align="center"><img src="docs/screenshots/07-speed-setup.png" width="100%"><br><sub>测速配置</sub></td>
<td align="center"><img src="docs/screenshots/08-speed-running.png" width="100%"><br><sub>测速运行中</sub></td>
</tr>
<tr>
<td align="center"><img src="docs/screenshots/09-speed-done.png" width="100%"><br><sub>测速完成</sub></td>
<td align="center"><img src="docs/screenshots/10-netinfo.png" width="100%"><br><sub>网络信息</sub></td>
</tr>
<tr>
<td align="center"><img src="docs/screenshots/11-web.png" width="100%"><br><sub>打开网页</sub></td>
<td></td>
</tr>
</table>

## 功能

| # | 功能        | 说明 |
|---|------------|------|
| 1 | ICMP Ping  | 调用系统 `ping`（免 root），支持自动 / IPv4 / IPv6，单/多选**分屏**同时 ping 多目标 |
| 2 | TCP Ping   | 纯 Go TCP 探测，支持系统代理 / 直连、HTTP CONNECT / HTTPS CONNECT / SOCKS5 |
| 3 | 下载测速    | 纯 Go `net/http`，**不落盘**；支持系统代理 / 直连、1 / 4 / 8 / 16 线程、实时速度 / 平均速度 / 进度 / ETA |
| 4 | Ping 网关（快捷） | 主菜单统一在 ICMP 目标列表选择网关；`./netmon 4` 仍可快捷直达 |
| 5 | 网络信息    | 网卡 / DNS / 网关连通性 / 直连与代理出口 IP、归属地 |
| 6 | 打开网页    | 平台默认浏览器（`open` / `xdg-open` / `start`） |

主菜单启动时还会异步检查 GitHub 最新 Release：有新版本时在菜单底部提示，按 `u` 打开下载页。该功能没有快捷参数，详见[自动更新检测](#自动更新检测)。

### ICMP 地址族

- 目标选择页使用 `← →` / `Tab` 在 **自动、IPv4、IPv6** 之间切换。
- 默认选择**自动**，不向系统 `ping` 显式添加 `-4` / `-6`，由系统自行选择地址族。
- 强制 IPv4 / IPv6 时，Windows 和 Linux 使用对应参数；macOS 的 IPv6 使用系统 `ping6`。
- 强制 IPv6 时，如果检测到的默认网关明确是 IPv4 地址，仅网关回退到 IPv4；其他公网目标仍严格使用 IPv6。

### TCP 系统代理

- 目标选择页使用 `← →` / `Tab` 在**系统代理、直连**之间切换，默认选择系统代理。
- 优先读取 `HTTP_PROXY` / `HTTPS_PROXY` / `NO_PROXY` / `ALL_PROXY`；Windows 继续解析当前用户的 Internet 选项（含手动代理、自动检测和 PAC），macOS 读取 `scutil --proxy`。
- 未检测到代理或检测失败时自动直连；已检测到代理但隧道连接失败时直接报告失败，不静默绕过代理。
- 检测结果短期缓存（成功 30s / 失败 5s），避免 TCP Ping、测速和网络信息页重复等待；macOS 单次检测最多 2s。
- 支持 HTTP CONNECT、HTTPS CONNECT 和 SOCKS5；结果行明确标记 `[代理/TLS]` 或 `[直连]`。
- 对默认的 443 目标，代理隧道建立后继续完成目标 TLS 握手再停止计时，避免只测到本地代理的快速应答。

### 下载测速

- **快捷测试**：三套预设——**国内直连、境外代理、境外直连**；`↑↓` 选择预设，`Enter` 直接开跑，候选源和失败自动切源都限定在对应范围。
- **自定义测试**：用 `↑↓` 移到「范围」「连接方式」后按 `←→` 切换，默认系统代理（未检测到则直连）；再选择具体源和 1 / 4 / 8 / 16 并发线程（默认 8 线程）。`s` / `p` 可快捷切换范围 / 连接方式。
- **代理测速**：系统代理检测与 TCP Ping 共用同一套逻辑（HTTP CONNECT / HTTPS CONNECT / SOCKS5），未检测到或检测失败时按直连继续。检测结果短期缓存 30 秒，配置页和测速启动不会重复等待；macOS 单次检测最多等 2 秒。
- **计时口径**：平均速度和下载时间从**首个下载字节**开始计算，代理检测 / Range 探测 / 建连时间单独显示为「连接耗时」，避免慢启动把平均速度拉低。
- **国内源**：游戏更新、网盘、北大 / 华科 Ubuntu / Rocky / CentOS 镜像等大文件。
- **海外源**：内置 Cloudflare（全球 Anycast，1GB，单线程）、Datapacket / CDN77（香港、新加坡、东京、法兰克福、伦敦、洛杉矶、悉尼、纽约、阿姆斯特丹）、OVH（法国、加拿大）等 1GB 公开测速文件。
- **并发方式**：使用 HTTP `Range` 分块并发读取到 `io.Discard`，不写磁盘；服务器拒绝 `Range` 时自动回退单线程。
- **测速中操作**：运行中或完成后都停留在测速页；`←→` / `↑↓`（`h l` / `j k`）可在当前源组（国内 / 海外）内循环切换节点并立即开始新一轮测试，`r` 重新测试当前节点，适合反复对比疑似不稳定的节点，或在测速小文件快速完成后立刻重测。自动失败转移只在同组内本轮未尝试过的节点里选，手动切换不会清空这条记录。`q` / `Esc` 停止（或结束）当前测试并返回，`Ctrl+C` 强制退出。
- **界面提示**：实时显示进度、瞬时/平均速度、连接耗时、下载时间、ETA、实际连接方式，以及当前源在组内的序号（如 `当前源 (2/9)`）。

### 网络信息视图覆盖

- **基本信息**：活动接口、默认网关
- **网卡**：状态（active/up/down）、MAC、MTU、IPv4、子网掩码、IPv6、RX/TX 流量统计
- **DNS**：服务器列表 + 实测一次 `www.baidu.com` 解析延迟（毫秒）
- **网关连通性**：4 次 ping 默认网关，提取最小延迟 + 丢包率
- **直连公网 IP**：via [itdog.cn](https://itdog.cn)
  - IPv4：`4.itdog.cn` / IPv6：`6.itdog.cn` / 优先版：`v.itdog.cn`
  - 归属地：再请求 `ipinfo.io`，显示 `城市 / 省 / 国家  [ASN 运营商]`
- **代理出口 IP**：检测系统代理后请求 `ipinfo.io/json`，显示代理地址、出口 IP、地址族和 `城市 / 省 / 国家  [ASN 运营商]`
- 直连 HTTP 客户端显式禁用代理，代理出口客户端显式绑定检测结果，避免两组数据互相污染

所有耗时项（网卡 / DNS / DNS 延迟 / 网关 ping / 直连公网 IP / 代理出口 IP）**并发收集**；同一出口的请求保持串行以避免限流。

### 自动更新检测

- 主菜单启动时异步请求 `https://api.github.com/repos/MagmaBlock/netmon/releases/latest`，不阻塞界面，失败静默忽略。
- 当前版本取自构建时注入的版本号（发布构建会在主菜单副标题显示）；非发布版本（如本地构建的 `dev`）跳过检查。
- 检测到更高的 Release 版本时，在主菜单底部显示 `发现新版本 vX.Y.Z（当前 vA.B.C），按 u 打开下载页`；终端过窄时自动换成 `↑ 新版本 vX.Y.Z  按 u 更新`。
- 复用系统代理检测；如遇 GitHub API 匿名限流，可设置环境变量 `GITHUB_TOKEN`（建议只读细粒度 token，该请求会经系统代理发出）。
- 只对注入了版本号的发布包生效：v0.5.0 及更早的包没有版本号，启动时按 `dev` 处理，不会收到提示。

## 平台

| 平台 | GOOS | GOARCH | 备注 |
|------|------|--------|------|
| macOS | darwin  | arm64 / amd64 | 桌面 / 笔记本 |
| Linux | linux   | amd64 / arm64 | 服务器 / 桌面 / 树莓派 |
| Windows | windows | amd64 | Win10+；使用 PowerShell 获取网关/网卡/DNS，推荐 Windows Terminal |

ICMP 走系统 `ping` 命令（无需 root）；TCP/测速/公网IP 走纯 Go，单二进制开箱即用。

## 编译

要求 Go 1.26+。

macOS / Linux：

```bash
mkdir -p dist
go build -o dist/netmon .
./dist/netmon
```

本地直接构建版本为 `dev`，不触发更新检查；需要验证版本比较时可注入版本号：

```bash
go build -ldflags "-X main.version=v0.5.0" -o dist/netmon .
```

发布流程会按 Git tag 自动注入 `-X main.version=vX.Y.Z`。

Windows PowerShell：

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
go build -o dist\netmon.exe .
.\dist\netmon.exe
```

从 macOS / Linux 交叉编译全部目标：

```bash
mkdir -p dist
for t in "darwin arm64" "darwin amd64" "linux amd64" "linux arm64" "windows amd64"; do
  set -- $t
  ext=""; [ "$1" = "windows" ] && ext=".exe"
  GOOS=$1 GOARCH=$2 go build -o "dist/netmon-$1-$2$ext" .
done
```

## 使用

```bash
./netmon          # 进入主菜单
./netmon 1        # 快捷直达 ICMP Ping（默认目标）
./netmon 2        #   TCP Ping
./netmon 3        #   下载测速（默认源，8 线程）
./netmon 3 1      #   下载测速（默认源，1 线程）
./netmon 4        #   Ping 网关
./netmon 5        #   网络信息
./netmon 6        #   打开网页（在浏览器打开首项）
```

测速快捷参数格式为 `./netmon 3 [线程数]`；线程数必须是正整数，快捷直达默认系统代理（未检测到则直连）并只使用国内源。需要选海外源或改连接方式时，从主菜单进入「下载测速」配置页操作。Windows 下将 `./netmon` 换成 `.\netmon.exe`。

### 通用按键

- `↑↓` / `j k`：上下选择 / 移动焦点
- `← →` / `Tab`：切换 ICMP 地址族、TCP 连接方式；测速配置页用 `←→` 切换范围/连接方式或源列/线程列，`Tab` 依次切换五个焦点区
- 测速页：`←→` / `↑↓`（`h l` / `j k`）在当前源组内切换节点并立即重测，`r` 重新测试当前源，`q` / `Esc` 停止并返回
- `s` / `p`：在测速配置页快捷切换国内 / 海外源、直连 / 系统代理
- `Space`：多选切换（`a` 全选 / `n` 全不选）
- `u`：主菜单发现新版本时打开 GitHub Release 下载页
- `Enter`：确认
- `q` / `Esc`：返回 / 退出
- `Ctrl+C`：强制退出

## 项目结构

```
netmon/
├── go.mod / go.sum
├── main.go                  # 入口、主菜单编排、快捷直达参数
├── net/                     # 网络与测速逻辑
│   ├── ping.go              # ICMP（系统 ping）+ TCP Ping 循环
│   ├── gateway.go           # 取默认网关（darwin/linux/windows）
│   ├── netinfo.go           # 网络信息收集（并发）
│   ├── netinfo_test.go      # 代理出口解析与客户端隔离测试
│   ├── encoding.go          # Windows 本地命令输出解码
│   ├── proxy.go             # 系统代理检测 + HTTP CONNECT / SOCKS5 隧道
│   ├── proxy_test.go        # 直连与代理隧道回归测试
│   ├── speedtest.go         # 单/多线程下载测速（直连 / 系统代理）
│   ├── speedtest_test.go    # Range 探测、代理与计时回归测试
│   ├── update.go            # GitHub Release 自动更新检测与版本比较
│   ├── update_test.go       # 版本比较与更新接口回归测试
│   └── open.go              # 打开浏览器（平台分派）
├── tui/                     # bubbletea 视图层
│   ├── model.go             # 顶层 Model + 状态机路由
│   ├── menu.go / multiselect.go / ping.go
│   ├── speedsetup.go / speed.go
│   ├── update.go            # 启动时异步检查更新
│   ├── style.go / layout.go / screen.go / text.go / web.go / util.go
│   └── shotgen_test.go      # 截图生成（build tag `shotgen`，默认不参与测试）
├── tools/shotrender/        # ANSI → PNG 截图渲染（开发用）
├── docs/screenshots/        # README 截图（PNG）
└── dist/                    # 编译产物（gitignored）
```

## 开发

- Go 1.26+
- 测试：`go test ./...`
- 构建检查：`go build ./...`
- 国内网络环境如拉取依赖失败：`go env -w GOPROXY=https://goproxy.cn,direct`
- 重生成截图：先 `go test ./tui -tags=shotgen -run TestShotGen` 写出 `shots/*.ans`，再 `go run ./tools/shotrender` 渲染到 `docs/screenshots/`（需要本机安装 Chrome / Chromium）

## License

MIT