package net

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Progress 是测速过程中的进度快照
type Progress struct {
	Total       int64
	Current     int64
	Start       time.Time
	SampleStart time.Time // 本次采样起点
	SampleBytes int64     // 本次采样新增字节
	Done        bool
	Workers     int    // 实际生效线程数
	Err         error  // 整体错误（探测失败/分块全失败时非 nil）
	Note        string // 降级原因等说明（如"服务器不支持分块"）
}

// Speedtest 下载 url（不落盘），tickMs 周期发送 Progress 到 ch，直到完成或 ctx 取消。
// workers 指定并发线程数；当 workers<=1 或服务器不支持 Range 时降级为单线程。
// 退出时 close(ch)。
func Speedtest(ctx context.Context, url string, tickMs int, workers int, ch chan<- Progress) {
	defer close(ch)
	start := time.Now()

	if workers < 1 {
		workers = 1
	}

	total, rangeOK, err := probe(url)
	if err != nil {
		ch <- Progress{Start: start, Done: true, Err: err, Workers: 0}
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
		speedtestSingle(ctx, url, tickMs, total, start, ch)
		return
	}
	speedtestMulti(ctx, url, tickMs, total, workers, start, ch)
}

// probe 用 GET + Range: bytes=0-0 探测总大小和是否支持分块。
// 这样兼容 HEAD 返回 405 的接口（如 mihoyo download_porter）。
func probe(url string) (total int64, rangeOK bool, err error) {
	c := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.Do(req)
	if err != nil {
		return 0, false, err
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

// speedtestSingle 单线程流式读
func speedtestSingle(ctx context.Context, url string, tickMs int, total int64, start time.Time, ch chan<- Progress) {
	client := &http.Client{}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		ch <- Progress{Start: start, Done: true, Err: err, Workers: 1}
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := client.Do(req)
	if err != nil {
		ch <- Progress{Start: start, Done: true, Err: err, Workers: 1}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		ch <- Progress{Start: start, Done: true, Err: fmt.Errorf("HTTP %d", resp.StatusCode), Workers: 1}
		return
	}
	if total <= 0 {
		total = resp.ContentLength
	}

	reader := &countingReader{src: resp.Body}
	ticker := time.NewTicker(time.Duration(tickMs) * time.Millisecond)
	defer ticker.Stop()

	sampleStart := start
	sampleBytes := int64(0)

	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, reader)
		close(done)
	}()

	snap := func() Progress {
		now := time.Now()
		cur := reader.n
		delta := cur - sampleBytes
		p := Progress{
			Total:       total,
			Current:     cur,
			Start:       start,
			SampleStart: sampleStart,
			SampleBytes: delta,
			Workers:     1,
		}
		sampleStart = now
		sampleBytes = cur
		return p
	}

	for {
		select {
		case <-ctx.Done():
			ch <- Progress{Total: total, Current: reader.n, Start: start, SampleStart: sampleStart, SampleBytes: reader.n - sampleBytes, Done: true, Workers: 1}
			return
		case <-done:
			ch <- Progress{Total: total, Current: reader.n, Start: start, SampleStart: sampleStart, SampleBytes: reader.n - sampleBytes, Done: true, Workers: 1}
			return
		case <-ticker.C:
			ch <- snap()
		}
	}
}

// speedtestMulti 多线程 Range 并发读
func speedtestMulti(ctx context.Context, url string, tickMs int, total int64, workers int, start time.Time, ch chan<- Progress) {
	var cur atomic.Int64
	// 预扣 sampleStart/sampleBytes
	var sampleMu sync.Mutex
	sampleStart := start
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
			errs[idx] = downloadChunk(ctx, url, from, to, &cur)
		}(int64(i), startByte, endByte)
	}

	ticker := time.NewTicker(time.Duration(tickMs) * time.Millisecond)
	defer ticker.Stop()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	snap := func() Progress {
		now := time.Now()
		c := cur.Load()
		sampleMu.Lock()
		delta := c - sampleBytes
		ss := sampleStart
		sampleStart = now
		sampleBytes = c
		sampleMu.Unlock()
		return Progress{
			Total:       total,
			Current:     c,
			Start:       start,
			SampleStart: ss,
			SampleBytes: delta,
			Workers:     workers,
		}
	}

	finish := func() Progress {
		c := cur.Load()
		sampleMu.Lock()
		sb := c - sampleBytes
		ss := sampleStart
		sampleMu.Unlock()
		return Progress{
			Total:       total,
			Current:     c,
			Start:       start,
			SampleStart: ss,
			SampleBytes: sb,
			Done:        true,
			Workers:     workers,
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
func downloadChunk(ctx context.Context, url string, from, to int64, cur *atomic.Int64) error {
	client := &http.Client{}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, to))
	req.Header.Set("User-Agent", "Mozilla/5.0")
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
	src io.Reader
	n   int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.src.Read(p)
	c.n += int64(n)
	return n, err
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

// Elapsed 返回从开始到现在经过的时间
func (p Progress) Elapsed() time.Duration {
	if p.Start.IsZero() {
		return 0
	}
	return time.Since(p.Start)
}

// LastSampleDur 返回距上一次采样的时间间隔
func (p Progress) LastSampleDur() time.Duration {
	if p.SampleStart.IsZero() {
		return 0
	}
	return time.Since(p.SampleStart)
}