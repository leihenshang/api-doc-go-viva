package view

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// writeSecondCollection 造第二台集合（路径与 writeCollection 不同，免得路由互相盖住）。
func writeSecondCollection(t *testing.T, name, path string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "environments"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	root := "opencollection: 1.0.0\ninfo:\n  name: " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "opencollection.yml"), []byte(root), 0o644); err != nil {
		t.Fatalf("root: %v", err)
	}
	req := "info:\n  name: " + name + "请求\n  type: http\n  seq: 1\nhttp:\n  method: GET\n  url: http://example.invalid" + path + "\n"
	if err := os.WriteFile(filepath.Join(dir, name+".yml"), []byte(req), 0o644); err != nil {
		t.Fatalf("req: %v", err)
	}
	return dir
}

// 开关只作用于对应集合：开一台不影响另一台，关一台也不带走另一台。
func TestToggleMockCollectionOnlyAffectsTarget(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	other := writeSecondCollection(t, "订单", "/orders")
	m := New(col, "", nil)
	m.settings.MockAddr = "127.0.0.1:0"
	defer m.stopMock()

	m.toggleMockCollection(col.Dir, true)
	if !m.mockOn(col.Dir) {
		t.Fatal("开第一台后它应是启用状态")
	}
	if m.mockOn(other) {
		t.Fatal("开第一台不该把第二台也打开")
	}
	if !m.settings.MockEnabled {
		t.Fatal("有集合启用时总闸应为开")
	}

	m.toggleMockCollection(other, true)
	if !m.mockOn(col.Dir) || !m.mockOn(other) {
		t.Fatalf("两台都该启用：%v", m.settings.MockDirs)
	}

	m.toggleMockCollection(col.Dir, false)
	if m.mockOn(col.Dir) {
		t.Fatal("关掉的集合不该还在启用列表里")
	}
	if !m.mockOn(other) {
		t.Fatalf("关第一台不该影响第二台：%v", m.settings.MockDirs)
	}

	m.toggleMockCollection(other, false)
	if len(m.settings.MockDirs) != 0 || m.settings.MockEnabled {
		t.Fatalf("全关后应清空并停服务：dirs=%v enabled=%v", m.settings.MockDirs, m.settings.MockEnabled)
	}
	if m.mock.running {
		t.Fatal("全关后桩服务应停止")
	}
}

// 目录被删掉（或改名）后，残留的启用记录不能把服务搞挂，也不该继续注册路由。
func TestMockDirsSkipsMissingDirectory(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	gone := filepath.Join(t.TempDir(), "已经删掉的集合")
	m := New(col, "", nil)
	m.settings.MockDirs = []string{col.Dir, gone}
	m.settings.MockEnabled = true
	dirs := m.mockDirs()
	if len(dirs) != 1 || dirs[0] != col.Dir {
		t.Fatalf("不存在的目录应被跳过：%v", dirs)
	}
}

// 弹窗列表：当前打开的在前，最近打开过的在后，同一目录只出现一次，不存在的目录不出现。
func TestMockCollectionsListsOpenThenRecent(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	recent := writeSecondCollection(t, "历史", "/history")
	gone := filepath.Join(t.TempDir(), "旧路径")
	m := New(col, "", nil)
	m.settings.RecentCollections = []string{recent, col.Dir, gone}

	list := m.mockCollections()
	if len(list) != 2 {
		t.Fatalf("应列出 2 台（跳过不存在的那台）：%+v", list)
	}
	if list[0].Dir != col.Dir || !list[0].Open {
		t.Fatalf("当前打开的集合应排第一并标记 Open：%+v", list[0])
	}
	if list[1].Dir != recent || list[1].Open {
		t.Fatalf("最近打开的排第二且不该标记 Open：%+v", list[1])
	}
	if list[0].Name == "" || list[1].Name == "" {
		t.Fatalf("名称应有值：%+v", list)
	}
}

// 真正的服务验证：两台集合各自一条请求，谁的开关开着就只回谁。
func TestMockServiceRoutesFollowEnabledDirs(t *testing.T) {
	a, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1")) // 里面是 /healthz
	if err != nil {
		t.Fatalf("Load A: %v", err)
	}
	b := writeSecondCollection(t, "订单", "/orders")
	m := New(a, "", nil)
	m.settings.MockAddr = "127.0.0.1:0"
	defer m.stopMock()

	hit := func(path string) int {
		target := "http://" + m.mock.addr + path
		resp, reqErr := http.Get(target)
		if reqErr != nil {
			t.Fatalf("GET %s: %v", path, reqErr)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	// 只开 A
	m.toggleMockCollection(a.Dir, true)
	if !m.mock.running {
		t.Fatalf("开一台后服务应运行：%+v", m.mock)
	}
	if got := hit("/healthz"); got != 200 {
		t.Fatalf("A 的 /healthz 应 200，实际 %d", got)
	}
	if got := hit("/orders"); got != 404 {
		t.Fatalf("B 没开，/orders 应 404，实际 %d", got)
	}

	// 再开 B：两条都在
	m.toggleMockCollection(b, true)
	if got := hit("/healthz"); got != 200 {
		t.Fatalf("开 B 后 A 的 /healthz 应仍 200，实际 %d", got)
	}
	if got := hit("/orders"); got != 200 {
		t.Fatalf("B 的 /orders 应 200，实际 %d", got)
	}

	// 关 A：只剩 B
	m.toggleMockCollection(a.Dir, false)
	if got := hit("/healthz"); got != 404 {
		t.Fatalf("关 A 后 /healthz 应 404，实际 %d", got)
	}
	if got := hit("/orders"); got != 200 {
		t.Fatalf("关 A 不该影响 B，/orders 应 200，实际 %d", got)
	}

	// 全关：服务停掉
	m.toggleMockCollection(b, false)
	if m.mock.running {
		t.Fatal("全关后服务应停止")
	}
}

// 老配置迁移：只有 MockEnabled、没有 MockDirs 时按当前打开的集合补一份清单。
func TestMigrateMockDirsFromLegacyFlag(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	m := New(col, "", nil)
	m.settings = settings.Default()
	m.settings.MockEnabled = true // 老配置：只有总闸
	m.migrateMockDirs()
	if len(m.settings.MockDirs) != 1 || m.settings.MockDirs[0] != col.Dir {
		t.Fatalf("应按打开的集合补齐 MockDirs：%v", m.settings.MockDirs)
	}
}
