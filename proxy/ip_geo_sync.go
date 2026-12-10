package proxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultIPGeoDatabaseURL 是 IP 归属地 IPv4 XDB 数据的默认下载地址。数据不随
// 源码和发行包分发，由管理员在系统设置里按需下载。
const DefaultIPGeoDatabaseURL = "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb"

// IPGeoDatabaseMaxBytes 限制下载体积；当前 IPv4 数据约 11 MB。
const IPGeoDatabaseMaxBytes = 64 << 20

// FetchIPGeoDatabase 下载 XDB 数据。调用方必须自行校验格式后再使用。
func FetchIPGeoDatabase(ctx context.Context, sourceURL, proxyURL string) ([]byte, error) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		sourceURL = DefaultIPGeoDatabaseURL
	}
	parsed, err := url.Parse(sourceURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("下载地址必须是 http(s) URL")
	}

	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build ip geo request: %w", err)
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("User-Agent", "codex2api")

	client, closeClient := newVersionSyncClient(sourceURL, GithubProxyOrDefault(sourceURL, proxyURL), 3*time.Minute)
	defer closeClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ip geo request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("ip geo upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, IPGeoDatabaseMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read ip geo response: %w", err)
	}
	if len(body) > IPGeoDatabaseMaxBytes {
		return nil, fmt.Errorf("IP 归属地数据超过 %d 字节上限", IPGeoDatabaseMaxBytes)
	}
	return body, nil
}
