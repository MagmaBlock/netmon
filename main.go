package main

import (
	"fmt"
	"os"
	"runtime/debug"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/magma/netmon/tui"
)

// version 由发布流程通过 -ldflags "-X main.version=vX.Y.Z" 注入。
var version = "dev"

func buildVersion() string {
	if version != "" && version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// 快捷直达参数：1=ICMP 2=TCP 3=测速 4=网关 5=网络信息 6=网页
func main() {
	cfg := tui.DefaultConfig()
	cfg.Version = buildVersion()

	// 支持快捷参数，直接跳到对应功能（仅 ICMP/TCP/测速跳到默认目标/菜单）
	if len(os.Args) > 1 {
		arg := os.Args[1]
		if err := runShortcut(arg, cfg); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	p := tea.NewProgram(tui.NewModel(cfg), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "运行出错:", err)
		os.Exit(1)
	}
}

func runShortcut(arg string, cfg tui.Config) error {
	switch arg {
	case "1":
		// ICMP Ping magma.ink
		targets := []tui.PingTarget{cfg.PingHosts[0]}
		return runPing(cfg, targets)
	case "2":
		targets := []tui.PingTarget{{
			Kind: "tcp", Host: cfg.PingHosts[0].Host, Port: cfg.TCPPort,
			Display: cfg.PingHosts[0].Host,
		}}
		return runPing(cfg, targets)
	case "3":
		workers := 8
		if len(os.Args) > 2 {
			if w, err := strconv.Atoi(os.Args[2]); err == nil && w >= 1 {
				workers = w
			} else {
				return fmt.Errorf("无效的线程数: %s (应为正整数)", os.Args[2])
			}
		}
		return runSpeed(cfg, cfg.SpeedItems[0], workers)
	case "4":
		// 网关：尝试取默认网关直接 ping
		gwURL, iface, err := tui.DefaultGateway()
		if err != nil || gwURL == "" {
			return fmt.Errorf("未找到默认网关")
		}
		disp := "网关 " + gwURL
		if iface != "" {
			disp += "  (接口 " + iface + ")"
		}
		return runPing(cfg, []tui.PingTarget{{Kind: "icmp", Host: gwURL, Display: disp, IsGW: true, GWIface: iface}})
	case "5":
		return runInfo(cfg)
	case "6":
		if err := tui.OpenURL(cfg.WebSites[0].URL); err != nil {
			return err
		}
		return nil
	}
	return fmt.Errorf("未知参数: %s", arg)
}

func runPing(cfg tui.Config, targets []tui.PingTarget) error {
	p := tea.NewProgram(tui.NewPingModel(cfg, targets), tea.WithAltScreen())
	_, err := p.Run()
	return err
}

func runSpeed(cfg tui.Config, start tui.SpeedSource, workers int) error {
	// 快捷直达默认测国内：自动切源也只在国内源里进行，避免切到海外源后长时间等待。
	// 连接方式默认系统代理，未检测到代理时由测速层自动直连。
	urls := make([]tui.SpeedSource, 0, len(cfg.SpeedItems))
	for _, src := range cfg.SpeedItems {
		if !src.Overseas {
			urls = append(urls, src)
		}
	}
	if len(urls) == 0 {
		urls = cfg.SpeedItems
	}
	p := tea.NewProgram(tui.NewSpeedModel(urls, start, workers), tea.WithAltScreen())
	_, err := p.Run()
	return err
}

func runInfo(cfg tui.Config) error {
	p := tea.NewProgram(tui.NewInfoModel(cfg), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
