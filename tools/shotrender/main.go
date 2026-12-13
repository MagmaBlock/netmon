// 把 shots/*.ans 渲染成 PNG，写入 docs/screenshots/。
//
// 前置步骤：
//
//	go test ./tui -tags=shotgen -run TestShotGen   # 生成 shots/*.ans
//	go run tools/shotrender                        # 渲染 PNG
//
// 依赖本机安装 Chrome / Chromium（macOS 默认路径、CHROME 环境变量或 PATH）。
// ANSI 解析后按 80x24 单元格绝对定位，保证中英文与制表符对齐。
package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/base64"
	"flag"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
)

const (
	cols     = 80
	rows     = 24
	cellW    = 9.525
	lineH    = 25.0
	padLeft  = 20.0
	padTop   = 20.0
	canvasW  = 803
	canvasH  = 640
	fontSize = 16.0
	// 未指定 SGR 前景色时的终端默认前景色，与旧截图一致。
	defaultFG = "#d3d7cf"
	bgColor   = "#1e1e2e"
)

// ⚡ 使用内嵌的 Fluent Emoji 图片，避免不同系统的 emoji 字体导致形状和大小不一致。
//
//go:embed assets/26a1.png
var boltPNG []byte

var boltDataURI = "data:image/png;base64," + base64.StdEncoding.EncodeToString(boltPNG)

type style struct {
	fg, bg    string
	hasBG     bool
	bold      bool
	dim       bool
	underline bool
}

type cell struct {
	ch    rune
	wide  bool
	cont  bool
	style style
}

func main() {
	ansDir := flag.String("ans", "shots", "ANSI 输入目录")
	outDir := flag.String("out", "docs/screenshots", "PNG 输出目录")
	font := flag.String("font", "Cascadia Mono", "主字体（中文自动回退 PingFang SC）")
	flag.Parse()

	chrome, err := findChrome()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	files, err := filepath.Glob(filepath.Join(*ansDir, "*.ans"))
	if err != nil || len(files) == 0 {
		fmt.Fprintf(os.Stderr, "没有找到 %s/*.ans，请先运行 go test ./tui -tags=shotgen -run TestShotGen\n", *ansDir)
		os.Exit(1)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp("", "netmon-shots-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer os.RemoveAll(tmp)
	profile := filepath.Join(tmp, "chrome-profile")

	for _, ans := range files {
		name := strings.TrimSuffix(filepath.Base(ans), ".ans")
		grid, err := parse(ans)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", ans, err)
			os.Exit(1)
		}
		htmlPath := filepath.Join(tmp, name+".html")
		if err := os.WriteFile(htmlPath, []byte(htmlPage(grid, *font)), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		pngPath, err := filepath.Abs(filepath.Join(*outDir, name+".png"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := screenshot(chrome, profile, htmlPath, pngPath); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
			os.Exit(1)
		}
		fmt.Printf("wrote %s\n", pngPath)
	}
}

func findChrome() (string, error) {
	if p := os.Getenv("CHROME"); p != "" {
		return p, nil
	}
	candidates := []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
		"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("未找到 Chrome/Chromium，可用 CHROME 环境变量指定路径")
}

func screenshot(chrome, profile, htmlPath, pngPath string) error {
	abs, err := filepath.Abs(htmlPath)
	if err != nil {
		return err
	}
	cmd := exec.Command(chrome,
		"--headless=new",
		"--disable-gpu",
		"--hide-scrollbars",
		"--user-data-dir="+profile,
		fmt.Sprintf("--window-size=%d,%d", canvasW, canvasH),
		"--force-device-scale-factor=1",
		"--screenshot="+pngPath,
		"file://"+abs,
	)
	var stderr bytes.Buffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("chrome 截图失败: %w\n%s", err, stderr.String())
	}
	return nil
}

func parse(path string) ([][]cell, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	grid := make([][]cell, 0, rows)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	row := 0
	for sc.Scan() && row < rows {
		cells := make([]cell, cols)
		st := style{}
		col := 0
		rs := []rune(sc.Text())
		for i := 0; i < len(rs); i++ {
			r := rs[i]
			if r == 0x1b {
				// 只处理 SGR：ESC [ ... m
				j := i + 1
				if j < len(rs) && rs[j] == '[' {
					j++
					start := j
					for j < len(rs) && rs[j] != 'm' {
						j++
					}
					if j < len(rs) {
						st = applySGR(st, string(rs[start:j]))
						i = j
						continue
					}
				}
				continue
			}
			if r == '\r' {
				continue
			}
			w := runewidth.RuneWidth(r)
			if w == 0 {
				// 组合字符：并到前一个单元
				if col > 0 {
					cells[col-1].ch = r
					cells[col-1].style = st
				}
				continue
			}
			if col >= cols {
				break
			}
			cells[col] = cell{ch: r, wide: w == 2, style: st}
			if w == 2 && col+1 < cols {
				cells[col+1] = cell{cont: true, style: st}
			}
			col += w
		}
		grid = append(grid, cells)
		row++
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	for len(grid) < rows {
		grid = append(grid, make([]cell, cols))
	}
	return grid, nil
}

func applySGR(st style, params string) style {
	if params == "" {
		return style{}
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			continue
		}
		switch {
		case n == 0:
			st = style{}
		case n == 1:
			st.bold = true
		case n == 2:
			st.dim = true
		case n == 4:
			st.underline = true
		case n == 7:
			st.fg, st.bg = st.bg, st.fg
			st.hasBG = st.fg != ""
		case n >= 30 && n <= 37:
			st.fg = xterm(n - 30)
		case n == 39:
			st.fg = ""
		case n >= 40 && n <= 47:
			st.bg = xterm(n - 40)
			st.hasBG = true
		case n == 49:
			st.bg = ""
			st.hasBG = false
		case n >= 90 && n <= 97:
			st.fg = xterm(n - 90 + 8)
		case n >= 100 && n <= 107:
			st.bg = xterm(n - 100 + 8)
			st.hasBG = true
		case n == 38 || n == 48:
			// 38;5;n 或 38;2;r;g;b
			if i+1 >= len(parts) {
				continue
			}
			if parts[i+1] == "5" && i+2 < len(parts) {
				idx, _ := strconv.Atoi(parts[i+2])
				if n == 38 {
					st.fg = xterm(idx)
				} else {
					st.bg = xterm(idx)
					st.hasBG = true
				}
				i += 2
			} else if parts[i+1] == "2" && i+4 < len(parts) {
				r, _ := strconv.Atoi(parts[i+2])
				g, _ := strconv.Atoi(parts[i+3])
				b, _ := strconv.Atoi(parts[i+4])
				hex := fmt.Sprintf("#%02x%02x%02x", r, g, b)
				if n == 38 {
					st.fg = hex
				} else {
					st.bg = hex
					st.hasBG = true
				}
				i += 4
			}
		}
	}
	return st
}

func xterm(n int) string {
	if n < 0 || n > 255 {
		return ""
	}
	base := [16]string{
		"#000000", "#800000", "#008000", "#808000", "#000080", "#800080", "#008080", "#c0c0c0",
		"#808080", "#ff0000", "#00ff00", "#ffff00", "#0000ff", "#ff00ff", "#00ffff", "#ffffff",
	}
	if n < 16 {
		return base[n]
	}
	if n < 232 {
		n -= 16
		levels := [6]int{0, 95, 135, 175, 215, 255}
		return fmt.Sprintf("#%02x%02x%02x", levels[n/36], levels[(n/6)%6], levels[n%6])
	}
	v := 8 + (n-232)*10
	return fmt.Sprintf("#%02x%02x%02x", v, v, v)
}

func htmlPage(grid [][]cell, font string) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset="utf-8"><style>
html,body{margin:0;padding:0;background:` + bgColor + `}
#term{position:relative;width:803px;height:640px;overflow:hidden;background:` + bgColor + `;color:` + defaultFG + `}
.c{position:absolute;font-family:"` + html.EscapeString(font) + `","PingFang SC","Apple Color Emoji",monospace;font-variant-emoji:text;`)
	b.WriteString(fmt.Sprintf("font-size:%.3fpx;line-height:%.3fpx;height:%.3fpx;white-space:pre;", fontSize, lineH, lineH))
	b.WriteString(`}
.emoji{background-image:url("` + boltDataURI + `");background-repeat:no-repeat;background-size:9px 16px;background-position:center 4px;}
</style><div id="term">`)
	// 背景按连续区间绘制，避免逐字符背景之间出现 1px 接缝。
	for r, row := range grid {
		for c := 0; c < cols; {
			st := row[c].style
			if !st.hasBG {
				c++
				continue
			}
			start := c
			for c < cols && row[c].style.hasBG && row[c].style.bg == st.bg {
				c++
			}
			left := padLeft + float64(start)*cellW
			top := padTop + float64(r)*lineH
			width := float64(c-start) * cellW
			b.WriteString(fmt.Sprintf(`<span class="c" style="left:%.3fpx;top:%.3fpx;width:%.3fpx;background:%s;"></span>`, left, top, width, st.bg))
		}
	}
	for r, row := range grid {
		for c, cl := range row {
			if cl.cont || cl.ch == 0 {
				continue
			}
			left := padLeft + float64(c)*cellW
			top := padTop + float64(r)*lineH
			w := cellW
			align := "left"
			if cl.wide {
				w = cellW * 2
				align = "center"
			}
			css := fmt.Sprintf("left:%.3fpx;top:%.3fpx;width:%.3fpx;text-align:%s;", left, top, w, align)
			if cl.ch == 0x26A1 {
				// ⚡ 使用与旧截图一致的 9x16 Fluent Emoji，不依赖系统 emoji 字体。
				b.WriteString(fmt.Sprintf(`<span class="c emoji" style="left:%.3fpx;top:%.3fpx;width:%.3fpx;"></span>`, left, top, w))
				continue
			}
			if cl.ch >= 0x1F000 {
				// 其余真 emoji 强制彩色呈现；符号（☑ 等）保持单色文字样式。
				css += "font-family:'Apple Color Emoji',sans-serif;font-variant-emoji:emoji;"
			} else if cl.ch == 0x2610 || cl.ch == 0x2611 {
				// 复选框符号在 16px 下偏小，放大到与旧截图一致的 12px 左右。
				css += "font-size:20px;"
			}
			if cl.style.fg != "" {
				css += "color:" + cl.style.fg + ";"
			}
			if cl.style.bold {
				css += "font-weight:700;"
			}
			if cl.style.dim {
				css += "opacity:.55;"
			}
			if cl.style.underline {
				css += "text-decoration:underline;"
			}
			b.WriteString(`<span class="c" style="` + css + `">` + html.EscapeString(string(cl.ch)) + `</span>`)
		}
	}
	b.WriteString(`</div>`)
	return b.String()
}
