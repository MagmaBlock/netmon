package tui

import (
	"context"
	stdnet "net"
	"strings"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	netpkg "github.com/magma/netmon/net"
)

// multiSelectModel ICMP/TCP 选择目标的多选菜单
type multiSelectModel struct {
	cfg       Config
	action    string // "icmp" / "tcp"
	labels    []string
	checked   []bool
	sel       int
	width     int
	height    int
	familySel int
	proxySel  int

	// ICMP 用：网关始终占据固定索引，查询完成后原位更新。
	gwIdx        int
	gw           string
	gwIface      string
	gwPending    bool
	startPending bool

	// TCP 用：默认检测并使用系统代理，未检测到时直连。
	proxyPending bool
	proxyConfig  netpkg.ProxyConfig
	proxyErr     error
}

var icmpFamilyItems = [...]struct {
	label  string
	family netpkg.IPFamily
}{
	{label: "自动", family: netpkg.IPFamilyAuto},
	{label: "IPv4", family: netpkg.IPFamilyV4},
	{label: "IPv6", family: netpkg.IPFamilyV6},
}

var tcpProxyItems = [...]struct {
	label string
	mode  netpkg.ProxyMode
}{
	{label: "系统代理", mode: netpkg.ProxyModeSystem},
	{label: "直连", mode: netpkg.ProxyModeDirect},
}

func newMultiSelectModel(cfg Config, action string, w, h int) multiSelectModel {
	m := multiSelectModel{cfg: cfg, action: action, width: w, height: h, gwIdx: -1}
	for _, ph := range cfg.PingHosts {
		m.labels = append(m.labels, ph.Display)
	}
	m.checked = make([]bool, len(m.labels))
	if action == "icmp" {
		// 默认勾选 magma.ink / cloudflare / 网关。
		if len(m.labels) > 0 {
			m.checked[0] = true // magma.ink
		}
		if len(m.labels) > 2 {
			m.checked[2] = true // cloudflare.com
		}
		// 先放入固定占位，避免查询完成时列表突然增加；默认选中，
		// 因而快速按 Enter 时会等待查询完成后再开始。
		m.gwIdx = len(m.labels)
		m.labels = append(m.labels, "网关  (检测中...)")
		m.checked = append(m.checked, true)
		m.gwPending = true
	} else if action == "tcp" {
		// TCP 默认勾选 magma.ink / cloudflare / github / google。
		for i, ph := range cfg.PingHosts {
			switch ph.Host {
			case "magma.ink", "cloudflare.com", "github.com", "google.com":
				m.checked[i] = true
			}
		}
		m.proxyPending = true
	}
	return m
}

func (m multiSelectModel) Init() tea.Cmd {
	switch m.action {
	case "icmp":
		return func() tea.Msg {
			gw, iface, err := defaultGateway()
			return gatewayReadyMsg{gw: gw, iface: iface, err: err}
		}
	case "tcp":
		host := "example.com"
		if len(m.cfg.PingHosts) > 0 {
			host = m.cfg.PingHosts[0].Host
		}
		return func() tea.Msg {
			config, err := netpkg.DetectSystemProxy(context.Background(), host, m.cfg.TCPPort)
			return proxyReadyMsg{config: config, err: err}
		}
	}
	return nil
}

type gatewayReadyMsg struct {
	gw    string
	iface string
	err   error
}

type proxyReadyMsg struct {
	config netpkg.ProxyConfig
	err    error
}

func (m multiSelectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case gatewayReadyMsg:
		if m.gwIdx < 0 || m.gwIdx >= len(m.labels) {
			return m, nil
		}
		m.gwPending = false
		if msg.gw != "" {
			m.gw = msg.gw
			m.gwIface = msg.iface
			label := "网关  " + msg.gw
			if msg.iface != "" {
				label += "   (接口 " + msg.iface + ")"
			}
			m.labels[m.gwIdx] = label
		} else {
			m.checked[m.gwIdx] = false
			if msg.err != nil {
				m.labels[m.gwIdx] = "网关  (检测失败)"
			} else {
				m.labels[m.gwIdx] = "网关  (未找到)"
			}
		}
		if m.startPending {
			m.startPending = false
			return m, m.startPing()
		}
		return m, nil

	case proxyReadyMsg:
		if m.action != "tcp" {
			return m, nil
		}
		m.proxyPending = false
		m.proxyConfig = msg.config
		m.proxyErr = msg.err
		if m.startPending {
			m.startPending = false
			return m, m.startPing()
		}
		return m, nil

	case tea.KeyMsg:
		if m.startPending {
			switch msg.String() {
			case "q", "esc":
				return m, sendCmd(returnToMenuMsg{})
			}
			return m, nil
		}

		n := len(m.labels)
		switch msg.String() {
		case "up", "k":
			if n > 0 {
				m.sel = (m.sel - 1 + n) % n
			}
		case "down", "j":
			if n > 0 {
				m.sel = (m.sel + 1) % n
			}
		case "left", "h", "shift+tab":
			switch m.action {
			case "icmp":
				m.familySel = (m.familySel - 1 + len(icmpFamilyItems)) % len(icmpFamilyItems)
			case "tcp":
				m.proxySel = (m.proxySel - 1 + len(tcpProxyItems)) % len(tcpProxyItems)
			}
		case "right", "l", "tab":
			switch m.action {
			case "icmp":
				m.familySel = (m.familySel + 1) % len(icmpFamilyItems)
			case "tcp":
				m.proxySel = (m.proxySel + 1) % len(tcpProxyItems)
			}
		case " ":
			if n > 0 && (m.sel != m.gwIdx || m.gwPending || m.gw != "") {
				m.checked[m.sel] = !m.checked[m.sel]
			}
		case "a":
			for i := range m.checked {
				m.checked[i] = i != m.gwIdx || m.gwPending || m.gw != ""
			}
		case "n":
			for i := range m.checked {
				m.checked[i] = false
			}
		case "enter":
			if m.gwPending && m.gwIdx >= 0 && m.checked[m.gwIdx] {
				m.startPending = true
				return m, nil
			}
			if m.action == "tcp" && m.proxySel == 0 && m.proxyPending {
				m.startPending = true
				return m, nil
			}
			return m, m.startPing()
		case "q", "esc":
			return m, sendCmd(returnToMenuMsg{})
		}
	}
	return m, nil
}

// startPing 把当前勾选项转成 PingTarget 列表，发出 openPingMsg
func (m multiSelectModel) startPing() tea.Cmd {
	var targets []PingTarget
	family := m.ipFamily()
	proxyConfig := m.tcpProxyConfig()
	for i, c := range m.checked {
		if !c {
			continue
		}
		if i == m.gwIdx {
			if m.gw == "" {
				continue
			}
			disp := "网关 " + m.gw
			gatewayFamily := family
			if family == netpkg.IPFamilyV6 {
				if ip := stdnet.ParseIP(m.gw); ip != nil && ip.To4() != nil {
					gatewayFamily = netpkg.IPFamilyV4
				}
			}
			targets = append(targets, PingTarget{Kind: "icmp", Host: m.gw, Display: disp, IsGW: true, GWIface: m.gwIface, Family: gatewayFamily})
			continue
		}
		ph := m.cfg.PingHosts[i]
		if m.action == "icmp" {
			targets = append(targets, PingTarget{Kind: "icmp", Host: ph.Host, Display: ph.Host, Family: family})
		} else {
			targets = append(targets, PingTarget{Kind: "tcp", Host: ph.Host, Port: m.cfg.TCPPort, Display: ph.Host + ":" + itoa(m.cfg.TCPPort), Proxy: proxyConfig})
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return sendCmd(openPingMsg{targets: targets})
}

func (m multiSelectModel) ipFamily() netpkg.IPFamily {
	if m.action != "icmp" || m.familySel < 0 || m.familySel >= len(icmpFamilyItems) {
		return netpkg.IPFamilyAuto
	}
	return icmpFamilyItems[m.familySel].family
}

func (m multiSelectModel) renderIPFamilyBar() string {
	var b strings.Builder
	b.WriteString("  地址族: ")
	for i, item := range icmpFamilyItems {
		if i > 0 {
			b.WriteString("  ")
		}
		label := " " + item.label + " "
		if i == m.familySel {
			b.WriteString(selStyle.Render(label))
		} else {
			b.WriteString(itemStyle.Render(label))
		}
	}
	return b.String()
}

func (m multiSelectModel) tcpProxyConfig() netpkg.ProxyConfig {
	if m.action != "tcp" || m.proxySel < 0 || m.proxySel >= len(tcpProxyItems) {
		return netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}
	}
	if tcpProxyItems[m.proxySel].mode == netpkg.ProxyModeDirect {
		return netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}
	}
	return m.proxyConfig
}

func (m multiSelectModel) renderTCPProxyBar() string {
	var b strings.Builder
	b.WriteString("  连接: ")
	for i, item := range tcpProxyItems {
		if i > 0 {
			b.WriteString("  ")
		}
		label := " " + item.label + " "
		if i == m.proxySel {
			b.WriteString(selStyle.Render(label))
		} else {
			b.WriteString(itemStyle.Render(label))
		}
	}
	switch {
	case m.proxyPending:
		b.WriteString(dimStyle.Render("  (检测中...)"))
	case m.proxyErr != nil:
		b.WriteString(errStyle.Render("  (检测失败，将直连)"))
	case m.proxyConfig.URL == "":
		b.WriteString(dimStyle.Render("  (未检测到，将直连)"))
	default:
		b.WriteString(dimStyle.Render("  (" + netpkg.ProxyDisplay(m.proxyConfig) + ")"))
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}

func (m multiSelectModel) View() string {
	var b strings.Builder
	kindName := "ICMP"
	subtitle := "←→ 地址族  Space 多选  Enter 开始"
	if m.action == "tcp" {
		kindName = "TCP"
		subtitle = "←→ 连接方式  Space 多选  Enter 开始"
	}
	b.WriteString(header(kindName+" Ping — 选择目标 (可多选)", subtitle, m.width))
	b.WriteString("\n")

	top := 3
	if m.action == "icmp" {
		b.WriteString(m.renderIPFamilyBar())
	} else {
		b.WriteString(m.renderTCPProxyBar())
	}
	b.WriteString("\n")
	top++
	avail := m.height - top - 1
	n := len(m.labels)
	first := 0
	if n > 0 {
		first = m.sel - avail/2
		if first < 0 {
			first = 0
		}
		if first+avail > n {
			first = n - avail
		}
		if first < 0 {
			first = 0
		}
	}
	for i := first; i < n && i < first+avail; i++ {
		mark := uncheckedMark
		if m.checked[i] {
			mark = checkedMark
		}
		label := cursorMark + " " + mark + " " + m.labels[i]
		if i == m.sel {
			label = padTo(label, m.width-4)
			b.WriteString("  ")
			b.WriteString(selStyle.Render(label))
		} else {
			label = "  " + mark + " " + m.labels[i]
			b.WriteString("  ")
			b.WriteString(itemStyle.Render(label))
		}
		b.WriteString("\n")
	}
	for i := top + min(n, avail); i < m.height-1; i++ {
		b.WriteString("\n")
	}
	cnt := 0
	for _, c := range m.checked {
		if c {
			cnt++
		}
	}
	_ = lipgloss.Width
	footerText := " Space 切换选中   a 全选   n 全不选   Enter 开始(" + itoa(cnt) + ")   q 取消"
	if m.action == "icmp" {
		footerText = " ←→ 地址族   Space 切换   Enter 开始(" + itoa(cnt) + ")   q 取消"
	} else {
		footerText = " ←→ 连接方式   Space 切换   Enter 开始(" + itoa(cnt) + ")   q 取消"
	}
	if m.startPending {
		if m.action == "icmp" {
			footerText = " 正在检测默认网关，完成后自动开始   q 取消"
		} else {
			footerText = " 正在检测系统代理，完成后自动开始   q 取消"
		}
	} else if m.gwPending {
		footerText = " 网关检测中；选中网关时 Enter 会等待检测完成   q 取消"
	} else if m.action == "tcp" && m.proxySel == 0 && m.proxyPending {
		footerText = " 系统代理检测中；Enter 会等待检测完成   q 取消"
	}
	b.WriteString(footer(footerText, m.width))
	return b.String()
}
