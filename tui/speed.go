package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbletea"
	netpkg "github.com/magma/netmon/net"
)

type speedModel struct {
	urls    []SpeedSource // 全部候选源
	cur     SpeedSource   // 当前正在下载的源
	workers int
	proxy   netpkg.ProxyConfig
	width   int
	height  int

	ctx    context.Context
	cancel context.CancelFunc
	ch     chan netpkg.Progress

	progress   netpkg.Progress
	proxyLabel string
	recentInst float64
	recentAvg  float64
	started    bool
	finished   bool

	tried    []string // 已尝试过的 URL
	switched string   // 切源提示，如"原* → 星*铁道"
}

func newSpeedModel(urls []SpeedSource, start SpeedSource, workers int, proxy netpkg.ProxyConfig, w, h int) speedModel {
	if workers < 1 {
		workers = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	label := "直连"
	if proxy.Mode == netpkg.ProxyModeSystem {
		label = "系统代理 (检测中...)"
	}
	m := speedModel{
		urls:       urls,
		cur:        start,
		workers:    workers,
		proxy:      proxy,
		width:      w,
		height:     h,
		ctx:        ctx,
		cancel:     cancel,
		ch:         make(chan netpkg.Progress, 8),
		proxyLabel: label,
		tried:      []string{start.URL},
	}
	return m
}

func (m speedModel) Init() tea.Cmd {
	go netpkg.Speedtest(m.ctx, m.cur.Target, 200, m.workers, m.proxy, m.ch)
	return tea.Batch(waitForSpeed(m.ch), speedTickCmd())
}

type speedProgressMsg struct {
	p netpkg.Progress
}

type speedTickMsg struct{}

// speedTickCmd 在连接阶段每 200ms 刷新一次界面，让"连接耗时"持续跳动。
func speedTickCmd() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return speedTickMsg{} })
}

func waitForSpeed(ch chan netpkg.Progress) tea.Cmd {
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return speedFinishedMsg{}
		}
		return speedProgressMsg{p: p}
	}
}

type speedFinishedMsg struct{}

func (m speedModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case speedProgressMsg:
		m.started = true
		m.progress = msg.p
		if msg.p.Proxy != "" {
			m.proxyLabel = msg.p.Proxy
		}
		sampleDur := msg.p.LastSampleDur().Seconds()
		if sampleDur > 0.05 {
			m.recentInst = float64(msg.p.SampleBytes) / sampleDur
		}
		elapsed := msg.p.Elapsed().Seconds()
		if elapsed > 0.05 {
			m.recentAvg = float64(msg.p.Current) / elapsed
		} else {
			m.recentAvg = m.recentInst
		}
		if msg.p.Done {
			// 用户取消：ctx.Err 非 nil 表示是我们 cancel 的
			if m.ctx.Err() != nil {
				m.finished = true
				return m, nil
			}
			// 失败且还有未试过的源 → 自动切换
			if msg.p.Err != nil {
				if next, ok := m.nextUntried(); ok {
					m.switched = fmt.Sprintf("%s 连接失败，自动切换到 %s", m.cur.Name, next.Name)
					m.tried = append(m.tried, next.URL)
					m.cur = next
					// 重置进度/速度/启动新下载
					m.progress = netpkg.Progress{}
					m.recentInst = 0
					m.recentAvg = 0
					m.started = false
					// 旧 ch 已被 Speedtest close，建新的
					m.ch = make(chan netpkg.Progress, 8)
					go netpkg.Speedtest(m.ctx, m.cur.Target, 200, m.workers, m.proxy, m.ch)
					return m, tea.Batch(waitForSpeed(m.ch), speedTickCmd())
				}
				// 所有源都失败
				m.finished = true
				return m, nil
			}
			// 成功
			m.finished = true
			return m, nil
		}
		return m, waitForSpeed(m.ch)

	case speedTickMsg:
		// 已经开始下载或已结束就不再刷新连接耗时。
		if m.finished || !m.progress.DownloadStart.IsZero() {
			return m, nil
		}
		return m, speedTickCmd()

	case speedFinishedMsg:
		m.finished = true
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc":
			if !m.finished {
				m.cancel()
			}
			return m, sendCmd(returnToMenuMsg{})
		}
		if m.finished {
			return m, sendCmd(returnToMenuMsg{})
		}
	}
	return m, nil
}

// nextUntried 找下一个未尝试过的源
func (m speedModel) nextUntried() (SpeedSource, bool) {
	for _, it := range m.urls {
		tried := false
		for _, t := range m.tried {
			if t == it.URL {
				tried = true
				break
			}
		}
		if !tried {
			return it, true
		}
	}
	return SpeedSource{}, false
}

func (m speedModel) View() string {
	var content []string
	content = append(content, dimStyle.Render(" 当前源 :"))
	content = append(content, "   "+m.cur.Name)
	content = append(content, dimStyle.Render(" URL:"))
	shownURL := m.cur.URL
	if m.progress.Resolved != "" {
		shownURL = m.progress.Resolved
	}
	content = append(content, "   "+truncateLine(shownURL, m.width-4))
	// 模式行
	modeStr := fmt.Sprintf(" 模式    : %d 线程", m.workers)
	if m.progress.Workers > 0 && m.progress.Workers != m.workers {
		modeStr = fmt.Sprintf(" 模式    : %d 线程 (已降级为 %d 线程)", m.workers, m.progress.Workers)
	}
	content = append(content, modeStr)
	content = append(content, " 连接    : "+m.proxyLabel)
	content = append(content, fmt.Sprintf(" 连接耗时: %.1f s", m.progress.ConnectTime().Seconds()))
	if m.switched != "" {
		content = append(content, accStyle.Render(" 切源    : "+m.switched))
	}
	content = append(content, "")

	total := m.progress.Total
	cur := m.progress.Current
	pct := 0.0
	if total > 0 {
		pct = float64(cur) / float64(total) * 100
	}
	sp := "未知"
	if total > 0 {
		sp = netpkg.FmtBytes(float64(total))
	}
	content = append(content, fmt.Sprintf(" 总大小  : %s", sp))
	content = append(content, "")

	barW := m.width - 8
	if barW > 54 {
		barW = 54
	}
	if barW < 10 {
		barW = 10
	}
	ratio := 0.0
	if total > 0 {
		ratio = float64(cur) / float64(total)
	}
	filled := int(ratio * float64(barW))
	if filled > barW {
		filled = barW
	}
	if filled < 0 {
		filled = 0
	}
	bar := strings.Repeat("█", filled) + strings.Repeat("░", barW-filled)
	pctTxt := "--"
	if total > 0 {
		pctTxt = fmt.Sprintf("%5.1f%%", pct)
	}
	content = append(content, " "+barStyle.Render("["+bar+"]")+" "+pctTxt)
	content = append(content, "")

	curStr := netpkg.FmtBytes(float64(cur))
	if total > 0 {
		curStr = fmt.Sprintf("%s   (%.1f%%)", curStr, pct)
	}
	content = append(content, fmt.Sprintf(" 已下载  : %s", curStr))
	content = append(content, "")

	content = append(content, " 实时速度: "+hlStyle.Render(fmt.Sprintf("%12s", netpkg.FmtSpeed(m.recentInst))))
	content = append(content, fmt.Sprintf(" 平均速度: %12s", netpkg.FmtSpeed(m.recentAvg)))
	content = append(content, fmt.Sprintf(" 下载时间: %s", netpkg.FmtTime(m.progress.Elapsed().Seconds())))

	if m.finished {
		if m.progress.Err != nil && m.recentInst == 0 {
			content = append(content, errStyle.Render(fmt.Sprintf(" 状态    : 全部源失败 — %v", m.progress.Err)))
		} else if m.progress.Err != nil {
			content = append(content, errStyle.Render(fmt.Sprintf(" 状态    : 失败 — %v", m.progress.Err)))
		} else {
			content = append(content, okStyle.Render(" 状态    : 下载完成 ✓"))
		}
	} else if m.progress.DownloadStart.IsZero() {
		content = append(content, dimStyle.Render(" 状态    : 正在建立连接..."))
	} else if m.recentInst > 0 && total > 0 && cur < total {
		eta := float64(total-cur) / m.recentInst
		content = append(content, okStyle.Render(fmt.Sprintf(" 预计剩余: %s", netpkg.FmtTime(eta))))
	} else {
		content = append(content, dimStyle.Render(" 预计剩余: 计算中..."))
	}
	content = append(content, "")

	var footerText string
	if m.finished {
		footerText = " 下载完成，按任意键返回 "
	} else {
		footerText = " q 停止下载并返回 "
	}
	return renderScreen(header("下载测速 — "+m.cur.Name, "", m.width), footerText, content, m.width, m.height)
}
