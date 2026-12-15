package tui

import (
	"context"

	tea "github.com/charmbracelet/bubbletea"
	netpkg "github.com/magma/netmon/net"
)

type updateCheckedMsg struct {
	info *netpkg.UpdateInfo
}

// checkUpdateCmd 异步查询 GitHub 最新 Release，结果通过 updateCheckedMsg 返回。
// 查询失败按设计静默忽略（界面不提示错误），因此不携带错误信息。
func checkUpdateCmd(current string) tea.Cmd {
	return func() tea.Msg {
		info, _ := netpkg.CheckUpdate(context.Background(), current)
		return updateCheckedMsg{info: info}
	}
}
