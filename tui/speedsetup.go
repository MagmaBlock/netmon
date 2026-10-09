package tui

import (
	"fmt"
	"math/rand/v2"
	"strings"

	"github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// speedSetupModel 是"下载测速"的配置屏。三区:
//   顶部快捷测试条（focus 0）；下方左源列（focus 1）；下方右线程列（focus 2）。
//
// 导航:
//   ↑↓    垂直：快捷条 ↔ 列区；列内移动
//   ← → Tab  横向循环三区
//   Enter 快捷条 → 直接跑；源列 → 确认源、跳到线程列（不启动）；
//         线程列 → 用 [源列 sel · 线程列 sel] 启动
//
// 视觉:
//   聚焦列里的选中项 = ▶ + 反白高亮；未聚焦列的选中项 = ●（橙色钉选标记）。
//   底部状态行始终显示"即将使用：X · Y"，让用户随时知道会跑什么。
type speedSetupModel struct {
	cfg    Config
	srcSel int
	wkrSel int
	focus  int // 0 = 快捷条, 1 = 源列, 2 = 线程列
	width  int
	height int
}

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

func newSpeedSetupModel(cfg Config, w, h int) speedSetupModel {
	// 默认焦点在快捷测试条:最常用路径，伸手就是。
	// 线程列预选 8 线程，而不是单线程。
	return speedSetupModel{cfg: cfg, width: w, height: h, focus: 0, wkrSel: defaultWkrSel()}
}

func (m speedSetupModel) Init() tea.Cmd { return nil }

func (m speedSetupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	kmsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	nSrc := len(m.cfg.SpeedItems)
	nWkr := len(workerItems)
	switch kmsg.String() {
	case "up", "k":
		switch m.focus {
		case 1:
			if m.srcSel > 0 {
				m.srcSel--
			} else {
				m.focus = 0 // 顶部 → 快捷条
			}
		case 2:
			if m.wkrSel > 0 {
				m.wkrSel--
			} else {
				m.focus = 0 // 顶部 → 快捷条
			}
		}
	case "down", "j":
		switch m.focus {
		case 0:
			if nSrc > 0 {
				m.focus = 1 // 快捷条 ↓ → 源列
			} else if nWkr > 0 {
				m.focus = 2
			}
		case 1:
			if m.srcSel < nSrc-1 {
				m.srcSel++
			}
		case 2:
			if m.wkrSel < nWkr-1 {
				m.wkrSel++
			}
		}
	case "left", "h":
		m.focus = (m.focus + 2) % 3
	case "right", "l":
		m.focus = (m.focus + 1) % 3
	case "tab":
		m.focus = (m.focus + 1) % 3
	case "shift+tab":
		m.focus = (m.focus + 2) % 3
	case "enter":
		switch m.focus {
		case 0:
			items := m.cfg.SpeedItems
			if len(items) == 0 {
				return m, nil
			}
			pick := items[rand.IntN(len(items))]
			return m, sendCmd(openSpeedMsg{
				urls:    m.cfg.SpeedItems,
				start:   pick,
				workers: defaultWorkers,
			})
		case 1:
			// 源列 Enter = 确认源、切入线程列（不启动），避免错过线程选择
			if nSrc == 0 {
				return m, nil
			}
			m.focus = 2
		case 2:
			// 线程列 Enter = 启动
			if nSrc == 0 {
				return m, nil
			}
			it := m.cfg.SpeedItems[m.srcSel]
			w := workerItems[m.wkrSel].workers
			return m, sendCmd(openSpeedMsg{urls: m.cfg.SpeedItems, start: it, workers: w})
		}
	case "q", "esc":
		return m, sendCmd(returnToMenuMsg{})
	}
	return m, nil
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
//   focused && selected  → ▶ + 反白高亮
//   focused && other     → 普通行
//   unfocused && selected → ● 钉选标记（橙色），表明"这是离开此列时遗留下来的选中项"
//   unfocused && other   → 普通行
func (m speedSetupModel) renderRow(idx, sel int, label string, focused bool) string {
	if focused {
		if idx == sel {
			return "  " + selStyle.Render(cursorMark + " " + label)
		}
		return "  " + itemStyle.Render(cursorBlank() + " " + label)
	}
	if idx == sel {
		return "  " + accStyle.Render("●") + " " + itemStyle.Render(label)
	}
	return "  " + itemStyle.Render(cursorBlank() + " " + label)
}

// 顶部快捷测试条
func (m speedSetupModel) renderQuickBar(focused bool) string {
	label := fmt.Sprintf("⚡ 快捷测试  (%d 线程 · 随机源 · 失败自动切源)", defaultWorkers)
	var body string
	if focused {
		body = accStyle.Render("▶ ") + selStyle.Render(" " + label)
	} else {
		body = dimStyle.Render("  ") + itemStyle.Render(" " + label)
	}
	return padLineTo(body, m.width)
}

func (m speedSetupModel) renderSrcBlock(focused, wide bool) []string {
	var lines []string
	lines = append(lines, sectionLabel("测速源", focused))
	if !wide {
		lines = append(lines, "  "+dimStyle.Render(strings.Repeat("─", m.width-4)))
	}
	if len(m.cfg.SpeedItems) == 0 {
		lines = append(lines, "  "+dimStyle.Render("（无测速源）"))
	}
	for i, it := range m.cfg.SpeedItems {
		lines = append(lines, m.renderRow(i, m.srcSel, it.Name, focused))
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
	if len(m.cfg.SpeedItems) == 0 {
		return dimStyle.Render("  （无测速源，无法启动）")
	}
	srcName := m.cfg.SpeedItems[m.srcSel].Name
	wkrLabel := workerItems[m.wkrSel].label
	return "  " + accStyle.Render("即将使用: ") +
		hlStyle.Render(srcName) + "  ·  " +
		hlStyle.Render(wkrLabel) +
		"   " + dimStyle.Render("Enter 开始测速")
}

func (m speedSetupModel) viewLayout() string {
	var b strings.Builder
	b.WriteString(header("下载测速", "", m.width))
	b.WriteString("\n")

	quickFocus := m.focus == 0
	srcFocus := m.focus == 1
	wkrFocus := m.focus == 2

	// 顶部快捷测试条 + 分隔
	b.WriteString(m.renderQuickBar(quickFocus))
	b.WriteString("\n")
	b.WriteString("  " + dimStyle.Render(strings.Repeat("─", m.width-4)))
	b.WriteString("\n\n")

	// 宽屏左右双栏；窄屏上下两区。
	wide := m.width >= 64

	srcBlock := m.renderSrcBlock(srcFocus, wide)
	wkrBlock := m.renderWkrBlock(wkrFocus)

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
	b.WriteString(footer(" ↑↓ 选择   ← → / Tab 切换区   Enter 下一步/开始   q 返回", m.width))
	return b.String()
}