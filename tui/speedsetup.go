package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	netpkg "github.com/magma/netmon/net"
)

// speedSetupModel 是"下载测速"的配置屏。五个焦点区:
//
//	快捷测试块、范围、连接方式、源列、线程列。
//
// 导航:
//
//	↑↓    垂直移动；快捷预设、源列、线程列内部选择
//	← →   范围/连接方式切换选项；源列 ↔ 线程列
//	Tab   依次切换焦点区
//	Enter 快捷预设 → 直接跑；范围/连接方式 → 下一步；源列 → 线程列；线程列 → 启动
//	s/p   快捷切换范围 / 连接方式
//
// 视觉:
//
//	聚焦区标题 = ▶ + 强调色；选中项 = 反白高亮，未聚焦区的选中项 = ●。
//	底部状态行始终显示"即将使用：X · Y"，让用户随时知道会跑什么。
type speedSetupModel struct {
	cfg    Config
	srcSel int // 当前范围内可见源的下标
	wkrSel int
	focus  int // focusQuick / focusScope / focusProxy / focusSource / focusWorker
	width  int
	height int

	quickSel int // 快捷测试预设下标

	// 范围：国内 / 海外。只影响自定义测试的源列表。
	scopeSel int

	// 连接方式：直连 / 系统代理。检测异步进行，只影响界面提示；
	// 真正的代理判断在测速时按每个源的 URL 主机进行（NO_PROXY 可能不同）。
	proxySel     int
	proxyPending bool
	proxyConfig  netpkg.ProxyConfig
	proxyErr     error
}

const (
	focusQuick = iota
	focusScope
	focusProxy
	focusSource
	focusWorker
)

// workerItem 是一个并发度档位。
type workerItem struct {
	label     string
	workers   int
	isDefault bool
}

// workerItems 并发度档位（顺序即显示顺序），默认档位由 isDefault 标记。
var workerItems = []workerItem{
	{"1 单线程 (传统测速)", 1, false},
	{"4 线程并发", 4, false},
	{"8 线程并发", 8, true},
	{"16 线程并发", 16, false},
}

// defaultWorkers 是线程列的默认档位并发数。服务器普遍能跑满，8 线程是常用选择。
// 直接由 workerItems 中标 isDefault 的档位导出，避免与档位表脱节。
var defaultWorkers = func() int {
	for _, w := range workerItems {
		if w.isDefault {
			return w.workers
		}
	}
	return workerItems[0].workers
}()

// defaultWkrSel 返回默认档位在 workerItems 中的下标。
func defaultWkrSel() int {
	for i, w := range workerItems {
		if w.isDefault {
			return i
		}
	}
	return 0
}

// speedProxyItems 连接方式档位（顺序即显示顺序），默认系统代理。
var speedProxyItems = [...]struct {
	label string
	mode  netpkg.ProxyMode
}{
	{label: "直连", mode: netpkg.ProxyModeDirect},
	{label: "系统代理", mode: netpkg.ProxyModeSystem},
}

// speedScopeItems 测速源范围，对应"测国内"和"测境外"两种场景。
var speedScopeItems = [...]struct {
	label    string
	overseas bool
}{
	{label: "国内", overseas: false},
	{label: "海外", overseas: true},
}

// quickPreset 是一套一键快捷测试预设。
type quickPreset struct {
	label    string
	overseas bool
	proxy    netpkg.ProxyMode
}

var quickPresets = [...]quickPreset{
	{label: "国内直连", overseas: false, proxy: netpkg.ProxyModeDirect},
	{label: "境外代理", overseas: true, proxy: netpkg.ProxyModeSystem},
	{label: "境外直连", overseas: true, proxy: netpkg.ProxyModeDirect},
}

func (p quickPreset) scopeLabel() string {
	if p.overseas {
		return "海外"
	}
	return "国内"
}

func (p quickPreset) proxyConfig() netpkg.ProxyConfig {
	if p.proxy == netpkg.ProxyModeDirect {
		return netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}
	}
	return netpkg.ProxyConfig{Mode: netpkg.ProxyModeSystem}
}

func newSpeedSetupModel(cfg Config, w, h int) speedSetupModel {
	// 默认焦点在快捷测试块:最常用路径，伸手就是。
	// 线程列预选 8 线程；自定义测试默认走系统代理（未检测到时自动直连）。
	m := speedSetupModel{
		cfg:          cfg,
		width:        w,
		height:       h,
		focus:        focusQuick,
		wkrSel:       defaultWkrSel(),
		proxySel:     1,
		proxyPending: len(cfg.SpeedItems) > 0,
	}
	// 没有国内源时（例如自定义配置）默认切到海外，避免一进来就是空列表。
	if len(m.visibleSources()) == 0 && len(cfg.SpeedItems) > 0 {
		m.scopeSel = 1
	}
	return m
}

func (m speedSetupModel) Init() tea.Cmd {
	if len(m.cfg.SpeedItems) == 0 {
		return nil
	}
	// 用首个源的主机探测一次，仅用于界面展示；实际测速时会按所选源重新判断。
	raw := m.cfg.SpeedItems[0].URL
	return func() tea.Msg {
		config, err := netpkg.ProxyForURL(context.Background(), raw, netpkg.ProxyModeSystem)
		return proxyReadyMsg{config: config, err: err}
	}
}

func (m speedSetupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if pmsg, ok := msg.(proxyReadyMsg); ok {
		m.proxyPending = false
		m.proxyConfig = pmsg.config
		m.proxyErr = pmsg.err
		return m, nil
	}
	kmsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	nSrc := len(m.visibleSources())
	nWkr := len(workerItems)
	switch kmsg.String() {
	case "s":
		m.scopeSel = (m.scopeSel + 1) % len(speedScopeItems)
		m.srcSel = 0
	case "p":
		m.proxySel = (m.proxySel + 1) % len(speedProxyItems)
	case "up", "k":
		switch m.focus {
		case focusQuick:
			if m.quickSel > 0 {
				m.quickSel--
			}
		case focusScope:
			m.focus = focusQuick
		case focusProxy:
			m.focus = focusScope
		case focusSource:
			if m.srcSel > 0 {
				m.srcSel--
			} else {
				m.focus = focusProxy
			}
		case focusWorker:
			if m.wkrSel > 0 {
				m.wkrSel--
			} else {
				m.focus = focusProxy
			}
		}
	case "down", "j":
		switch m.focus {
		case focusQuick:
			if m.quickSel < len(quickPresets)-1 {
				m.quickSel++
			} else {
				m.focus = focusScope
			}
		case focusScope:
			m.focus = focusProxy
		case focusProxy:
			if nSrc > 0 {
				m.focus = focusSource
			} else if nWkr > 0 {
				m.focus = focusWorker
			}
		case focusSource:
			if m.srcSel < nSrc-1 {
				m.srcSel++
			}
		case focusWorker:
			if m.wkrSel < nWkr-1 {
				m.wkrSel++
			}
		}
	case "left", "h":
		switch m.focus {
		case focusScope:
			m.scopeSel = (m.scopeSel - 1 + len(speedScopeItems)) % len(speedScopeItems)
			m.srcSel = 0
		case focusProxy:
			m.proxySel = (m.proxySel - 1 + len(speedProxyItems)) % len(speedProxyItems)
		case focusSource:
			m.focus = focusWorker
		case focusWorker:
			m.focus = focusSource
		}
	case "right", "l":
		switch m.focus {
		case focusScope:
			m.scopeSel = (m.scopeSel + 1) % len(speedScopeItems)
			m.srcSel = 0
		case focusProxy:
			m.proxySel = (m.proxySel + 1) % len(speedProxyItems)
		case focusSource:
			m.focus = focusWorker
		case focusWorker:
			m.focus = focusSource
		}
	case "tab":
		m.focus = (m.focus + 1) % 5
	case "shift+tab":
		m.focus = (m.focus + 4) % 5
	case "enter":
		switch m.focus {
		case focusQuick:
			p := quickPresets[m.quickSel]
			srcs := m.sourcesFor(p.overseas)
			if len(srcs) == 0 {
				return m, nil
			}
			pick := srcs[rand.IntN(len(srcs))]
			return m, sendCmd(openSpeedMsg{
				urls:    srcs,
				start:   pick,
				workers: defaultWorkers,
				proxy:   p.proxyConfig(),
			})
		case focusScope:
			m.focus = focusProxy
		case focusProxy:
			if nSrc > 0 {
				m.focus = focusSource
			} else if nWkr > 0 {
				m.focus = focusWorker
			}
		case focusSource:
			// 源列 Enter = 确认源、切入线程列（不启动），避免错过线程选择
			if nSrc == 0 {
				return m, nil
			}
			m.focus = focusWorker
		case focusWorker:
			// 线程列 Enter = 启动
			it, ok := m.selectedSource()
			if !ok {
				return m, nil
			}
			w := workerItems[m.wkrSel].workers
			return m, sendCmd(openSpeedMsg{urls: m.visibleSources(), start: it, workers: w, proxy: m.proxyConfigValue()})
		}
	case "q", "esc":
		return m, sendCmd(returnToMenuMsg{})
	}
	return m, nil
}

// proxyMode 返回当前选择的连接方式。
func (m speedSetupModel) proxyMode() netpkg.ProxyMode {
	if m.proxySel < 0 || m.proxySel >= len(speedProxyItems) {
		return netpkg.ProxyModeDirect
	}
	return speedProxyItems[m.proxySel].mode
}

// proxyConfigValue 生成传给测速页的代理配置。
// 系统代理只传模式，由测速层按实际下载地址的主机检测（各源 NO_PROXY 可能不同）。
func (m speedSetupModel) proxyConfigValue() netpkg.ProxyConfig {
	if m.proxyMode() == netpkg.ProxyModeDirect {
		return netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}
	}
	return netpkg.ProxyConfig{Mode: netpkg.ProxyModeSystem}
}

// scopeOverseas 返回当前范围是否只看海外源。
func (m speedSetupModel) scopeOverseas() bool {
	if m.scopeSel < 0 || m.scopeSel >= len(speedScopeItems) {
		return false
	}
	return speedScopeItems[m.scopeSel].overseas
}

func (m speedSetupModel) scopeLabel() string {
	if m.scopeSel < 0 || m.scopeSel >= len(speedScopeItems) {
		return speedScopeItems[0].label
	}
	return speedScopeItems[m.scopeSel].label
}

// sourcesFor 返回指定范围（国内 / 海外）的源列表。
func (m speedSetupModel) sourcesFor(overseas bool) []SpeedSource {
	var out []SpeedSource
	for _, it := range m.cfg.SpeedItems {
		if it.Overseas == overseas {
			out = append(out, it)
		}
	}
	return out
}

// visibleSources 返回当前自定义测试范围（国内 / 海外）下的源列表，srcSel 以此为下标。
func (m speedSetupModel) visibleSources() []SpeedSource {
	return m.sourcesFor(m.scopeOverseas())
}

// selectedSource 返回当前选中的源，并在越界时回退到列表边界。
func (m speedSetupModel) selectedSource() (SpeedSource, bool) {
	srcs := m.visibleSources()
	if len(srcs) == 0 {
		return SpeedSource{}, false
	}
	idx := m.srcSel
	if idx < 0 {
		idx = 0
	}
	if idx >= len(srcs) {
		idx = len(srcs) - 1
	}
	return srcs[idx], true
}

func (m speedSetupModel) View() string {
	return m.viewLayout()
}

// 区标题:聚焦时用强调色 + ▶，未聚焦时用暗色。
func sectionLabel(title string, focused bool) string {
	mark := "  "
	if focused {
		mark = "▶ "
	}
	style := dimStyle
	if focused {
		style = accStyle
	}
	return style.Render(mark + title)
}

// renderRow 渲染一列里的一行:
//
//	focused && selected  → ▶ + 反白高亮
//	focused && other     → 普通行
//	unfocused && selected → ● 钉选标记（橙色），表明"这是离开此列时遗留下来的选中项"
//	unfocused && other   → 普通行
func (m speedSetupModel) renderRow(idx, sel int, label string, focused bool) string {
	if focused {
		if idx == sel {
			return "  " + selStyle.Render(cursorMark+" "+label)
		}
		return "  " + itemStyle.Render(cursorBlank()+" "+label)
	}
	if idx == sel {
		return "  " + accStyle.Render("●") + " " + itemStyle.Render(label)
	}
	return "  " + itemStyle.Render(cursorBlank()+" "+label)
}

// 顶部快捷测试区：三套预设，↑↓ 选择，Enter 直接开跑。
func (m speedSetupModel) renderQuickBlock(focused bool) []string {
	lines := []string{sectionLabel(fmt.Sprintf("⚡ 快捷测试 (%d 线程 · 随机源)", defaultWorkers), focused)}
	for i, p := range quickPresets {
		lines = append(lines, m.renderRow(i, m.quickSel, p.label, focused))
	}
	return lines
}

// 测速范围一行：国内 / 海外，聚焦时用 ←→ 切换，未聚焦时可用 s 快捷切换。
func (m speedSetupModel) renderScopeBar(focused bool) string {
	var b strings.Builder
	b.WriteString(sectionLabel("自定义 · 范围", focused))
	b.WriteString(": ")
	for i, item := range speedScopeItems {
		if i > 0 {
			b.WriteString("  ")
		}
		label := " " + item.label + " "
		if i == m.scopeSel {
			b.WriteString(selStyle.Render(label))
		} else {
			b.WriteString(itemStyle.Render(label))
		}
	}
	if focused {
		b.WriteString(dimStyle.Render("   ←→ 切换"))
	} else {
		b.WriteString(dimStyle.Render("   s 切换"))
	}
	return padLineTo(truncateLine(b.String(), m.width), m.width)
}

// 连接方式一行：直连 / 系统代理，聚焦时用 ←→ 切换，未聚焦时可用 p 快捷切换。
// 检测结果只作提示，实际测速会按所选源重新判断（不同主机可能命中不同的 NO_PROXY 规则）。
func (m speedSetupModel) renderProxyBar(focused bool) string {
	var b strings.Builder
	b.WriteString(sectionLabel("自定义 · 连接方式", focused))
	b.WriteString(": ")
	for i, item := range speedProxyItems {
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
		b.WriteString(dimStyle.Render("  (检测失败，将直连)"))
	case m.proxyConfig.URL == "":
		b.WriteString(dimStyle.Render("  (未检测到，将直连)"))
	case m.width < 64:
		// 窄屏放不下完整地址，保留"已检测到"提示即可；实际地址可在测速页看到。
		b.WriteString(dimStyle.Render("  (已检测到)"))
	default:
		b.WriteString(dimStyle.Render("  (" + netpkg.ProxyDisplay(m.proxyConfig) + ")"))
	}
	if focused {
		b.WriteString(dimStyle.Render("   ←→ 切换"))
	} else {
		b.WriteString(dimStyle.Render("   p 切换"))
	}
	return padLineTo(truncateLine(b.String(), m.width), m.width)
}

func (m speedSetupModel) renderSrcBlock(focused, wide bool, maxRows int) []string {
	srcs := m.visibleSources()
	sel := m.srcSel
	if sel >= len(srcs) {
		sel = len(srcs) - 1
	}
	if sel < 0 {
		sel = 0
	}

	// 源列表可能比屏幕高，按选中项滚动窗口；标题里显示当前序号。
	// 极窄高度下省掉分隔线，优先保证至少能看到一行源。
	showDivider := !wide && maxRows >= 3
	rows := maxRows - 1 // 区标题
	if showDivider {
		rows--
	}
	if rows < 1 {
		rows = 1
	}
	n := len(srcs)
	first := 0
	if n > rows {
		first = sel - rows/2
		if first < 0 {
			first = 0
		}
		if first+rows > n {
			first = n - rows
		}
	}
	title := "测速源 · " + m.scopeLabel()
	if n > rows {
		title = fmt.Sprintf("测速源 · %s (%d/%d)", m.scopeLabel(), sel+1, n)
	}

	var lines []string
	lines = append(lines, truncateLine(sectionLabel(title, focused), m.width))
	if showDivider {
		lines = append(lines, "  "+dimStyle.Render(strings.Repeat("─", m.width-4)))
	}
	if n == 0 {
		lines = append(lines, "  "+dimStyle.Render("（该范围无测速源）"))
	}
	for i := first; i < n && i < first+rows; i++ {
		lines = append(lines, m.renderRow(i, sel, srcs[i].Name, focused))
	}
	return lines
}

func (m speedSetupModel) renderWkrBlock(focused bool) []string {
	var lines []string
	lines = append(lines, sectionLabel("并发线程", focused))
	for i, w := range workerItems {
		lines = append(lines, m.renderRow(i, m.wkrSel, w.label, focused))
	}
	return lines
}

// 状态行:始终告诉用户"当前会跑什么"，消除"我有没有选中?"的疑惑。
func (m speedSetupModel) renderStatusLine() string {
	if m.focus == focusQuick {
		p := quickPresets[m.quickSel]
		if len(m.sourcesFor(p.overseas)) == 0 {
			return dimStyle.Render("  （该预设无测速源，无法启动）")
		}
		line := "  " + accStyle.Render("即将使用: ") +
			hlStyle.Render("快捷测试") + "  ·  " +
			hlStyle.Render(p.label) + "  ·  " +
			hlStyle.Render(fmt.Sprintf("%d 线程 · 随机%s源", defaultWorkers, p.scopeLabel()))
		return truncateLine(line, m.width)
	}
	src, ok := m.selectedSource()
	if !ok {
		return dimStyle.Render("  （该范围无测速源，无法启动）")
	}
	wkrLabel := workerItems[m.wkrSel].label
	conn := speedProxyItems[m.proxySel].label
	line := "  " + accStyle.Render("即将使用: ") +
		hlStyle.Render(src.Name) + "  ·  " +
		hlStyle.Render(wkrLabel) + "  ·  " +
		hlStyle.Render(conn)
	return truncateLine(line, m.width)
}

func (m speedSetupModel) viewLayout() string {
	var b strings.Builder
	b.WriteString(header("下载测速", "", m.width))
	b.WriteString("\n")

	quickFocus := m.focus == focusQuick
	scopeFocus := m.focus == focusScope
	proxyFocus := m.focus == focusProxy
	srcFocus := m.focus == focusSource
	wkrFocus := m.focus == focusWorker

	// 顶部快捷测试块 + 范围 + 连接方式 + 分隔
	for _, line := range m.renderQuickBlock(quickFocus) {
		b.WriteString(line)
		b.WriteString("\n")
	}
	b.WriteString(m.renderScopeBar(scopeFocus))
	b.WriteString("\n")
	b.WriteString(m.renderProxyBar(proxyFocus))
	b.WriteString("\n")
	b.WriteString("  " + dimStyle.Render(strings.Repeat("─", m.width-4)))
	b.WriteString("\n\n")

	// 宽屏左右双栏；窄屏上下两区。
	wide := m.width >= 64

	wkrBlock := m.renderWkrBlock(wkrFocus)
	// 固定行：标题 2 + 快捷块 4 + 范围 1 + 连接方式 1 + 分隔线 1 + 空行 1，
	// 底部：空行 1 + 状态行 1 + footer 1。
	contentRows := m.height - 13
	if contentRows < 4 {
		contentRows = 4
	}
	maxSrcRows := contentRows
	if !wide {
		// 窄屏源区在上、线程区在下，还要留一行间隔。
		maxSrcRows = contentRows - len(wkrBlock) - 1
		if maxSrcRows < 2 {
			maxSrcRows = 2
		}
	}
	srcBlock := m.renderSrcBlock(srcFocus, wide, maxSrcRows)

	if wide {
		leftW := 0
		for _, l := range srcBlock {
			if w := lipgloss.Width(l); w > leftW {
				leftW = w
			}
		}
		leftW += 2
		rightW := m.width - leftW - 2
		if rightW < 24 {
			rightW = 24
		}
		maxLines := len(srcBlock)
		if len(wkrBlock) > maxLines {
			maxLines = len(wkrBlock)
		}
		for len(srcBlock) < maxLines {
			srcBlock = append(srcBlock, "")
		}
		for len(wkrBlock) < maxLines {
			wkrBlock = append(wkrBlock, "")
		}
		for i := 0; i < maxLines; i++ {
			b.WriteString(padLineTo(srcBlock[i], leftW))
			b.WriteString("  ")
			b.WriteString(padLineTo(wkrBlock[i], rightW))
			b.WriteString("\n")
		}
	} else {
		for _, l := range srcBlock {
			b.WriteString(l)
			b.WriteString("\n")
		}
		b.WriteString("\n")
		for _, l := range wkrBlock {
			b.WriteString(l)
			b.WriteString("\n")
		}
	}

	// 底部状态行 + footer
	b.WriteString("\n")
	b.WriteString(m.renderStatusLine())
	b.WriteString("\n")
	b.WriteString(footer(" ↑↓ 移动   ←→ 切换   Tab 切区   s/p 开关   Enter 开始/下一步   q 返回", m.width))
	return b.String()
}
