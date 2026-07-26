package tui

import (
	"errors"
	"slices"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	netpkg "github.com/magma/netmon/net"
)

func TestMultiSelectWaitsForSelectedGateway(t *testing.T) {
	m := newMultiSelectModel(DefaultConfig(), "icmp", 80, 24)
	if !m.gwPending {
		t.Fatal("gateway lookup is not pending")
	}
	if m.gwIdx != len(m.labels)-1 || m.labels[m.gwIdx] != "网关  (检测中...)" {
		t.Fatalf("gateway placeholder is missing: index=%d labels=%q", m.gwIdx, m.labels)
	}
	if !m.checked[m.gwIdx] {
		t.Fatal("gateway placeholder is not selected by default")
	}

	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(multiSelectModel)
	if cmd != nil {
		t.Fatal("ping started before the selected gateway lookup completed")
	}
	if !m.startPending {
		t.Fatal("fast Enter did not queue the ping start")
	}

	updated, cmd = m.Update(gatewayReadyMsg{gw: "192.168.0.1", iface: "WLAN"})
	m = updated.(multiSelectModel)
	if cmd == nil {
		t.Fatal("queued ping did not start after gateway lookup completed")
	}
	if m.gwPending || m.startPending {
		t.Fatal("gateway pending state was not cleared")
	}
	if got := m.labels[m.gwIdx]; got != "网关  192.168.0.1   (接口 WLAN)" {
		t.Fatalf("gateway placeholder was not updated in place: %q", got)
	}

	gotMsg := cmd()
	msg, ok := gotMsg.(openPingMsg)
	if !ok {
		t.Fatalf("queued command returned %T, want openPingMsg", gotMsg)
	}
	if len(msg.targets) != 3 {
		t.Fatalf("queued ping has %d targets, want 3", len(msg.targets))
	}
	gateway := msg.targets[len(msg.targets)-1]
	if !gateway.IsGW || gateway.Host != "192.168.0.1" || gateway.GWIface != "WLAN" {
		t.Fatalf("queued ping lost gateway target: %+v", gateway)
	}
}

func TestMultiSelectContinuesAfterGatewayLookupFailure(t *testing.T) {
	m := newMultiSelectModel(DefaultConfig(), "icmp", 80, 24)
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(multiSelectModel)

	updated, cmd := m.Update(gatewayReadyMsg{err: errors.New("lookup failed")})
	m = updated.(multiSelectModel)
	if cmd == nil {
		t.Fatal("queued ping remained blocked after gateway lookup failed")
	}
	if m.checked[m.gwIdx] {
		t.Fatal("failed gateway placeholder remained selected")
	}
	if got := m.labels[m.gwIdx]; got != "网关  (检测失败)" {
		t.Fatalf("gateway failure status = %q", got)
	}

	msg := cmd().(openPingMsg)
	if len(msg.targets) != 2 {
		t.Fatalf("ping after gateway failure has %d targets, want 2", len(msg.targets))
	}
	for _, target := range msg.targets {
		if target.IsGW {
			t.Fatalf("failed gateway was included as a target: %+v", target)
		}
	}
}

func TestTCPMultiSelectDefaultSelection(t *testing.T) {
	m := newMultiSelectModel(DefaultConfig(), "tcp", 80, 24)
	want := []bool{true, false, true, true, true}
	if !slices.Equal(m.checked, want) {
		t.Fatalf("TCP default selection = %v, want %v", m.checked, want)
	}
	if m.gwIdx != -1 || m.gwPending {
		t.Fatal("TCP target selection unexpectedly initialized a gateway")
	}
	if !m.proxyPending || m.proxySel != 0 {
		t.Fatal("TCP system proxy is not selected and pending by default")
	}
}

func TestICMPFamilySelectionPropagatesToTargets(t *testing.T) {
	m := newMultiSelectModel(DefaultConfig(), "icmp", 80, 24)
	if got := m.ipFamily(); got != netpkg.IPFamilyAuto {
		t.Fatalf("default ICMP family = %v, want auto", got)
	}

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(multiSelectModel)
	if got := m.ipFamily(); got != netpkg.IPFamilyV4 {
		t.Fatalf("ICMP family after one Right = %v, want IPv4", got)
	}

	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(multiSelectModel)
	if got := m.ipFamily(); got != netpkg.IPFamilyV6 {
		t.Fatalf("ICMP family after two Right keys = %v, want IPv6", got)
	}

	updated, _ = m.Update(gatewayReadyMsg{gw: "192.168.0.1", iface: "WLAN"})
	m = updated.(multiSelectModel)
	cmd := m.startPing()
	if cmd == nil {
		t.Fatal("selected ICMP targets did not start")
	}
	msg := cmd().(openPingMsg)
	for _, target := range msg.targets {
		want := netpkg.IPFamilyV6
		if target.IsGW {
			want = netpkg.IPFamilyV4
		}
		if target.Family != want {
			t.Fatalf("target %q family = %v, want %v", target.Host, target.Family, want)
		}
	}
}

func TestTCPProxySelectionWaitsAndPropagates(t *testing.T) {
	m := newMultiSelectModel(DefaultConfig(), "tcp", 80, 24)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(multiSelectModel)
	if cmd != nil || !m.startPending {
		t.Fatal("TCP Ping did not wait for default system proxy detection")
	}

	config := netpkg.ProxyConfig{Mode: netpkg.ProxyModeSystem, URL: "http://127.0.0.1:7890", Resolved: true}
	updated, cmd = m.Update(proxyReadyMsg{config: config})
	m = updated.(multiSelectModel)
	if cmd == nil || m.proxyPending || m.startPending {
		t.Fatal("TCP Ping did not start after system proxy detection")
	}
	msg := cmd().(openPingMsg)
	for _, target := range msg.targets {
		if target.Proxy != config {
			t.Fatalf("target %q proxy = %+v, want %+v", target.Host, target.Proxy, config)
		}
	}
}

func TestTCPDirectSelectionSkipsProxyWait(t *testing.T) {
	m := newMultiSelectModel(DefaultConfig(), "tcp", 80, 24)
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m = updated.(multiSelectModel)
	updated, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("direct TCP Ping waited for system proxy detection")
	}
	msg := cmd().(openPingMsg)
	for _, target := range msg.targets {
		if target.Proxy.Mode != netpkg.ProxyModeDirect || !target.Proxy.Resolved {
			t.Fatalf("target %q direct proxy config = %+v", target.Host, target.Proxy)
		}
	}
}
