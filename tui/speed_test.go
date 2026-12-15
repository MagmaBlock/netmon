package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	netpkg "github.com/magma/netmon/net"
)

type speedStubCall struct {
	url string
	ctx context.Context
}

func newSpeedStub() (chan speedStubCall, func(context.Context, netpkg.Target, int, int, netpkg.ProxyConfig, chan<- netpkg.Progress)) {
	calls := make(chan speedStubCall, 16)
	fn := func(ctx context.Context, target netpkg.Target, tickMs, workers int, proxy netpkg.ProxyConfig, ch chan<- netpkg.Progress) {
		calls <- speedStubCall{url: target.URL, ctx: ctx}
		<-ctx.Done()
		close(ch)
	}
	return calls, fn
}

func newStubSpeedModel(t *testing.T) (speedModel, chan speedStubCall) {
	t.Helper()
	urls := []SpeedSource{
		{Name: "源A", Target: netpkg.Target{URL: "https://a.example/file"}},
		{Name: "源B", Target: netpkg.Target{URL: "https://b.example/file"}},
		{Name: "源C", Target: netpkg.Target{URL: "https://c.example/file"}},
	}
	calls, fn := newSpeedStub()
	m := newSpeedModel(urls, urls[1], 4, netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}, 80, 24)
	m.speedtestFn = fn
	return m, calls
}

func recvSpeedCall(t *testing.T, calls <-chan speedStubCall) speedStubCall {
	t.Helper()
	select {
	case c := <-calls:
		return c
	case <-time.After(2 * time.Second):
		t.Fatal("等待测速启动超时")
		return speedStubCall{}
	}
}

func TestSpeedSwitchNodeWithinGroup(t *testing.T) {
	m, calls := newStubSpeedModel(t)
	defer func() { m.stopRun() }()
	m.Init()
	first := recvSpeedCall(t, calls)
	if first.url != "https://b.example/file" {
		t.Fatalf("初始源 = %q, want 源B", first.url)
	}

	// 运行中按 →：取消当前测试并切到同组下一个源（循环）。
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedModel)
	second := recvSpeedCall(t, calls)
	if second.url != "https://c.example/file" {
		t.Fatalf("右切后源 = %q, want 源C", second.url)
	}
	select {
	case <-first.ctx.Done():
	default:
		t.Error("切换节点后旧测试上下文未取消")
	}
	if m.cur.Name != "源C" || m.runID != 2 || m.finished {
		t.Fatalf("切换后状态异常: cur=%s runID=%d finished=%v", m.cur.Name, m.runID, m.finished)
	}
	if !strings.Contains(m.switched, "手动切换") {
		t.Errorf("缺少手动切换提示: %q", m.switched)
	}
	if len(m.tried) != 2 || m.tried[0] != "https://b.example/file" || m.tried[1] != "https://c.example/file" {
		t.Errorf("手动切换后 tried = %v, want 保留历史 [源B 源C]", m.tried)
	}

	// 再按 → 回到组内第一个源。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedModel)
	third := recvSpeedCall(t, calls)
	if third.url != "https://a.example/file" {
		t.Fatalf("再次右切后源 = %q, want 源A", third.url)
	}

	// 按 ← 回到组内最后一个源。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m = updated.(speedModel)
	fourth := recvSpeedCall(t, calls)
	if fourth.url != "https://c.example/file" {
		t.Fatalf("左切后源 = %q, want 源C", fourth.url)
	}

	// 来回切换不应在 tried 里产生重复项。
	seen := make(map[string]bool, len(m.tried))
	for _, u := range m.tried {
		if seen[u] {
			t.Errorf("tried 出现重复项: %v", m.tried)
		}
		seen[u] = true
	}
}

func TestSpeedFinishedAllowsRetestAndSwitch(t *testing.T) {
	m, calls := newStubSpeedModel(t)
	defer func() { m.stopRun() }()
	m.Init()
	recvSpeedCall(t, calls)

	// 完成一次测试。
	updated, _ := m.Update(speedProgressMsg{run: m.runID, p: netpkg.Progress{
		Total: 100, Current: 100, Done: true,
	}})
	m = updated.(speedModel)
	if !m.finished {
		t.Fatal("完成后 finished 应为 true")
	}
	view := m.View()
	if strings.Contains(view, "按任意键") {
		t.Error("测速完成后不应再有“按任意键返回”提示")
	}
	for _, want := range []string{"切换节点", "重新测速", "当前源 (2/3)"} {
		if !strings.Contains(view, want) {
			t.Errorf("测速页缺少 %q:\n%s", want, view)
		}
	}

	// 完成后按无关按键不再退出测速页。
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	m = updated.(speedModel)
	if cmd != nil || !m.finished {
		t.Fatalf("完成后无关按键不应触发动作: cmd=%v finished=%v", cmd != nil, m.finished)
	}

	// 按 r 重新测当前源。
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	m = updated.(speedModel)
	if cmd == nil {
		t.Fatal("按 r 应启动新测试")
	}
	retest := recvSpeedCall(t, calls)
	if retest.url != "https://b.example/file" {
		t.Fatalf("重测源 = %q, want 源B", retest.url)
	}
	if m.finished || m.progress.Total != 0 || m.switched != "" {
		t.Fatalf("重测后状态未重置: finished=%v total=%d switched=%q", m.finished, m.progress.Total, m.switched)
	}

	// 完成后再按 → 直接切到同组下一个源开测。
	updated, _ = m.Update(speedProgressMsg{run: m.runID, p: netpkg.Progress{
		Total: 100, Current: 100, Done: true,
	}})
	m = updated.(speedModel)
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedModel)
	if cmd == nil {
		t.Fatal("完成后按 → 应启动新测试")
	}
	next := recvSpeedCall(t, calls)
	if next.url != "https://c.example/file" {
		t.Fatalf("完成后右切源 = %q, want 源C", next.url)
	}
	if m.finished {
		t.Error("切换后应进入运行状态")
	}
}

func TestSpeedIgnoresStaleRunMessages(t *testing.T) {
	m, calls := newStubSpeedModel(t)
	defer func() { m.stopRun() }()
	m.Init()
	first := recvSpeedCall(t, calls)
	oldRun := m.runID

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedModel)
	second := recvSpeedCall(t, calls)
	if second.url != "https://c.example/file" || second.ctx == first.ctx {
		t.Fatal("切换后应已启动新运行")
	}
	if oldRun == m.runID {
		t.Fatal("runID 未递增")
	}

	updated, cmd := m.Update(speedProgressMsg{run: oldRun, p: netpkg.Progress{Current: 999, Done: true}})
	m = updated.(speedModel)
	if cmd != nil || m.finished || m.progress.Current != 0 {
		t.Fatalf("旧进度消息污染了新状态: cmd=%v finished=%v current=%d", cmd != nil, m.finished, m.progress.Current)
	}
	updated, cmd = m.Update(speedFinishedMsg{run: oldRun})
	m = updated.(speedModel)
	if cmd != nil || m.finished {
		t.Fatal("旧 channel 关闭消息不应结束新运行")
	}
	updated, cmd = m.Update(speedTickMsg{run: oldRun})
	m = updated.(speedModel)
	if cmd != nil {
		t.Fatal("旧 tick 不应继续调度")
	}
}

func TestSpeedAutoFailoverStillWorks(t *testing.T) {
	m, calls := newStubSpeedModel(t)
	defer func() { m.stopRun() }()
	m.Init()
	recvSpeedCall(t, calls) // 源B

	// 起点是 源B，失败后自动切到列表里下一个未试过的源（源A）。
	updated, _ := m.Update(speedProgressMsg{run: m.runID, p: netpkg.Progress{Done: true, Err: errors.New("boom")}})
	m = updated.(speedModel)
	call := recvSpeedCall(t, calls)
	if call.url != "https://a.example/file" {
		t.Fatalf("自动切源 = %q, want 源A", call.url)
	}
	if m.finished || !strings.Contains(m.switched, "自动切换") {
		t.Fatalf("自动切源状态异常: finished=%v switched=%q", m.finished, m.switched)
	}
	if len(m.tried) != 2 {
		t.Fatalf("tried = %v, want 2 项", m.tried)
	}

	// 再失败自动切到最后一个未试过的源（源C）。
	updated, _ = m.Update(speedProgressMsg{run: m.runID, p: netpkg.Progress{Done: true, Err: errors.New("boom")}})
	m = updated.(speedModel)
	call = recvSpeedCall(t, calls)
	if call.url != "https://c.example/file" {
		t.Fatalf("第二次自动切源 = %q, want 源C", call.url)
	}

	// 所有源都失败后结束。
	updated, _ = m.Update(speedProgressMsg{run: m.runID, p: netpkg.Progress{Done: true, Err: errors.New("boom")}})
	m = updated.(speedModel)
	if !m.finished {
		t.Fatal("所有源失败后应标记完成")
	}
}

func TestSpeedQuitCancelsRunAndReturnsMenu(t *testing.T) {
	m, calls := newStubSpeedModel(t)
	defer func() { m.stopRun() }()
	m.Init()
	call := recvSpeedCall(t, calls)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	m = updated.(speedModel)
	if cmd == nil {
		t.Fatal("按 q 应返回菜单")
	}
	if _, ok := cmd().(returnToMenuMsg); !ok {
		t.Fatal("按 q 应产生 returnToMenuMsg")
	}
	select {
	case <-call.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("按 q 未取消测速上下文")
	}
}

func TestSpeedSingleSourceIgnoresSwitch(t *testing.T) {
	urls := []SpeedSource{{Name: "唯一源", Target: netpkg.Target{URL: "https://only.example/file"}}}
	calls, fn := newSpeedStub()
	m := newSpeedModel(urls, urls[0], 4, netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}, 80, 24)
	m.speedtestFn = fn
	defer func() { m.stopRun() }()
	m.Init()
	recvSpeedCall(t, calls)

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedModel)
	if cmd != nil || m.cur.Name != "唯一源" || m.switched != "" || m.runID != 1 {
		t.Fatalf("单源组不应切换: cmd=%v cur=%s switched=%q runID=%d",
			cmd != nil, m.cur.Name, m.switched, m.runID)
	}
	if _, total := m.sourcePosition(); total != 1 {
		t.Errorf("单源组 total = %d, want 1", total)
	}
}

func TestSpeedSwitchKeyAliases(t *testing.T) {
	m, calls := newStubSpeedModel(t)
	defer func() { m.stopRun() }()
	m.Init()
	recvSpeedCall(t, calls) // 源B

	cases := []struct {
		key  rune
		want string
	}{
		{'l', "源C"},
		{'j', "源A"},
		{'h', "源C"},
		{'k', "源B"},
	}
	for _, c := range cases {
		updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{c.key}})
		m = updated.(speedModel)
		if cmd == nil {
			t.Fatalf("按 %q 应启动新测试", c.key)
		}
		recvSpeedCall(t, calls)
		if m.cur.Name != c.want {
			t.Errorf("按 %q 后当前源 = %s, want %s", c.key, m.cur.Name, c.want)
		}
	}
}

func TestSpeedQuitAfterFinishReturnsMenu(t *testing.T) {
	m, calls := newStubSpeedModel(t)
	defer func() { m.stopRun() }()
	m.Init()
	recvSpeedCall(t, calls)

	updated, _ := m.Update(speedProgressMsg{run: m.runID, p: netpkg.Progress{Total: 1, Current: 1, Done: true}})
	m = updated.(speedModel)
	if !m.finished {
		t.Fatal("完成后 finished 应为 true")
	}
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	m = updated.(speedModel)
	if cmd == nil {
		t.Fatal("完成后按 q 应返回菜单")
	}
	if _, ok := cmd().(returnToMenuMsg); !ok {
		t.Fatal("完成后按 q 应产生 returnToMenuMsg")
	}
}

// TestStopRunDrainsChannel 保证切换/退出后旧 channel 仍能被排空，
// 生产者不会因为缓冲写满而永久阻塞。
func TestStopRunDrainsChannel(t *testing.T) {
	m, _ := newStubSpeedModel(t)
	ch := m.ch
	m.stopRun()

	done := make(chan struct{})
	go func() {
		for i := 0; i < cap(ch)*3; i++ {
			ch <- netpkg.Progress{Current: int64(i)}
		}
		close(ch)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stopRun 未排空旧 channel，生产者被阻塞")
	}
}

func TestSpeedSwitchDuplicateURLDistinctName(t *testing.T) {
	const sameURL = "https://same.example/file"
	urls := []SpeedSource{
		{Name: "镜像甲", Target: netpkg.Target{URL: sameURL}},
		{Name: "镜像乙", Target: netpkg.Target{URL: sameURL}},
	}
	calls, fn := newSpeedStub()
	m := newSpeedModel(urls, urls[0], 1, netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}, 80, 24)
	m.speedtestFn = fn
	defer func() { m.stopRun() }()
	m.Init()
	recvSpeedCall(t, calls)

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedModel)
	recvSpeedCall(t, calls)
	if m.cur.Name != "镜像乙" {
		t.Fatalf("同 URL 不同名称的源应能切换，当前 = %s", m.cur.Name)
	}
	if idx, total := m.sourcePosition(); idx != 1 || total != 2 {
		t.Errorf("sourcePosition = (%d, %d), want (1, 2)", idx, total)
	}
}
