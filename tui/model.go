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
	Name string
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
		// 测速源：首个源走官方 download_porter 接口（302 到当前版本 apk，不会随版本更新 404）；
		// 其余为官方 CDN 直链，version 更新后需要跟着换。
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
			{
				// URL 是更新接口，真实下载地址在 JSON 的 url 字段里
				Name: "AI 编程助手 (macOS arm64)",
				Target: netpkg.Target{
					URL:     decodeB64("aHR0cHM6Ly93d3cud29ya2J1ZGR5LmFpL3YyL3VwZGF0ZT9wbGF0Zm9ybT13b3JrYnVkZHktZGFyd2luLWFybTY0"),
					JSONKey: "url",
				},
			},
			// 以下三个取自公开的流量消耗测试清单，均为境内 CDN 静态资源：
			// 路径不含版本号或时间戳，版本更新后不会失效。
			{
				Name: "移*云盘 2.43G.zip (定向)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly95dW4ubWNsb3VkLjEzOS5jb20vaG9uZ3NleXVucGFuLzIuNDNHLnppcA=="),
				},
			},
			{
				Name: "移*云盘 PC 安装包",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly95dW4ubWNsb3VkLjEzOS5jb20vbUNsb3VkUGMvdjgzMi9tQ2xvdWRfU2V0dXAtMDAxLmV4ZQ=="),
				},
			},
			{
				Name: "网*公开课 视频 (167MB)",
				Target: netpkg.Target{
					URL: decodeB64("aHR0cHM6Ly9tb3YuYm4ubmV0ZWFzZS5jb20vbW92aWVNUDQvMjAxMS8zL1UvMS9TNlYyMkwwVTEubXA0"),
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
}

// NewModel 构造顶层模型
func NewModel(cfg Config) Model {
	return Model{
		cfg:   cfg,
		state: stateMenu,
		menu:  newMenuModel(),
	}
}

// Init 启动命令
func (m Model) Init() tea.Cmd {
	switch m.state {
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
		return m, nil

	case openSpeedMsg:
		m.state = stateSpeed
		m.speed = newSpeedModel(msg.urls, msg.start, msg.workers, m.width, m.height)
		return m, m.speed.Init()

	case openInfoMsg:
		m.state = stateText
		m.text = newTextModel("网络信息", m.width, m.height)
		return m, m.text.startCollect()

	case openWebSelectMsg:
		m.state = stateWebSelect
		m.webSel = newWebSelectModel(m.cfg, m.width, m.height)
		return m, nil

	case returnToMenuMsg:
		m.state = stateMenu
		m.menu = newMenuModel()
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
}

type openInfoMsg struct{}

type openWebSelectMsg struct{}

type returnToMenuMsg struct{}

type quitMsg struct{}
