package net

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	updateRepo           = "MagmaBlock/netmon"
	latestReleaseURL     = "https://api.github.com/repos/" + updateRepo + "/releases/latest"
	updateRequestTimeout = 8 * time.Second
)

// UpdateInfo 描述一次可用的新版本。
type UpdateInfo struct {
	Current string
	Latest  string
	URL     string
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

// IsReleaseVersion 报告版本号是否可用于与 GitHub Release 标签比较。
func IsReleaseVersion(v string) bool {
	_, ok := parseVersion(v)
	return ok
}

// CheckUpdate 请求 GitHub 最新 Release 并与当前版本比较。
// 当前版本不是发布版本（如 dev）或没有更新时返回 nil, nil。
func CheckUpdate(ctx context.Context, current string) (*UpdateInfo, error) {
	if !IsReleaseVersion(current) {
		return nil, nil
	}
	return checkUpdate(ctx, latestReleaseURL, current)
}

func checkUpdate(ctx context.Context, endpoint, current string) (*UpdateInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, updateRequestTimeout)
	defer cancel()

	proxy, err := ProxyForURL(ctx, endpoint, ProxyModeSystem)
	if err != nil {
		// 与工具其它网络功能一致：代理检测失败时按直连继续。
		proxy = ProxyConfig{Mode: ProxyModeSystem, Resolved: true}
	}
	return fetchLatestRelease(ctx, newUpdateClient(proxy), endpoint, current)
}

// newUpdateClient 构造更新检测用 HTTP 客户端，与测速共用同一套代理拨号逻辑。
func newUpdateClient(proxy ProxyConfig) *http.Client {
	return newProxyHTTPClient(proxy, updateRequestTimeout, updateRequestTimeout)
}

func fetchLatestRelease(ctx context.Context, client *http.Client, endpoint, current string) (*UpdateInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "netmon")
	if token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 GitHub 更新信息失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API 返回 %s", resp.Status)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析 GitHub 更新信息失败: %w", err)
	}
	tag := strings.TrimSpace(rel.TagName)
	if !IsReleaseVersion(tag) {
		return nil, fmt.Errorf("GitHub Release 标签格式无效: %q", tag)
	}
	current = strings.TrimSpace(current)
	if compareVersions(tag, current) <= 0 {
		return nil, nil
	}
	return &UpdateInfo{
		Current: current,
		Latest:  tag,
		URL:     releasePageURL(rel.HTMLURL, tag),
	}, nil
}

func releasePageURL(raw, tag string) string {
	prefix := "https://github.com/" + updateRepo + "/releases/"
	if strings.HasPrefix(raw, prefix) && !strings.ContainsAny(raw, " \t\r\n") {
		return raw
	}
	return "https://github.com/" + updateRepo + "/releases/tag/" + url.PathEscape(tag)
}

type version struct {
	core []int
	pre  []string
}

func parseVersion(s string) (version, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return version{}, false
	}
	if s[0] == 'v' || s[0] == 'V' {
		s = s[1:]
	}
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	var pre []string
	if i := strings.IndexByte(s, '-'); i >= 0 {
		preStr := s[i+1:]
		s = s[:i]
		if preStr == "" {
			return version{}, false
		}
		for _, id := range strings.Split(preStr, ".") {
			if !isVersionIdentifier(id) {
				return version{}, false
			}
		}
		pre = strings.Split(preStr, ".")
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 {
		return version{}, false
	}
	core := make([]int, 0, len(parts))
	for _, p := range parts {
		if !isDigits(p) {
			return version{}, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return version{}, false
		}
		core = append(core, n)
	}
	return version{core: core, pre: pre}, true
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isVersionIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '-' {
			continue
		}
		return false
	}
	return true
}

func compareVersions(a, b string) int {
	va, oka := parseVersion(a)
	vb, okb := parseVersion(b)
	if !oka || !okb {
		return strings.Compare(a, b)
	}
	n := len(va.core)
	if len(vb.core) > n {
		n = len(vb.core)
	}
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(va.core) {
			x = va.core[i]
		}
		if i < len(vb.core) {
			y = vb.core[i]
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	if len(va.pre) == 0 && len(vb.pre) == 0 {
		return 0
	}
	if len(va.pre) == 0 {
		return 1
	}
	if len(vb.pre) == 0 {
		return -1
	}
	m := len(va.pre)
	if len(vb.pre) < m {
		m = len(vb.pre)
	}
	for i := 0; i < m; i++ {
		x, y := va.pre[i], vb.pre[i]
		if x == y {
			continue
		}
		xNum, yNum := isDigits(x), isDigits(y)
		switch {
		case xNum && yNum:
			return cmpNumeric(x, y)
		case xNum:
			return -1
		case yNum:
			return 1
		default:
			return strings.Compare(x, y)
		}
	}
	if len(va.pre) < len(vb.pre) {
		return -1
	}
	if len(va.pre) > len(vb.pre) {
		return 1
	}
	return 0
}

func cmpNumeric(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}
