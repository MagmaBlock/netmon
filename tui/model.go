package tui

import (
	"github.com/charmbracelet/bubbletea"

	netpkg "github.com/magma/netmon/net"
)

// PingTarget 是一个 ping 目标
type PingTarget struct {
	Kind    string // "icmp" | "tcp"
	Host    string
	Port    int
	Display string
	IsGW    bool
	GWIface string
	Family  netpkg.IPFamily
	Proxy   netpkg.ProxyConfig
}

// SpeedSource 测速源：Name 只用于显示，下载目标见内嵌的 net.Target
// （URL 可为直链，也可为返回 JSON 的更新接口）。
type SpeedSource struct {
	Name     string
	Overseas bool // 海外源：直连时快捷测试不会随机选中
	netpkg.Target
}

// WebSite 打开网页项
type WebSite struct {
	Name string
	URL  string
}

// Config 全局可配置项
type Config struct {
	PingHosts  []PingTarget
	SpeedItems []SpeedSource
	WebSites   []WebSite
	TCPPort    int
	Version    string
}

// DefaultConfig 返回内置默认配置
func DefaultConfig() Config {
	return Config{
		TCPPort: 443,
		PingHosts: []PingTarget{
			{Kind: "icmp", Host: "magma.ink", Display: "magma.ink   (默认)"},
			{Kind: "icmp", Host: "baidu.com", Display: "baidu.com"},
			{Kind: "icmp", Host: "cloudflare.com", Display: "cloudflare.com"},
			{Kind: "icmp", Host: "github.com", Display: "github.com"},
			{Kind: "icmp", Host: "google.com", Display: "google.com"},
		},
		// 测速源：游戏更新源走官方接口/CDN，version 更新后需要跟着换；
		// 网盘/镜像源为大文件直链，路径稳定（Rocky 的 latest 会跟随版本更新）。
		// 品牌名做了打码、URL 走 base64，避免被检索。
		SpeedItems: []SpeedSource{
			{
				Name: "原* (最新 apk 包体)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly95cy1hcGkubWlob3lvLmNvbS9ldmVudC9kb3dubG9hZF9wb3J0ZXIvbGluay95c19jbi9vZmZpY2lhbC9hbmRyb2lkX2JhY2t1cDMyMA=="),
				},
			},
			{
				Name: "星*铁道 4.4.0 增量包",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9hdXRvcGF0Y2hjbi5iaHNyLmNvbS9jbGllbnQvZGlmZi9oa3JwZ19jbi9nYW1lXzQuMy4wXzQuNC4wX2hkaWZmX1htaE9TaVNDSFFYVUhqUHouN3o="),
				},
			},
			{
				Name: "绝*零 3.2.0 包体 (分卷 004)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9hdXRvcGF0Y2hjbi5qdWVxdWxpbmcuY29tL3BhY2thZ2VfZG93bmxvYWQvb3AvY2xpZW50X2FwcC9kb3dubG9hZC8yMDI2MDgyMjEwMTExNV9hb0w1NDhrQ0FxeVRNMTFQL1ZvbHVtZVppcC9qdWVxdWxpbmdfMy4yLjBfQVMuemlwLjAwNA=="),
				},
			},
			// 以下取自公开的流量消耗测试清单，均为境内 CDN 静态资源：
			// 路径不含版本号或时间戳，版本更新后不会失效。
			{
				Name: "移*云盘 2.43G.zip (定向)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly95dW4ubWNsb3VkLjEzOS5jb20vaG9uZ3NleXVucGFuLzIuNDNHLnppcA=="),
				},
			},
			{
				// Ubuntu 点版本号会随更新变化，换版本时需要同步改 URL。
				Name: "北*大 Ubuntu 24.04 服务器版 (3.8G)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9taXJyb3JzLnBrdS5lZHUuY24vdWJ1bnR1LXJlbGVhc2VzLzI0LjA0L3VidW50dS0yNC4wNC41LWxpdmUtc2VydmVyLWFtZDY0Lmlzbw=="),
				},
			},
			// 教育网/高校镜像，均为稳定的大文件（Rocky 的 latest 链接会跟随版本更新）。
			{
				Name: "北*大 Rocky 9 最小版 (2.9G)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9taXJyb3JzLnBrdS5lZHUuY24vcm9ja3kvOS9pc29zL3g4Nl82NC9Sb2NreS05LWxhdGVzdC14ODZfNjQtbWluaW1hbC5pc28="),
				},
			},
			{
				Name: "华*科大 Rocky 9 最小版 (2.9G)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9taXJyb3JzLmh1c3QuZWR1LmNuL3JvY2t5LzkvaXNvcy94ODZfNjQvUm9ja3ktOS1sYXRlc3QteDg2XzY0LW1pbmltYWwuaXNv"),
				},
			},
			{
				Name: "北*大 CentOS 7 DVD (4.7G)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9taXJyb3JzLnBrdS5lZHUuY24vY2VudG9zLzcvaXNvcy94ODZfNjQvQ2VudE9TLTcteDg2XzY0LURWRC0yMjA3LTAyLmlzbw=="),
				},
			},
			// 海外源：均为公开测速文件，多数为 1GB 且支持 Range。
			// D*tapacket 是 CDN77 的测速文件，覆盖亚洲/欧洲/北美/大洋洲多个节点。
			// 早期用的 V*ltr 节点在部分网络下对 Range 请求返回 503（甚至探测成功后
			// 分块请求全部失败），已替换为更稳定的 CDN 节点。
			// Cloudflare 接口拒绝 Range，探测会自动回退为普通 GET 并降级单线程，
			// 因此放在列表末尾，默认选中多线程的 CDN 源。
			{
				Name:     "D*tapacket 香港 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9oa2cuZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 新加坡 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9zZ3AuZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 东京 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly90eW8uZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 法兰克福 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9mcmEuZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 伦敦 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9sb24uZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 洛杉矶 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9sYXguZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 悉尼 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9zeWQuZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 纽约 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9ueWMuZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "D*tapacket 阿姆斯特丹 1GB (CDN)",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9hbXMuZG93bmxvYWQuZGF0YXBhY2tldC5jb20vMTAwMG1iLmJpbg=="),
				},
			},
			{
				Name:     "O*H 加拿大 1GB",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9wcm9vZi5vdmguY2EvZmlsZXMvMUdiLmRhdA=="),
				},
			},
			{
				Name:     "O*H 法国 1GB",
				Overseas: true,
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9wcm9vZi5vdmgubmV0L2ZpbGVzLzFHYi5kYXQ="),
				},
			},
			{
				Name:     "C*oudflare 全球 CDN 1GB (单线程)",
				Overseas: true,
				Target: netpkg.Target{
					URL:     decodeB64("aHR0cHM6Ly9zcGVlZC5jbG91ZGZsYXJlLmNvbS9fX2Rvd24/Ynl0ZXM9MTA3Mzc0MTgyNA=="),
					Referer: "https://speed.cloudflare.com/",
				},
			},
		},
		WebSites: []WebSite{
			{Name: "itdog.cn 本地测速", URL: decodeB64("aHR0cHM6Ly93d3cuaXRkb2cuY24vbG9jYWxob3N0Lw==")},
			{Name: "ip138.com", URL: decodeB64("aHR0cHM6Ly93d3cuaXAxMzguY29tLw==")},
		},
	}
}

// state 枚举顶层视图状态
type state int

const (
	stateMenu state = iota
	stateMultiSelect
	statePing
	stateSpeedSetup
	stateSpeed
	stateInfo
	stateWebSelect
	stateText // 通用滚动文本（网络信息）
	stateQuit
)

// Model 顶层模型
type Model struct {
	cfg    Config
	state  state
	width  int
	height int

	menu       menuModel
	multiSel   multiSelectModel
	ping       pingModel
	speedSetup speedSetupModel
	speed      speedModel
	info       textModel
	webSel     webSelectModel
	text       textModel // generic text view (reused for info)
	update     *netpkg.UpdateInfo
}

// NewModel 构造顶层模型
func NewModel(cfg Config) Model {
	return Model{
		cfg:   cfg,
		state: stateMenu,
		menu:  newMenuModel(cfg.Version),
	}
}

// Init 启动命令
func (m Model) Init() tea.Cmd {
	switch m.state {
	case stateMenu:
		if netpkg.IsReleaseVersion(m.cfg.Version) {
			return checkUpdateCmd(m.cfg.Version)
		}
	case stateText:
		if len(m.text.lines) == 0 {
			return m.text.startCollect()
		}
	case statePing:
		return m.ping.Init()
	case stateSpeed:
		return m.speed.Init()
	}
	return nil
}

// Update 顶层事件路由
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.menu.width, m.menu.height = msg.Width, msg.Height
		m.multiSel.width, m.multiSel.height = msg.Width, msg.Height
		m.ping.width, m.ping.height = msg.Width, msg.Height
		m.speedSetup.width, m.speedSetup.height = msg.Width, msg.Height
		m.speed.width, m.speed.height = msg.Width, msg.Height
		m.webSel.width, m.webSel.height = msg.Width, msg.Height
		m.text.width, m.text.height = msg.Width, msg.Height

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		}

	case openPingMsg:
		// 切换到 ping 视图，targets 已就绪
		m.state = statePing
		m.ping = newPingModel(m.cfg, msg.targets, m.width, m.height)
		return m, m.ping.Init()

	case openMultiSelectMsg:
		m.state = stateMultiSelect
		m.multiSel = newMultiSelectModel(m.cfg, msg.action, m.width, m.height)
		return m, m.multiSel.Init()

	case openSpeedSelectMsg:
		m.state = stateSpeedSetup
		m.speedSetup = newSpeedSetupModel(m.cfg, m.width, m.height)
		return m, m.speedSetup.Init()

	case openSpeedMsg:
		m.state = stateSpeed
		m.speed = newSpeedModel(msg.urls, msg.start, msg.workers, msg.proxy, m.width, m.height)
		return m, m.speed.Init()

	case openInfoMsg:
		m.state = stateText
		m.text = newTextModel("网络信息", m.width, m.height)
		return m, m.text.startCollect()

	case openWebSelectMsg:
		m.state = stateWebSelect
		m.webSel = newWebSelectModel(m.cfg, m.width, m.height)
		return m, nil

	case updateCheckedMsg:
		if msg.info != nil {
			m.update = msg.info
			m.menu.setUpdate(msg.info)
		}
		return m, nil

	case returnToMenuMsg:
		m.state = stateMenu
		m.menu = newMenuModel(m.cfg.Version)
		m.menu.setUpdate(m.update)
		m.menu.width, m.menu.height = m.width, m.height
		return m, nil

	case quitMsg:
		return m, tea.Quit
	}

	// 派发到当前状态对应的子模型
	switch m.state {
	case stateMenu:
		mm, cmd := m.menu.Update(msg)
		m.menu = mm.(menuModel)
		return m, cmd
	case stateMultiSelect:
		mm, cmd := m.multiSel.Update(msg)
		m.multiSel = mm.(multiSelectModel)
		return m, cmd
	case statePing:
		mm, cmd := m.ping.Update(msg)
		m.ping = mm.(pingModel)
		return m, cmd
	case stateSpeedSetup:
		mm, cmd := m.speedSetup.Update(msg)
		m.speedSetup = mm.(speedSetupModel)
		return m, cmd
	case stateSpeed:
		mm, cmd := m.speed.Update(msg)
		m.speed = mm.(speedModel)
		return m, cmd
	case stateText:
		mm, cmd := m.text.Update(msg)
		m.text = mm.(textModel)
		return m, cmd
	case stateWebSelect:
		mm, cmd := m.webSel.Update(msg)
		m.webSel = mm.(webSelectModel)
		return m, cmd
	}
	return m, nil
}

// View 顶层渲染
func (m Model) View() string {
	var body string
	switch m.state {
	case stateMenu:
		body = m.menu.View()
	case stateMultiSelect:
		body = m.multiSel.View()
	case statePing:
		body = m.ping.View()
	case stateSpeedSetup:
		body = m.speedSetup.View()
	case stateSpeed:
		body = m.speed.View()
	case stateText:
		body = m.text.View()
	case stateWebSelect:
		body = m.webSel.View()
	}
	return fitScreen(body, m.width, m.height)
}

// ===== 子模型间切换的消息 =====

type openPingMsg struct {
	targets []PingTarget
}

type openMultiSelectMsg struct {
	action string // "icmp" | "tcp"
}

type openSpeedSelectMsg struct{}

type openSpeedMsg struct {
	urls    []SpeedSource
	start   SpeedSource
	workers int
	proxy   netpkg.ProxyConfig
}

type openInfoMsg struct{}

type openWebSelectMsg struct{}

type returnToMenuMsg struct{}

type quitMsg struct{}
