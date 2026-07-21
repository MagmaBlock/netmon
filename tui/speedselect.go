package tui

import (
	"math/rand"
	"strings"

	"github.com/charmbracelet/bubbletea"
)

type speedSelectModel struct {
	cfg    Config
	sel    int
	width  int
	height int
}

func newSpeedSelectModel(cfg Config, w, h int) speedSelectModel {
	return speedSelectModel{cfg: cfg, width: w, height: h}
}

func (m speedSelectModel) Init() tea.Cmd { return nil }

func (m speedSelectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		// 第 0 项是"快捷测试"，其后是各源
		n := 1 + len(m.cfg.SpeedItems)
		switch msg.String() {
		case "up", "k":
			if n > 0 {
				m.sel = (m.sel - 1 + n) % n
			}
		case "down", "j":
			if n > 0 {
				m.sel = (m.sel + 1) % n
			}
		case "enter":
			if n > 0 {
				if m.sel == 0 {
					// 快捷测试：8 线程 + 随机源
					items := m.cfg.SpeedItems
					if len(items) == 0 {
						return m, nil
					}
					pick := items[rand.Intn(len(items))]
					return m, sendCmd(openSpeedMsg{
						urls:    m.cfg.SpeedItems,
						start:   pick,
						workers: 8,
					})
				}
				it := m.cfg.SpeedItems[m.sel-1]
				return m, sendCmd(openSpeedModeMsg{urls: m.cfg.SpeedItems, start: it})
			}
		case "q", "esc":
			return m, sendCmd(returnToMenuMsg{})
		}
	}
	return m, nil
}

func (m speedSelectModel) View() string {
	var b strings.Builder
	b.WriteString(header("下载测速", "", m.width))
	b.WriteString("\n")
	top := 3
	avail := m.height - top - 1
	items := m.cfg.SpeedItems
	n := 1 + len(items)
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
	renderRow := func(idx int, label string) {
		if idx == m.sel {
			label = padTo(cursorMark+" " + label, m.width-4)
			b.WriteString("  ")
			b.WriteString(selStyle.Render(label))
		} else {
			b.WriteString("  ")
			b.WriteString(itemStyle.Render(cursorBlank() + " " + label))
		}
		b.WriteString("\n")
	}
	if first == 0 {
		renderRow(0, "⚡ 快捷测试  (8 线程 · 随机源 · 失败自动切源)")
	}
	for i := 1; i < n && i < first+avail; i++ {
		if i < first {
			continue
		}
		if i == 1 && first <= 1 {
			b.WriteString("  " + dimStyle.Render(strings.Repeat("─", m.width-6)) + "\n")
		} else if i == 1 {
			b.WriteString("  " + dimStyle.Render("⋯") + "\n")
		}
		renderRow(i, items[i-1].Name)
	}
	for i := top + min(n, avail); i < m.height-1; i++ {
		b.WriteString("\n")
	}
	b.WriteString(footer(" ↑↓/j k 选择   Enter 开始   q 返回", m.width))
	return b.String()
}