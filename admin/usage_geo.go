package admin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/codex2api/database"
	"github.com/codex2api/proxy"
	"github.com/gin-gonic/gin"
	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

// IP 归属地数据不随源码分发：管理员在系统设置里下载，数据存进数据库（多副本共享），
// 各副本按版本号懒加载到内存。未安装时使用日志只展示原始 IP。

type usageGeoResolver struct {
	mu        sync.Mutex
	searcher  *xdb.Searcher
	createdAt int64
}

func newUsageGeoResolver(data []byte) (*usageGeoResolver, error) {
	header, err := xdb.LoadHeaderFromBuff(data)
	if err != nil {
		return nil, fmt.Errorf("read usage geo header: %w", err)
	}
	version, err := xdb.VersionFromHeader(header)
	if err != nil {
		return nil, fmt.Errorf("read usage geo version: %w", err)
	}
	if version.Id != xdb.IPv4VersionNo || header.IndexPolicy != xdb.VectorIndexPolicy ||
		(header.Version == xdb.Structure30 && header.RuntimePtrBytes != 4) {
		return nil, fmt.Errorf("unsupported usage geo database: %s", header)
	}
	searcher, err := xdb.NewWithBuffer(version, data)
	if err != nil {
		return nil, fmt.Errorf("create usage geo searcher: %w", err)
	}
	return &usageGeoResolver{searcher: searcher, createdAt: int64(header.CreatedAt)}, nil
}

func (r *usageGeoResolver) resolve(ip string) (string, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() ||
		addr.IsPrivate() || addr.IsLinkLocalUnicast() {
		return "", nil
	}

	// 内存查询仍会修改 Searcher.ioCount，必须串行访问共享实例。
	r.mu.Lock()
	raw, err := r.searcher.Search(addr.AsSlice())
	r.mu.Unlock()
	if err != nil {
		return "", fmt.Errorf("lookup usage geo: %w", err)
	}
	return formatUsageIPLocation(raw), nil
}

func formatUsageIPLocation(raw string) string {
	parts := strings.Split(raw, "|")
	if len(parts) < 3 || parts[0] == "" || parts[0] == "0" || parts[0] == "Reserved" {
		return ""
	}
	if parts[2] == "" || parts[2] == "0" {
		return parts[0]
	}
	return parts[0] + "·" + parts[2]
}

// usageGeoCache 缓存当前副本已加载的数据；revision 变化（其他副本更新/删除）时重载。
var usageGeoCache struct {
	mu       sync.Mutex
	revision string
	resolver *usageGeoResolver
	failed   string // 加载失败的 revision，避免每次请求都重新读取 11 MB 数据
}

func setUsageGeoCache(revision string, resolver *usageGeoResolver) {
	usageGeoCache.mu.Lock()
	defer usageGeoCache.mu.Unlock()
	usageGeoCache.revision, usageGeoCache.resolver, usageGeoCache.failed = revision, resolver, ""
}

func (h *Handler) usageGeoResolver(ctx context.Context) *usageGeoResolver {
	if h == nil || h.db == nil {
		return nil
	}
	revision, err := h.db.GetIPGeoRevision(ctx)
	if err != nil || revision == "" {
		return nil
	}
	usageGeoCache.mu.Lock()
	defer usageGeoCache.mu.Unlock()
	if usageGeoCache.revision == revision && usageGeoCache.resolver != nil {
		return usageGeoCache.resolver
	}
	if usageGeoCache.failed == revision {
		return nil
	}
	row, err := h.db.GetIPGeoDatabase(ctx, true)
	if err != nil || row == nil {
		return nil
	}
	resolver, err := newUsageGeoResolver(row.Data)
	if err != nil {
		log.Printf("加载 IP 归属地数据失败，保留原始 IP 展示: %v", err)
		usageGeoCache.failed = row.Revision
		return nil
	}
	usageGeoCache.revision, usageGeoCache.resolver, usageGeoCache.failed = row.Revision, resolver, ""
	return resolver
}

func (h *Handler) enrichUsageLogLocations(ctx context.Context, logs []*database.UsageLog) {
	if len(logs) == 0 {
		return
	}
	resolver := h.usageGeoResolver(ctx)
	if resolver == nil {
		return
	}
	enrichUsageLogLocationsWith(resolver, logs)
}

func enrichUsageLogLocationsWith(resolver *usageGeoResolver, logs []*database.UsageLog) {
	locations := make(map[string]string, len(logs))
	var lookupErr error
	for _, row := range logs {
		location, ok := locations[row.ClientIP]
		if !ok {
			var err error
			location, err = resolver.resolve(row.ClientIP)
			if err != nil {
				lookupErr = err
			}
			locations[row.ClientIP] = location
		}
		row.ClientIPLocation = location
	}
	if lookupErr != nil {
		log.Printf("本次使用日志响应部分 IP 归属地解析失败，保留原始 IP 展示: %v", lookupErr)
	}
}

type ipGeoStatus struct {
	Installed   bool   `json:"installed"`
	Revision    string `json:"revision,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	CreatedAt   int64  `json:"created_at,omitempty"`
	InstalledAt string `json:"installed_at,omitempty"`
	DefaultURL  string `json:"default_url"`
}

type ipGeoUpdateResponse struct {
	ipGeoStatus
	Updated bool   `json:"updated"`
	Message string `json:"message"`
}

func (h *Handler) ipGeoStatus(ctx context.Context) (ipGeoStatus, error) {
	status := ipGeoStatus{DefaultURL: proxy.DefaultIPGeoDatabaseURL}
	row, err := h.db.GetIPGeoDatabase(ctx, false)
	if err != nil || row == nil {
		return status, err
	}
	status.Installed = true
	status.Revision = row.Revision
	status.SourceURL = row.SourceURL
	status.SizeBytes = row.SizeBytes
	status.CreatedAt = row.CreatedAt
	status.InstalledAt = row.InstalledAt.UTC().Format(time.RFC3339)
	return status, nil
}

// GetIPGeoDatabase 返回 IP 归属地数据的安装状态。
//
// GET /api/admin/ip-geo
func (h *Handler) GetIPGeoDatabase(c *gin.Context) {
	if h.db == nil {
		writeError(c, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	status, err := h.ipGeoStatus(c.Request.Context())
	if err != nil {
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}

type updateIPGeoRequest struct {
	URL string `json:"url"`
}

// UpdateIPGeoDatabase 下载 IP 归属地数据并安装；内容与已安装版本相同时不写库。
//
// POST /api/admin/ip-geo/update
func (h *Handler) UpdateIPGeoDatabase(c *gin.Context) {
	if h.db == nil {
		writeError(c, http.StatusServiceUnavailable, "数据库不可用，无法保存 IP 归属地数据")
		return
	}
	var req updateIPGeoRequest
	_ = c.ShouldBindJSON(&req)
	sourceURL := strings.TrimSpace(req.URL)
	if sourceURL == "" {
		sourceURL = proxy.DefaultIPGeoDatabaseURL
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), 4*time.Minute)
	defer cancel()
	proxyURL := ""
	if h.store != nil {
		proxyURL = h.store.GetProxyURL()
	}
	data, err := proxy.FetchIPGeoDatabase(ctx, sourceURL, proxyURL)
	if err != nil {
		writeError(c, http.StatusBadGateway, "下载 IP 归属地数据失败: "+err.Error())
		return
	}
	resolver, err := newUsageGeoResolver(data)
	if err == nil {
		// 格式头合法不代表索引可用，试查一个公网地址确认数据能正常检索。
		_, err = resolver.resolve("8.8.8.8")
	}
	if err != nil {
		writeError(c, http.StatusBadGateway, "IP 归属地数据校验失败（需要 ip2region IPv4 XDB 格式）: "+err.Error())
		return
	}
	sum := sha256.Sum256(data)
	revision := hex.EncodeToString(sum[:])

	current, err := h.db.GetIPGeoRevision(ctx)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	response := ipGeoUpdateResponse{}
	if current == revision {
		response.Message = "已是最新版本"
	} else {
		err := h.db.SaveIPGeoDatabase(ctx, database.IPGeoDatabase{
			Revision: revision, SourceURL: sourceURL, CreatedAt: resolver.createdAt,
			InstalledAt: time.Now(), Data: data,
		})
		if err != nil {
			writeError(c, http.StatusInternalServerError, "保存 IP 归属地数据失败: "+err.Error())
			return
		}
		setUsageGeoCache(revision, resolver)
		response.Updated = true
		response.Message = "IP 归属地数据已更新"
		log.Printf("IP 归属地数据已安装: %s (%d 字节, 来源 %s)", revision[:12], len(data), sourceURL)
	}
	status, err := h.ipGeoStatus(ctx)
	if err != nil {
		writeInternalError(c, err)
		return
	}
	response.ipGeoStatus = status
	c.JSON(http.StatusOK, response)
}

// DeleteIPGeoDatabase 删除已安装的 IP 归属地数据，使用日志回到只展示原始 IP。
//
// DELETE /api/admin/ip-geo
func (h *Handler) DeleteIPGeoDatabase(c *gin.Context) {
	if h.db == nil {
		writeError(c, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	if err := h.db.DeleteIPGeoDatabase(c.Request.Context()); err != nil {
		writeInternalError(c, err)
		return
	}
	setUsageGeoCache("", nil)
	status, err := h.ipGeoStatus(c.Request.Context())
	if err != nil {
		writeInternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, status)
}
