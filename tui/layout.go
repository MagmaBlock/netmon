package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// header 渲染顶部标题栏 + 分隔线
func header(title, subtitle string, width int) string {
	if width <= 0 {
		width = 80
	}
	t := titleStyle.Render(title)
	if subtitle != "" {
		// 右对齐副标题
		sub := dimStyle.Render(subtitle)
		// 计算需要的空格
		tw := lipgloss.Width(t)
		sw := lipgloss.Width(sub)
		gap := width - tw - sw
		if gap < 1 {
			gap = 1
		}
		t = t + strings.Repeat(" ", gap) + sub
	}
	line := rulerStyle.Render(strings.Repeat("─", width))
	return t + "\n" + line
}

// footer 渲染底部提示行
func footer(text string, width int) string {
	return footerStyle.Render(truncateLine(" "+text, width))
}

// fitScreen 把 view 输出规范化为恰好 height 行、每行至少 width 可见宽：
//   - 按行切分，丢弃末尾空行
//   - 每行右侧补空格到 width（清除宽→窄切换时的行尾残留）
//   - 不足 height 行时底部补空行，超过 height 行时截断
//
// 用于在 bubbletea alternate screen 下避免窗口尺寸变化时的残影。
func fitScreen(s string, width, height int) string {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	// 保留末尾换行切分：Split 后最后元素若为 "" 来自末尾换行
	lines := strings.Split(s, "\n")
	// 去掉因末尾 \n 产生的空串
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	// 截断到 height 行
	if len(lines) > height {
		lines = lines[:height]
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(padLineTo(l, width))
		b.WriteString("\n")
	}
	// 补齐到 height 行（最后一行不带 \n 不影响渲染，bubbletea 已知行数处理）
	for len(lines) < height {
		b.WriteString(strings.Repeat(" ", width))
		if len(lines) < height-1 {
			b.WriteString("\n")
		}
		lines = append(lines, "")
	}
	return b.String()
}

// padLineTo 用 ANSI 不可见方式右侧补空格到指定可见宽度。
// 用 lipgloss 宽度统计以正确处理 CJK / emoji。
func padLineTo(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

// truncateLine 截断到不超过 width 宽度（按 lipgloss 宽度）
func truncateLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(s)
}
