package net

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Progress 是测速过程中的进度快照
type Progress struct {
	Total         int64
	Current       int64
	Start         time.Time // 整体开始（含代理检测、探测、建连）
	DownloadStart time.Time // 收到首个下载字节的时刻；平均速度/下载时间从这里起算
	SampleStart   time.Time // 本次采样起点
	SampleBytes   int64     // 本次采样新增字节
	Done          bool
	Workers       int    // 实际生效线程数
	Err           error  // 整体错误（探测失败/分块全失败时非 nil）
	Note          string // 降级原因等说明（如"服务器不支持分块"）
	Resolved      string // 实际下载地址（JSON 接口源解析后的地址，其余等于 URL）
	Proxy         string // 实际连接方式（"直连" 或 "代理 host:port"）
}

// Target 是一次测速的目标。
// URL 通常是可直接下载的直链；当 JSONKey 非空时，URL 是返回 JSON 的更新接口，
// JSONKey 指定 JSON 对象里承载真实下载地址的字段（如更新接口返回 {"url": "..."}）。
// Referer 可选，部分 CDN（如 Cloudflare 测速接口）会校验来源页。
type Target struct {
	URL     string
	JSONKey string
	Referer string
}

// newSpeedRequest 构造测速请求，统一带上 User-Agent 和可选的 Referer。
func newSpeedRequest(ctx context.Context, url, referer string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	// 测速按网络字节计，禁用透明压缩，避免把解压后的字节算成下载量。
	req.Header.Set("Accept-Encoding", "identity")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	return req, nil
}

// Speedtest 下载 target（不落盘），tickMs 周期发送 Progress 到 ch，直到完成或 ctx 取消。
// workers 指定并发线程数；当 workers<=1 或服务器不支持 Range 时降级为单线程。
// proxy 指定连接方式：ProxyModeDirect 始终直连；ProxyModeSystem 且未解析时，
// 按实际 URL 的主机检测系统代理（失败则直连）。退出时 close(ch)。
func Speedtest(ctx context.Context, target Target, tickMs int, workers int, proxy ProxyConfig, ch chan<- Progress) {
	defer close(ch)
	start := time.Now()

	if workers < 1 {
		workers = 1
	}

	// 先发一条 0 进度，让界面立刻进入"连接中"状态并开始显示连接耗时；
	// 后续真正的下载进度会带上 DownloadStart。
	ch <- Progress{Start: start}

	// 未解析的系统代理按实际 URL 检测，避免 NO_PROXY 等规则因源而异时判断错误。
	autoProxy := proxy.Mode == ProxyModeSystem && !proxy.Resolved
	if autoProxy {
		proxy, _ = ProxyForURL(ctx, target.URL, ProxyModeSystem)
	}
	client := newSpeedClient(proxy)
	defer client.CloseIdleConnections()
	label := proxyLabel(proxy)

	url := target.URL
	if target.JSONKey != "" {
		u, err := resolveURL(ctx, client, target.URL, target.JSONKey, target.Referer)
		if err != nil {
			ch <- Progress{Start: start, Done: true, Err: fmt.Errorf("解析下载地址失败: %w", err), Proxy: label}
			return
		}
		url = u
		if autoProxy {
			// JSON 源的真实下载地址可能在另一台主机上，按最终地址重新判断代理。
			client.CloseIdleConnections()
			proxy, _ = ProxyForURL(ctx, url, ProxyModeSystem)
			client = newSpeedClient(proxy)
			defer client.CloseIdleConnections()
			label = proxyLabel(proxy)
		}
	}

	total, rangeOK, err := probe(ctx, client, url, target.Referer)
	if err != nil {
		ch <- Progress{Start: start, Done: true, Err: err, Workers: 0, Resolved: url, Proxy: label}
		return
	}
	if total <= 0 {
		// 未知总大小，无法分块，只能单线程流读
		workers = 1
	}
	if workers > 1 && (!rangeOK || total <= 0) {
		workers = 1
	}

	if workers == 1 {
		speedtestSingle(ctx, client, url, tickMs, total, start, label, target.Referer, ch)
		return
	}
	speedtestMulti(ctx, client, url, tickMs, total, workers, start, label, target.Referer, ch)
}

// newSpeedClient 构造测速用 HTTP 客户端。所有连接（含 HTTPS 的 CONNECT 隧道）
// 统一走 DialTCP，从而复用系统代理检测与 HTTP CONNECT / SOCKS5 支持。
func newSpeedClient(proxy ProxyConfig) *http.Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (stdnet.Conn, error) {
			// 代理隧道建立可能挂住，单独限时；成功后 DialTCP 会清掉连接 deadline。
			dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			conn, _, err := DialTCP(dialCtx, addr, proxy)
			return conn, err
		},
		TLSHandshakeTimeout: 10 * time.Second,
		// 测速是持续的大流量顺序读，复用连接没有收益；关闭 keep-alive
		// 也避免测速结束后残留空闲连接。
		DisableKeepAlives: true,
	}
	return &http.Client{Transport: transport}
}

func proxyLabel(config ProxyConfig) string {
	if config.Mode == ProxyModeDirect || config.URL == "" {
		return "直连"
	}
	return "代理 " + ProxyDisplay(config)
}

// probe 用 GET + Range: bytes=0-1 探测总大小和是否支持分块。
// 这样兼容 HEAD 返回 405、只认 GET 的接口（如 download_porter）；
// 某些 CDN 会忽略单字节的 bytes=0-0，却能正确处理常规 Range 请求。
// client 上临时套 30s 超时兜底挂死的连接，ctx 用于让用户取消能立刻中断探测。
func probe(ctx context.Context, client *http.Client, url, referer string) (total int64, rangeOK bool, err error) {
	c := *client
	c.Timeout = 30 * time.Second
	req, err := newSpeedRequest(ctx, url, referer)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("Range", "bytes=0-1")
	resp, err := c.Do(req)
	if err != nil {
		return 0, false, err
	}
	// 少数 CDN（如 Cloudflare 的测速接口）直接拒绝带 Range 的请求；
	// Vultr 的测速节点在部分网络下对 Range 请求返回 503，但普通 GET 正常。
	// 回退到普通 GET 探测大小，后续自动降级为单线程。
	if resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusMethodNotAllowed ||
		resp.StatusCode == http.StatusRequestedRangeNotSatisfiable ||
		resp.StatusCode == http.StatusServiceUnavailable {
		resp.Body.Close()
		return probeWithoutRange(ctx, &c, url, referer)
	}
	defer resp.Body.Close()
	// 非成功状态视为探测失败
	if resp.StatusCode >= 400 {
		return 0, false, fmt.Errorf("探测失败: HTTP %d", resp.StatusCode)
	}
	// 许多 CDN 对 Range 请求若支持则返回 206，否则可能返回 200（忽略 Range）
	if resp.StatusCode == http.StatusPartialContent {
		rangeOK = true
		if cr := resp.Header.Get("Content-Range"); cr != "" {
			// bytes 0-0/12345678
			if idx := strings.LastIndexByte(cr, '/'); idx >= 0 {
				if n, e := strconv.ParseInt(cr[idx+1:], 10, 64); e == nil {
					total = n
				}
			}
		}
		// 部分服务器 Content-Range 缺失，回退 ContentLength*? 不可靠，保持 total=0
		return total, rangeOK, nil
	}
	// 200 或其他 2xx：服务器忽略 Range
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	// accept-ranges 头虽然存在但不一定真支持 Range GET，保守起见
	// 只有 206 才认定真正可分块
	return total, false, nil
}

// probeWithoutRange 在服务器拒绝 Range 请求时，用普通 GET 探测 Content-Length。
// 这种情况无法分块，调用方会降级为单线程。
func probeWithoutRange(ctx context.Context, client *http.Client, url, referer string) (int64, bool, error) {
	req, err := newSpeedRequest(ctx, url, referer)
	if err != nil {
		return 0, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, false, fmt.Errorf("探测失败: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > 0 {
		return resp.ContentLength, false, nil
	}
	return 0, false, nil
}

// resolveURL 请求返回 JSON 的更新接口，取出 key 字段里的下载地址。
func resolveURL(ctx context.Context, client *http.Client, apiURL, key, referer string) (string, error) {
	req, err := newSpeedRequest(ctx, apiURL, referer)
	if err != nil {
		return "", err
	}
	c := *client
	c.Timeout = 15 * time.Second
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// 更新接口的响应很小，限读 1 MiB 防意外大响应
	var body map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("解析 JSON 失败: %w", err)
	}
	raw, ok := body[key].(string)
	if !ok || raw == "" {
		return "", fmt.Errorf("JSON 里 %q 字段缺失或为空", key)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("下载地址无法解析: %w", err)
	}
	// 相对路径交给 probe 只会在下载阶段暴露出误导性的 HTTP 状态错误，这里提前拦掉
	if !u.IsAbs() {
		return "", fmt.Errorf("下载地址不是绝对 URL: %q", raw)
	}
	return raw, nil
}

// speedtestSingle 单线程流式读
func speedtestSingle(ctx context.Context, client *http.Client, url string, tickMs int, total int64, start time.Time, label, referer string, ch chan<- Progress) {
	req, err := newSpeedRequest(ctx, url, referer)
	if err != nil {
		ch <- Progress{Start: start, Done: true, Err: err, Workers: 1, Resolved: url, Proxy: label}
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		ch <- Progress{Start: start, Done: true, Err: err, Workers: 1, Resolved: url, Proxy: label}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		ch <- Progress{Start: start, Done: true, Err: fmt.Errorf("HTTP %d", resp.StatusCode), Workers: 1, Resolved: url, Proxy: label}
		return
	}
	if total <= 0 {
		total = resp.ContentLength
	}

	reader := &countingReader{src: resp.Body}
	ticker := time.NewTicker(time.Duration(tickMs) * time.Millisecond)
	defer ticker.Stop()

	// 首个字节到达前不开始采样，避免把建连时间摊进瞬时/平均速度。
	sampleStart := time.Time{}
	sampleBytes := int64(0)

	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, reader)
		close(done)
	}()

	snap := func() Progress {
		now := time.Now()
		cur := reader.n.Load()
		downloadStart := reader.downloadStart()
		if sampleStart.IsZero() && !downloadStart.IsZero() {
			sampleStart = downloadStart
		}
		delta := cur - sampleBytes
		p := Progress{
			Total:         total,
			Current:       cur,
			Start:         start,
			DownloadStart: downloadStart,
			SampleStart:   sampleStart,
			SampleBytes:   delta,
			Workers:       1,
			Resolved:      url,
			Proxy:         label,
		}
		sampleStart = now
		sampleBytes = cur
		return p
	}

	finish := func() Progress {
		cur := reader.n.Load()
		downloadStart := reader.downloadStart()
		sample := sampleStart
		if sample.IsZero() && !downloadStart.IsZero() {
			sample = downloadStart
		}
		return Progress{
			Total:         total,
			Current:       cur,
			Start:         start,
			DownloadStart: downloadStart,
			SampleStart:   sample,
			SampleBytes:   cur - sampleBytes,
			Done:          true,
			Workers:       1,
			Resolved:      url,
			Proxy:         label,
		}
	}

	for {
		select {
		case <-ctx.Done():
			ch <- finish()
			return
		case <-done:
			ch <- finish()
			return
		case <-ticker.C:
			ch <- snap()
		}
	}
}

// speedtestMulti 多线程 Range 并发读
func speedtestMulti(ctx context.Context, client *http.Client, url string, tickMs int, total int64, workers int, start time.Time, label, referer string, ch chan<- Progress) {
	var cur atomic.Int64
	var firstByte atomic.Int64 // UnixNano，任一分块收到首字节的时刻
	// 预扣 sampleStart/sampleBytes
	var sampleMu sync.Mutex
	sampleStart := time.Time{}
	sampleBytes := int64(0)

	chunk := total / int64(workers)
	// 余数分给前面的块
	remaining := total - chunk*int64(workers)

	var wg sync.WaitGroup
	errs := make([]error, workers)

	rangeOK := true
	_ = rangeOK

	for i := 0; i < workers; i++ {
		startByte := int64(i) * chunk
		endByte := startByte + chunk - 1
		if i == workers-1 {
			endByte += remaining
		}
		wg.Add(1)
		go func(idx, from, to int64) {
			defer wg.Done()
			errs[idx] = downloadChunk(ctx, client, url, from, to, &cur, &firstByte, referer)
		}(int64(i), startByte, endByte)
	}

	ticker := time.NewTicker(time.Duration(tickMs) * time.Millisecond)
	defer ticker.Stop()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	downloadStart := func() time.Time {
		ns := firstByte.Load()
		if ns == 0 {
			return time.Time{}
		}
		return time.Unix(0, ns)
	}

	snap := func() Progress {
		now := time.Now()
		c := cur.Load()
		ds := downloadStart()
		sampleMu.Lock()
		if sampleStart.IsZero() && !ds.IsZero() {
			sampleStart = ds
		}
		delta := c - sampleBytes
		ss := sampleStart
		sampleStart = now
		sampleBytes = c
		sampleMu.Unlock()
		return Progress{
			Total:         total,
			Current:       c,
			Start:         start,
			DownloadStart: ds,
			SampleStart:   ss,
			SampleBytes:   delta,
			Workers:       workers,
			Resolved:      url,
			Proxy:         label,
		}
	}

	finish := func() Progress {
		c := cur.Load()
		ds := downloadStart()
		sampleMu.Lock()
		if sampleStart.IsZero() && !ds.IsZero() {
			sampleStart = ds
		}
		sb := c - sampleBytes
		ss := sampleStart
		sampleMu.Unlock()
		return Progress{
			Total:         total,
			Current:       c,
			Start:         start,
			DownloadStart: ds,
			SampleStart:   ss,
			SampleBytes:   sb,
			Done:          true,
			Workers:       workers,
			Resolved:      url,
			Proxy:         label,
		}
	}

	for {
		select {
		case <-ctx.Done():
			ch <- finish()
			return
		case <-done:
			p := finish()
			// 检查是否有分块失败
			var errAll error
			for _, e := range errs {
				if e != nil {
					if errAll == nil {
						errAll = e
					}
					// 把第一个错误记上
					break
				}
			}
			if errAll != nil && p.Current < p.Total {
				p.Err = errAll
			}
			ch <- p
			return
		case <-ticker.C:
			ch <- snap()
		}
	}
}

// downloadChunk 下载 [from,to] 字节范围，读到 io.Discard，把累计字节加到 cur
func downloadChunk(ctx context.Context, client *http.Client, url string, from, to int64, cur, firstByte *atomic.Int64, referer string) error {
	req, err := newSpeedRequest(ctx, url, referer)
	if err != nil {
		return err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("分块请求非 206: %d", resp.StatusCode)
	}
	buf := make([]byte, 64*1024)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		n, err := resp.Body.Read(buf)
		if n > 0 {
			cur.Add(int64(n))
			firstByte.CompareAndSwap(0, time.Now().UnixNano())
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type countingReader struct {
	src       io.Reader
	n         atomic.Int64
	firstRead atomic.Int64 // UnixNano，首个非空 Read 的时刻
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.src.Read(p)
	if n > 0 {
		c.n.Add(int64(n))
		c.firstRead.CompareAndSwap(0, time.Now().UnixNano())
	}
	return n, err
}

func (c *countingReader) downloadStart() time.Time {
	ns := c.firstRead.Load()
	if ns == 0 {
		return time.Time{}
	}
	return time.Unix(0, ns)
}

// FmtBytes 将字节数格式化为人类可读单位
func FmtBytes(n float64) string {
	for _, u := range []string{"B", "KB", "MB", "GB", "TB"} {
		if n < 1024 {
			return fmt.Sprintf("%.2f %s", n, u)
		}
		n /= 1024
	}
	return fmt.Sprintf("%.2f PB", n)
}

func FmtSpeed(bps float64) string {
	return FmtBytes(bps) + "/s"
}

func FmtTime(s float64) string {
	if s < 0 {
		return "--:--:--"
	}
	sec := int(s)
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec%3600/60, sec%60)
}

// Elapsed 返回从正式开始下载（收到首字节）到现在的时间。
// 尚未收到首字节时返回 0，避免把代理检测/探测/建连时间算进平均速度。
func (p Progress) Elapsed() time.Duration {
	if p.DownloadStart.IsZero() {
		return 0
	}
	return time.Since(p.DownloadStart)
}

// ConnectTime 返回从整体开始到收到首个下载字节的时间（建连+探测+首字节）。
// 尚未开始下载时返回从整体开始到现在的时间，便于界面实时显示连接耗时。
func (p Progress) ConnectTime() time.Duration {
	if p.Start.IsZero() {
		return 0
	}
	if p.DownloadStart.IsZero() {
		return time.Since(p.Start)
	}
	return p.DownloadStart.Sub(p.Start)
}

// LastSampleDur 返回距上一次采样的时间间隔
func (p Progress) LastSampleDur() time.Duration {
	if p.SampleStart.IsZero() {
		return 0
	}
	return time.Since(p.SampleStart)
}
