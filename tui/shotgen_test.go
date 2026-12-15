//go:build shotgen

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	netpkg "github.com/magma/netmon/net"
	"github.com/muesli/termenv"
)

// TestShotGen 渲染各视图为 ANSI 字符串并写入 shots/*.ans，供后续转 PNG。
// 通过 `go test ./tui -run TestShotGen` 触发；不参与正常测试套件语义。
func TestShotGen(t *testing.T) {
	const w, h = 80, 24
	cfg := DefaultConfig()
	dir := "../shots"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 强制 TrueColor + 暗色背景，确保 ANSI 颜色转义保留并按深色主题渲染。
	lipgloss.SetColorProfile(termenv.TrueColor)
	lipgloss.SetHasDarkBackground(true)

	write := func(name, body string) {
		body = fitScreen(body, w, h)
		p := filepath.Join(dir, name+".ans")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s (%d bytes)", p, len(body))
	}

	// 1. 主菜单
	{
		m := newMenuModel("")
		m.width, m.height = w, h
		m.sel = 0
		write("01-menu", m.View())
	}

	// 2. ICMP 多选
	{
		m := newMultiSelectModel(cfg, "icmp", w, h)
		m.gw = "192.168.1.1"
		m.gwIface = "Wi-Fi"
		m.gwPending = false
		m.labels[m.gwIdx] = "网关  192.168.1.1  (接口 Wi-Fi)"
		m.sel = 0
		write("02-multisel-icmp", m.View())
	}

	// 3. TCP 多选
	{
		m := newMultiSelectModel(cfg, "tcp", w, h)
		m.proxyPending = false
		m.proxyConfig = netpkg.ProxyConfig{
			Mode: netpkg.ProxyModeSystem, URL: "http://127.0.0.1:7890", Resolved: true,
		}
		m.sel = 1
		write("03-multisel-tcp", m.View())
	}

	// 4. ICMP Ping 完成（合成输出）
	{
		m := newPingModel(cfg, []PingTarget{
			{Kind: "icmp", Host: "magma.ink", Display: "magma.ink", Family: netpkg.IPFamilyAuto},
		}, w, h)
		m.buffers[0] = []string{
			"正在 Ping magma.ink [120.24.38.227] 具有 32 字节的数据:",
			"来自 120.24.38.227 的回复: 字节=32 时间=38ms TTL=49",
			"来自 120.24.38.227 的回复: 字节=32 时间=36ms TTL=49",
			"来自 120.24.38.227 的回复: 字节=32 时间=37ms TTL=49",
			"来自 120.24.38.227 的回复: 字节=32 时间=39ms TTL=49",
			"",
			"magma.ink 的 Ping 统计信息:",
			"    数据包: 已发送 = 4，已接收 = 4，丢失 = 0 (0% 丢失)，",
			"往返行程的估计时间(以毫秒为单位):",
			"    最短 = 36ms，最长 = 39ms，平均 = 37ms",
		}
		m.finished[0] = true
		write("04-ping-icmp", m.View())
	}

	// 5. TCP Ping 完成（合成）
	{
		m := newPingModel(cfg, []PingTarget{{
			Kind: "tcp", Host: "cloudflare.com", Port: 443,
			Display: "cloudflare.com:443", Proxy: netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true},
		}}, w, h)
		m.buffers[0] = []string{
			"TCP Ping cloudflare.com:443  [直连]",
			"  连通  time=42.3 ms",
			"  连通  time=41.8 ms",
			"  连通  time=42.1 ms",
			"  连通  time=41.9 ms",
			"  连通  time=42.4 ms",
			"  连通  time=42.0 ms",
			"  连通  time=41.7 ms",
			"  连通  time=42.2 ms",
			"  连通  time=41.9 ms   (10/10)",
		}
		m.finished[0] = true
		write("05-ping-tcp", m.View())
	}

	// 6. 多目标分屏 Ping
	{
		m := newPingModel(cfg, []PingTarget{
			{Kind: "icmp", Host: "magma.ink", Display: "magma.ink", Family: netpkg.IPFamilyAuto},
			{Kind: "icmp", Host: "baidu.com", Display: "baidu.com", Family: netpkg.IPFamilyAuto},
		}, w, h)
		m.buffers[0] = []string{
			"来自 120.24.38.227 的回复: 字节=32 时间=38ms TTL=49",
			"来自 120.24.38.227 的回复: 字节=32 时间=36ms TTL=49",
			"来自 120.24.38.227 的回复: 字节=32 时间=37ms TTL=49",
		}
		m.buffers[1] = []string{
			"来自 110.242.68.66 的回复: 字节=32 时间=12ms TTL=53",
			"来自 110.242.68.66 的回复: 字节=32 时间=11ms TTL=53",
			"来自 110.242.68.66 的回复: 字节=32 时间=13ms TTL=53",
		}
		write("06-ping-multi", m.View())
	}

	// 7. 测速配置屏
	{
		m := newSpeedSetupModel(cfg, w, h)
		m.proxyPending = false
		m.proxyConfig = netpkg.ProxyConfig{Mode: netpkg.ProxyModeSystem, URL: "http://127.0.0.1:7890", Resolved: true}
		m.focus = focusSource
		m.srcSel = 0
		m.wkrSel = 2
		write("07-speed-setup", m.View())
	}

	// 8. 测速运行中（合成进度）
	{
		m := newSpeedModel(cfg.SpeedItems, cfg.SpeedItems[0], 8,
			netpkg.ProxyConfig{Mode: netpkg.ProxyModeSystem, URL: "http://127.0.0.1:7890", Resolved: true}, w, h)
		m.progress = netpkg.Progress{
			Total:         3_221_225_472,
			Current:       1_432_082_432,
			Start:         time.Now().Add(-20 * time.Second),
			DownloadStart: time.Now().Add(-18 * time.Second),
			Done:          false,
			Workers:       8,
			Proxy:         "代理 http://127.0.0.1:7890",
		}
		m.proxyLabel = "代理 http://127.0.0.1:7890"
		m.recentInst = 82.4 * 1024 * 1024
		m.recentAvg = 79.6 * 1024 * 1024
		m.started = true
		write("08-speed-running", m.View())
	}

	// 9. 测速完成
	{
		m := newSpeedModel(cfg.SpeedItems, cfg.SpeedItems[0], 8,
			netpkg.ProxyConfig{Mode: netpkg.ProxyModeDirect, Resolved: true}, w, h)
		m.progress = netpkg.Progress{
			Total:         3_221_225_472,
			Current:       3_221_225_472,
			Start:         time.Now().Add(-40 * time.Second),
			DownloadStart: time.Now().Add(-38 * time.Second),
			Done:          true,
			Workers:       8,
			Proxy:         "直连",
		}
		m.proxyLabel = "直连"
		m.recentInst = 84.1 * 1024 * 1024
		m.recentAvg = 82.3 * 1024 * 1024
		m.started = true
		m.finished = true
		write("09-speed-done", m.View())
	}

	// 10. 网络信息（合成）
	{
		m := newTextModel("网络信息", w, h)
		m.collected = true
		m.lines = strings.Split(strings.TrimRight(infoSample, "\n"), "\n")
		write("10-netinfo", m.View())
	}

	// 11. 打开网页
	{
		m := newWebSelectModel(cfg, w, h)
		m.sel = 0
		write("11-web", m.View())
	}
}

const infoSample = ` 基本信息
   活动接口 : Wi-Fi
   默认网关 : 192.168.1.1

 网卡 — Wi-Fi
   状态     : active
   MAC      : AA:BB:CC:DD:EE:FF
   MTU      : 1500
   IPv4     : 192.168.1.42
   子网掩码 : 255.255.255.0
   IPv6     : 240e:3a8:1f0:c100::1a
   RX       : 1.84 GB
   TX       : 423.6 MB

 DNS
   服务器   : 192.168.1.1
              223.5.5.5
              240e:3a8::1
   解析延迟 : 3.2 ms  (www.baidu.com)

 网关连通性
   4 次 ping 192.168.1.1
   最小延迟 : 0.6 ms
   丢包率   : 0%

 直连公网 IP
   IPv4     : 120.228.193.42
   归属地   : 深圳 / 广东 / 中国  [AS9808 中国移动]
   IPv6     : 240e:3a8:1f0:c100:1a2b:3c4d:5e6f:7a8b
   归属地   : 深圳 / 广东 / 中国  [AS9808 中国移动]

 代理出口 IP
   代理     : http://127.0.0.1:7890
   出口 IPv4: 104.28.x.x
   地址族   : IPv4
   归属地   : Los Angeles / California / US  [AS13335 Cloudflare]
`
