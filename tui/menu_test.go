package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	netpkg "github.com/magma/netmon/net"
)

func TestMenuShowsUpdateNotice(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Version = "v0.5.0"
	m := NewModel(cfg)
	m.width, m.height = 80, 24
	m.menu.width, m.menu.height = 80, 24

	updated, _ := m.Update(updateCheckedMsg{info: &netpkg.UpdateInfo{
		Current: "v0.5.0",
		Latest:  "v0.6.0",
		URL:     "https://github.com/MagmaBlock/netmon/releases/tag/v0.6.0",
	}})
	m = updated.(Model)
	view := m.View()

	for _, want := range []string{"v0.5.0", "发现新版本 v0.6.0", "按 u 打开下载页"} {
		if !strings.Contains(view, want) {
			t.Errorf("menu view missing %q:\n%s", want, view)
		}
	}
	lines := strings.Split(strings.TrimRight(view, "\n"), "\n")
	if len(lines) != 24 {
		t.Errorf("menu view has %d lines, want 24", len(lines))
	}
}

func TestMenuKeepsUpdateNoticeAfterReturn(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Version = "v0.5.0"
	m := NewModel(cfg)
	m.width, m.height = 80, 24
	m.menu.width, m.menu.height = 80, 24

	updated, _ := m.Update(updateCheckedMsg{info: &netpkg.UpdateInfo{
		Current: "v0.5.0",
		Latest:  "v0.6.0",
		URL:     "https://github.com/MagmaBlock/netmon/releases/tag/v0.6.0",
	}})
	m = updated.(Model)
	updated, _ = m.Update(returnToMenuMsg{})
	m = updated.(Model)

	if !strings.Contains(m.View(), "发现新版本 v0.6.0") {
		t.Error("update notice lost after returning to menu")
	}
}

func TestModelInitSkipsUpdateCheckForDev(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Version = "dev"
	if cmd := NewModel(cfg).Init(); cmd != nil {
		t.Error("dev build should not start update check")
	}
	cfg.Version = "v0.5.0"
	if cmd := NewModel(cfg).Init(); cmd == nil {
		t.Error("release build should start update check")
	}
}

func TestMenuUpdateNoticeNarrowWidth(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Version = "v0.5.0"
	m := NewModel(cfg)
	m.width, m.height = 40, 12
	m.menu.width, m.menu.height = 40, 12

	updated, _ := m.Update(updateCheckedMsg{info: &netpkg.UpdateInfo{
		Current: "v0.5.0",
		Latest:  "v0.6.0",
		URL:     "https://github.com/MagmaBlock/netmon/releases/tag/v0.6.0",
	}})
	m = updated.(Model)
	view := m.View()

	if strings.Contains(view, "打开下载页") {
		t.Errorf("narrow menu should fall back to the short notice:\n%s", view)
	}
	if !strings.Contains(view, "按 u 更新") {
		t.Errorf("narrow menu lost the update hint:\n%s", view)
	}
	if lines := strings.Split(strings.TrimRight(view, "\n"), "\n"); len(lines) != 12 {
		t.Errorf("narrow menu view has %d lines, want 12", len(lines))
	}
}

func TestMenuHeaderFallsBackOnNarrowWidth(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Version = "v0.5.0"
	m := NewModel(cfg)
	m.width, m.height = 30, 12
	m.menu.width, m.menu.height = 30, 12

	lines := strings.Split(strings.TrimRight(m.View(), "\n"), "\n")
	if w := lipgloss.Width(lines[0]); w > 30 {
		t.Errorf("header width %d exceeds terminal width 30: %q", w, lines[0])
	}
	if !strings.Contains(lines[0], "v0.5.0") {
		t.Errorf("narrow header should still show the version: %q", lines[0])
	}
}

func TestMenuUpdateNoticeSmallHeight(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Version = "v0.5.0"
	m := NewModel(cfg)
	m.width, m.height = 80, 8
	m.menu.width, m.menu.height = 80, 8

	updated, _ := m.Update(updateCheckedMsg{info: &netpkg.UpdateInfo{
		Current: "v0.5.0",
		Latest:  "v0.6.0",
		URL:     "https://github.com/MagmaBlock/netmon/releases/tag/v0.6.0",
	}})
	m = updated.(Model)
	view := m.View()

	if !strings.Contains(view, "发现新版本 v0.6.0") {
		t.Errorf("small-height menu lost the update notice:\n%s", view)
	}
	if !strings.Contains(view, "q/Esc 退出") {
		t.Errorf("small-height menu lost the footer:\n%s", view)
	}
	if lines := strings.Split(strings.TrimRight(view, "\n"), "\n"); len(lines) != 8 {
		t.Errorf("small-height menu view has %d lines, want 8", len(lines))
	}
}
