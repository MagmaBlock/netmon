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
	runID  uint64

	// speedtestFn 仅用于测试注入；为 nil 时使用 netpkg.Speedtest。
	// 注入实现必须与 netpkg.Speedtest 保持同一契约：返回前 close(ch)，
	// 否则 stopRun 的排空协程和 waitForSpeed 会一直挂住。
	speedtestFn func(context.Context, netpkg.Target, int, int, netpkg.ProxyConfig, chan<- netpkg.Progress)

	progress   netpkg.Progress
	proxyLabel string
	recentInst float64
	recentAvg  float64
	started    bool
	finished   bool

	tried    []string // 已尝试过的 URL
	switched string   // 切源提示，如"原* → 星*铁道"
}

func initialProxyLabel(proxy netpkg.ProxyConfig) string {
	if proxy.Mode == netpkg.ProxyModeSystem {
		return "系统代理 (检测中...)"
	}
	return "直连"
}

func newSpeedModel(urls []SpeedSource, start SpeedSource, workers int, proxy netpkg.ProxyConfig, w, h int) speedModel {
	if workers < 1 {
		workers = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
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
		runID:      1,
		proxyLabel: initialProxyLabel(proxy),
		tried:      []string{start.URL},
	}
	return m
}

func (m speedModel) Init() tea.Cmd {
	go m.runDownload(m.ctx, m.cur, m.ch)
	return tea.Batch(waitForSpeed(m.ch, m.runID), speedTickCmd(m.runID))
}

func (m speedModel) runDownload(ctx context.Context, src SpeedSource, ch chan<- netpkg.Progress) {
	fn := m.speedtestFn
	if fn == nil {
		fn = netpkg.Speedtest
	}
	fn(ctx, src.Target, 200, m.workers, m.proxy, ch)
}

// stopRun 取消当前测试并排空旧 channel，避免旧测试阻塞在发送进度上。
func (m *speedModel) stopRun() {
	if m.cancel != nil {
		m.cancel()
	}
	if m.ch != nil {
		oldCh := m.ch
		go func() {
			for range oldCh {
			}
		}()
	}
}

// launch 取消旧测试并在 src 上启动一轮新的测试。
func (m *speedModel) launch(src SpeedSource, resetTried bool) tea.Cmd {
	m.stopRun()
	m.cur = src
	m.runID++
	m.ctx, m.cancel = context.WithCancel(context.Background())
	m.ch = make(chan netpkg.Progress, 8)
	m.progress = netpkg.Progress{}
	m.proxyLabel = initialProxyLabel(m.proxy)
	m.recentInst = 0
	m.recentAvg = 0
	m.started = false
	m.finished = false
	if resetTried {
		m.tried = []string{src.URL}
	} else {
		// 手动切换与自动转移共用同一份“本轮已尝试”记录，
		// 避免新源失败后自动转移又回头重试刚失败的节点。
		m.markTried(src.URL)
	}
	go m.runDownload(m.ctx, m.cur, m.ch)
	return tea.Batch(waitForSpeed(m.ch, m.runID), speedTickCmd(m.runID))
}

// markTried 把 URL 记入本轮已尝试列表（去重）。
func (m *speedModel) markTried(url string) {
	for _, it := range m.tried {
		if it == url {
			return
		}
	}
	m.tried = append(m.tried, url)
}

type speedProgressMsg struct {
	run uint64
	p   netpkg.Progress
}

type speedTickMsg struct {
	run uint64
}

// speedTickCmd 在连接阶段每 200ms 刷新一次界面，让"连接耗时"持续跳动。
func speedTickCmd(run uint64) tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return speedTickMsg{run: run} })
}

func waitForSpeed(ch chan netpkg.Progress, run uint64) tea.Cmd {
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return speedFinishedMsg{run: run}
		}
		return speedProgressMsg{run: run, p: p}
	}
}

type speedFinishedMsg struct {
	run uint64
}

func (m speedModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case speedProgressMsg:
		if msg.run != m.runID {
			return m, nil
		}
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
					prev := m.cur
					m.switched = fmt.Sprintf("%s 连接失败，自动切换到 %s", prev.Name, next.Name)
					return m, m.launch(next, false)
				}
				// 所有源都失败
				m.finished = true
				return m, nil
			}
			// 成功
			m.finished = true
			m.switched = ""
			return m, nil
		}
		return m, waitForSpeed(m.ch, m.runID)

	case speedTickMsg:
		if msg.run != m.runID {
			return m, nil
		}
		// 已经开始下载或已结束就不再刷新连接耗时。
		if m.finished || !m.progress.DownloadStart.IsZero() {
			return m, nil
		}
		return m, speedTickCmd(m.runID)

	case speedFinishedMsg:
		if msg.run != m.runID {
			return m, nil
		}
		m.finished = true
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc":
			m.stopRun()
			return m, sendCmd(returnToMenuMsg{})
		case "left", "h", "up", "k":
			return m.switchNode(-1)
		case "right", "l", "down", "j":
			return m.switchNode(1)
		case "r":
			m.switched = ""
			return m, m.launch(m.cur, true)
		}
	}
	return m, nil
}

// switchTarget 返回同组内相对当前源偏移 delta 的节点，列表首尾循环。
func (m speedModel) switchTarget(delta int) (SpeedSource, bool) {
	n := len(m.urls)
	if n <= 1 {
		return SpeedSource{}, false
	}
	idx := m.indexOf(m.cur)
	if idx < 0 {
		if delta > 0 {
			return m.urls[0], true
		}
		return m.urls[n-1], true
	}
	next := (idx + delta%n + n) % n
	if next == idx {
		return SpeedSource{}, false
	}
	return m.urls[next], true
}

func (m *speedModel) switchNode(delta int) (tea.Model, tea.Cmd) {
	next, ok := m.switchTarget(delta)
	if !ok {
		return *m, nil
	}
	prev := m.cur
	m.switched = fmt.Sprintf("%s → %s（手动切换）", prev.Name, next.Name)
	cmd := m.launch(next, false)
	return *m, cmd
}

// indexOf 返回 src 在源列表中的下标；以 URL + 名称识别，
// 这样同 URL 不同名称的镜像源也不会互相覆盖。未找到返回 -1。
func (m speedModel) indexOf(src SpeedSource) int {
	for i, it := range m.urls {
		if it.URL == src.URL && it.Name == src.Name {
			return i
		}
	}
	return -1
}

func (m speedModel) sourcePosition() (int, int) {
	total := len(m.urls)
	idx := m.indexOf(m.cur)
	return idx, total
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
	srcTitle := " 当前源 :"
	if idx, total := m.sourcePosition(); idx >= 0 {
		srcTitle = fmt.Sprintf(" 当前源 (%d/%d) :", idx+1, total)
	}
	content = append(content, dimStyle.Render(srcTitle))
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

	switchHint := ""
	if len(m.urls) > 1 {
		switchHint = "←→ 切换节点   "
	}
	var footerText string
	if m.finished {
		footerText = " " + switchHint + "r 重新测速   q 返回 "
	} else {
		footerText = " " + switchHint + "r 重新测速   q 停止并返回 "
	}
	return renderScreen(header("下载测速 — "+m.cur.Name, "", m.width), footerText, content, m.width, m.height)
}
