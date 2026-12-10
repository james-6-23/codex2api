package admin

import (
	_ "embed"
	"fmt"
	"log"
	"net/netip"
	"strings"
	"sync"

	"github.com/codex2api/database"
	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

//go:embed geodata/ip2region_v4.xdb
var usageGeoData []byte

type usageGeoResolver struct {
	mu       sync.Mutex
	searcher *xdb.Searcher
}

var getUsageGeoResolver = sync.OnceValue(func() *usageGeoResolver {
	resolver, err := newUsageGeoResolver(usageGeoData)
	if err != nil {
		log.Printf("初始化使用日志 IP 归属地失败，保留原始 IP 展示: %v", err)
		return nil
	}
	return resolver
})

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
	return &usageGeoResolver{searcher: searcher}, nil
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

func enrichUsageLogLocations(logs []*database.UsageLog) {
	if len(logs) == 0 {
		return
	}
	resolver := getUsageGeoResolver()
	if resolver == nil {
		return
	}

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
