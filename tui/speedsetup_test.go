package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	netpkg "github.com/magma/netmon/net"
)

func openSpeedFromCmd(t *testing.T, cmd tea.Cmd) openSpeedMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("speed test command is nil")
	}
	msg, ok := cmd().(openSpeedMsg)
	if !ok {
		t.Fatalf("speed command returned %T, want openSpeedMsg", msg)
	}
	return msg
}

func TestSpeedSetupProxyDefaultAndToggle(t *testing.T) {
	m := newSpeedSetupModel(DefaultConfig(), 80, 24)
	if got := m.proxyMode(); got != netpkg.ProxyModeSystem {
		t.Fatalf("default speed connection mode = %v, want system proxy", got)
	}

	// 默认从线程列启动：系统代理只传模式，由测速层按实际源地址检测。
	m.focus = focusWorker
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(speedSetupModel)
	msg := openSpeedFromCmd(t, cmd)
	if msg.proxy.Mode != netpkg.ProxyModeSystem || msg.proxy.Resolved {
		t.Fatalf("default speed test proxy = %+v, want unresolved system proxy", msg.proxy)
	}

	// p 切到直连。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	m = updated.(speedSetupModel)
	if got := m.proxyMode(); got != netpkg.ProxyModeDirect {
		t.Fatalf("speed connection mode after p = %v, want direct", got)
	}
	m.focus = focusWorker
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(speedSetupModel)
	msg = openSpeedFromCmd(t, cmd)
	if msg.proxy.Mode != netpkg.ProxyModeDirect || !msg.proxy.Resolved {
		t.Fatalf("direct speed test proxy = %+v, want direct", msg.proxy)
	}

	// p 切回系统代理。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	m = updated.(speedSetupModel)
	if got := m.proxyMode(); got != netpkg.ProxyModeSystem {
		t.Fatalf("speed connection mode after second p = %v, want system proxy", got)
	}
}

func TestSpeedSetupArrowNavigation(t *testing.T) {
	m := newSpeedSetupModel(DefaultConfig(), 80, 24)
	if m.focus != focusQuick {
		t.Fatalf("default focus = %d, want quick presets", m.focus)
	}

	// ↓ 先在三个快捷预设之间移动，最后一个再 ↓ 到范围。
	var updated tea.Model
	for i := 0; i < len(quickPresets); i++ {
		updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = updated.(speedSetupModel)
	}
	if m.focus != focusScope {
		t.Fatalf("focus after down from quick presets = %d, want scope", m.focus)
	}

	// → 切换国内 / 海外。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedSetupModel)
	if got := m.scopeLabel(); got != "海外" {
		t.Fatalf("scope after right = %q, want 海外", got)
	}
	if m.srcSel != 0 {
		t.Fatalf("source selection after scope switch = %d, want 0", m.srcSel)
	}

	// ↓ 到连接方式。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(speedSetupModel)
	if m.focus != focusProxy {
		t.Fatalf("focus after down from scope = %d, want proxy", m.focus)
	}

	// 默认系统代理，→ 切到直连，← 再切回系统代理。
	if got := m.proxyMode(); got != netpkg.ProxyModeSystem {
		t.Fatalf("default proxy = %v, want system", got)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedSetupModel)
	if got := m.proxyMode(); got != netpkg.ProxyModeDirect {
		t.Fatalf("proxy after right = %v, want direct", got)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyLeft})
	m = updated.(speedSetupModel)
	if got := m.proxyMode(); got != netpkg.ProxyModeSystem {
		t.Fatalf("proxy after left = %v, want system", got)
	}

	// ↓ 到源列，→ 到线程列。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(speedSetupModel)
	if m.focus != focusSource {
		t.Fatalf("focus after down from proxy = %d, want source", m.focus)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(speedSetupModel)
	if m.focus != focusWorker {
		t.Fatalf("focus after right from source = %d, want worker", m.focus)
	}

	// 线程列第一项 ↑ 回到连接方式。
	m.wkrSel = 0
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = updated.(speedSetupModel)
	if m.focus != focusProxy {
		t.Fatalf("focus after up from worker top = %d, want proxy", m.focus)
	}
}

func TestSpeedQuickPresets(t *testing.T) {
	m := newSpeedSetupModel(DefaultConfig(), 80, 24)
	if m.quickSel != 0 {
		t.Fatalf("default quick preset = %d, want 0", m.quickSel)
	}

	// 预设 1：国内直连。
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(speedSetupModel)
	msg := openSpeedFromCmd(t, cmd)
	if msg.proxy.Mode != netpkg.ProxyModeDirect || !msg.proxy.Resolved {
		t.Fatalf("domestic preset proxy = %+v, want direct", msg.proxy)
	}
	if msg.start.Overseas {
		t.Fatalf("domestic preset start source = %q, want domestic", msg.start.Name)
	}
	for _, src := range msg.urls {
		if src.Overseas {
			t.Fatalf("domestic preset urls include overseas source %q", src.Name)
		}
	}

	// 预设 2：境外代理。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(speedSetupModel)
	if m.quickSel != 1 {
		t.Fatalf("quick preset after down = %d, want 1", m.quickSel)
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(speedSetupModel)
	msg = openSpeedFromCmd(t, cmd)
	if msg.proxy.Mode != netpkg.ProxyModeSystem || msg.proxy.Resolved {
		t.Fatalf("overseas proxy preset proxy = %+v, want unresolved system proxy", msg.proxy)
	}
	if !msg.start.Overseas {
		t.Fatalf("overseas proxy preset start source = %q, want overseas", msg.start.Name)
	}
	for _, src := range msg.urls {
		if !src.Overseas {
			t.Fatalf("overseas proxy preset urls include domestic source %q", src.Name)
		}
	}

	// 预设 3：境外直连。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(speedSetupModel)
	if m.quickSel != 2 {
		t.Fatalf("quick preset after second down = %d, want 2", m.quickSel)
	}
	updated, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(speedSetupModel)
	msg = openSpeedFromCmd(t, cmd)
	if msg.proxy.Mode != netpkg.ProxyModeDirect || !msg.proxy.Resolved {
		t.Fatalf("overseas direct preset proxy = %+v, want direct", msg.proxy)
	}
	if !msg.start.Overseas {
		t.Fatalf("overseas direct preset start source = %q, want overseas", msg.start.Name)
	}

	// 最后一个预设再按 ↓ 进入范围。
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = updated.(speedSetupModel)
	if m.focus != focusScope {
		t.Fatalf("focus after down from last preset = %d, want scope", m.focus)
	}
}

func TestSpeedScopeFiltersSources(t *testing.T) {
	m := newSpeedSetupModel(DefaultConfig(), 80, 24)
	if got := m.scopeLabel(); got != "国内" {
		t.Fatalf("default speed scope = %q, want 国内", got)
	}
	domestic := m.visibleSources()
	if len(domestic) == 0 {
		t.Fatal("default config has no domestic speed sources")
	}
	for _, src := range domestic {
		if src.Overseas {
			t.Fatalf("domestic scope includes overseas source %q", src.Name)
		}
	}

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	m = updated.(speedSetupModel)
	if got := m.scopeLabel(); got != "海外" {
		t.Fatalf("speed scope after s = %q, want 海外", got)
	}
	if m.srcSel != 0 {
		t.Fatalf("source selection after scope switch = %d, want 0", m.srcSel)
	}
	overseas := m.visibleSources()
	if len(overseas) == 0 {
		t.Fatal("default config has no overseas speed sources")
	}
	for _, src := range overseas {
		if !src.Overseas {
			t.Fatalf("overseas scope includes domestic source %q", src.Name)
		}
	}

	// 自定义测试也只传当前范围的源，自动切源不会跨到另一范围。
	m.focus = focusWorker
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(speedSetupModel)
	msg := openSpeedFromCmd(t, cmd)
	if !msg.start.Overseas {
		t.Fatalf("start source = %q, want overseas", msg.start.Name)
	}
	if len(msg.urls) != len(overseas) {
		t.Fatalf("speed test urls = %d, want %d overseas sources", len(msg.urls), len(overseas))
	}
	for _, src := range msg.urls {
		if !src.Overseas {
			t.Fatalf("speed test urls include domestic source %q", src.Name)
		}
	}
}
