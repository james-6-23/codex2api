package admin

import (
	"log"
	"os"
	"testing"

	"github.com/codex2api/database"
	"github.com/codex2api/internal/i18n"
)

// TestMain 只初始化一次 SQLite schema 模板：之后每个测试建库直接复制模板、跳过迁移，
// 把 -race 下每个测试 ~1.2s 的建库开销压到毫秒级。
func TestMain(m *testing.M) {
	// 测试断言使用源语言（简体中文）文案；固定默认语言，避免开发者环境中的 CODEX_LANG 影响结果。
	i18n.SetDefault(i18n.Source)
	cleanup, err := database.PrepareSQLiteSchemaTemplate()
	if err != nil {
		log.Printf("SQLite schema template unavailable, tests fall back to full migrations: %v", err)
		os.Exit(m.Run())
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}
