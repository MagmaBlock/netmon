package tui

import (
	"strings"

	"github.com/charmbracelet/bubbletea"
)

// speedModeModel 选择测速并发度（1/4/8/16 线程）
type speedModeModel struct {
	urls  []SpeedSource
	start SpeedSource
	items []speedModeItem
	sel   int
	width  int
	height int
}

type speedModeItem struct {
	label  string
	workers int
}

func newSpeedModeModel(urls []SpeedSource, start SpeedSource, w, h int) speedModeModel {
	return speedModeModel{
		urls:  urls,
		start: start,
		items: []speedModeItem{
			{"1 单线程 (传统测速)", 1},
			{"4 线程并发", 4},
			{"8 线程并发", 8},
			{"16 线程并发", 16},
		},
		width:  w,
		height: h,
	}
}

func (m speedModeModel) Init() tea.Cmd { return nil }

func (m speedModeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		n := len(m.items)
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
				it := m.items[m.sel]
				return m, sendCmd(openSpeedMsg{urls: m.urls, start: m.start, workers: it.workers})
			}
		case "q", "esc":
			return m, sendCmd(openSpeedSelectMsg{})
		}
	}
	return m, nil
}

func (m speedModeModel) View() string {
	var b strings.Builder
	b.WriteString(header("下载测速 — 选择并发度 — "+m.start.Name, "", m.width))
	b.WriteString("\n")
	top := 3
	avail := m.height - top - 1
	items := m.items
	n := len(items)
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
		label := cursorMark + " " + items[i].label
		if i == m.sel {
			label = padTo(label, m.width-4)
			b.WriteString("  ")
			b.WriteString(selStyle.Render(label))
		} else {
			b.WriteString("  ")
			b.WriteString(itemStyle.Render("  " + items[i].label))
		}
		b.WriteString("\n")
	}
	for i := top + min(n, avail); i < m.height-1; i++ {
		b.WriteString("\n")
	}
	b.WriteString(footer(" ↑↓/j k 选择   Enter 开始   q 返回", m.width))
	return b.String()
}