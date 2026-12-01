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
// 两台都必须先作为集合根打开——Mock 的开关只对打开的集合生效。
func TestToggleMockCollectionOnlyAffectsTarget(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	otherDir := writeSecondCollection(t, "订单", "/orders")
	otherCol, err := explorer.Load(otherDir)
	if err != nil {
		t.Fatalf("Load other: %v", err)
	}
	m := New(col, "", nil)
	m.roots = append(m.roots, &rootState{col: otherCol})
	m.settings.MockAddr = "127.0.0.1:0"
	defer m.stopMock()

	m.toggleMockCollection(col.Dir, true)
	if !m.mockOn(col.Dir) {
		t.Fatal("开第一台后它应是启用状态")
	}
	if m.mockOn(otherDir) {
		t.Fatal("开第一台不该把第二台也打开")
	}
	if !m.settings.MockEnabled {
		t.Fatal("有集合启用时总闸应为开")
	}

	m.toggleMockCollection(otherDir, true)
	if !m.mockOn(col.Dir) || !m.mockOn(otherDir) {
		t.Fatalf("两台都该启用：%v", m.settings.MockDirs)
	}

	m.toggleMockCollection(col.Dir, false)
	if m.mockOn(col.Dir) {
		t.Fatal("关掉的集合不该还在启用列表里")
	}
	if !m.mockOn(otherDir) {
		t.Fatalf("关第一台不该影响第二台：%v", m.settings.MockDirs)
	}

	m.toggleMockCollection(otherDir, false)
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

// 弹窗列表只列集合树上打开的集合：最近打开过但没打开的、目录已删的都不列。
func TestMockCollectionsListsOnlyOpenRoots(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	recent := writeSecondCollection(t, "历史", "/history")
	gone := filepath.Join(t.TempDir(), "旧路径")
	m := New(col, "", nil)
	m.settings.RecentCollections = []string{recent, col.Dir, gone}

	list := m.mockCollections()
	if len(list) != 1 {
		t.Fatalf("只该列出当前打开的集合（最近打开过但没打开的不列）：%+v", list)
	}
	if list[0].Dir != col.Dir || list[0].Name == "" {
		t.Fatalf("应列出当前集合且带名称：%+v", list[0])
	}
	if m.mockOn(recent) {
		t.Fatal("没打开的集合不该有桩开关")
	}
	// 旧面板 / 旧调用即使点了未打开集合的开关，也不能真的给它起桩。
	m.settings.MockDirs, m.settings.MockEnabled = nil, false
	m.toggleMockCollection(recent, true)
	if m.mockOn(recent) || len(m.settings.MockDirs) != 0 || m.mock.running {
		t.Fatalf("未打开的集合不该被开桩：dirs=%v running=%v", m.settings.MockDirs, m.mock.running)
	}
}

// TestClosingRootDropsMockRow 集合树上关掉一个集合：Mock 面板不再列它，
// 它的桩开关从偏好里撤掉，桩服务也不再应答它；仍开着的集合不受影响。
func TestClosingRootDropsMockRow(t *testing.T) {
	a, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1")) // /healthz
	if err != nil {
		t.Fatalf("Load A: %v", err)
	}
	bDir := writeSecondCollection(t, "订单", "/orders")
	b, err := explorer.Load(bDir)
	if err != nil {
		t.Fatalf("Load B: %v", err)
	}
	m := New(a, "", nil)
	m.roots = append(m.roots, &rootState{col: b})
	m.settings.MockAddr = "127.0.0.1:0"
	defer m.stopMock()

	hit := func(path string) int {
		resp, reqErr := http.Get("http://" + m.mock.addr + path)
		if reqErr != nil {
			t.Fatalf("GET %s: %v", path, reqErr)
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	m.toggleMockCollection(a.Dir, true)
	m.toggleMockCollection(b.Dir, true)
	if got := hit("/orders"); got != 200 {
		t.Fatalf("关之前 B 的 /orders 应 200，实际 %d", got)
	}

	m.closeRoot(1)

	if list := m.mockCollections(); len(list) != 1 || list[0].Dir != a.Dir {
		t.Fatalf("面板应只剩第一个集合：%+v", list)
	}
	if m.mockOn(b.Dir) {
		t.Fatalf("已关闭集合的桩开关应撤掉：%v", m.settings.MockDirs)
	}
	if len(m.settings.MockDirs) != 1 || m.settings.MockDirs[0] != a.Dir {
		t.Fatalf("偏好里只该剩第一个集合：%v", m.settings.MockDirs)
	}
	// 服务还在跑，但只应答还开着的集合。
	if got := hit("/orders"); got != 404 {
		t.Fatalf("关掉后 B 的 /orders 应 404，实际 %d", got)
	}
	if got := hit("/healthz"); got != 200 {
		t.Fatalf("关 B 不该影响 A，/healthz 应 200，实际 %d", got)
	}
}

// TestStartMockDropsClosedCollectionDirs 上次会话留下的桩开关：这次没打开的集合
// 不随服务起桩，偏好里的残留条目也要清掉。
func TestStartMockDropsClosedCollectionDirs(t *testing.T) {
	a, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load A: %v", err)
	}
	closed := writeSecondCollection(t, "订单", "/orders")
	m := New(a, "", nil)
	m.settings.MockDirs = []string{a.Dir, closed}
	m.settings.MockEnabled = true
	m.settings.MockAddr = "127.0.0.1:0"
	m.startMock()
	defer m.stopMock()

	if len(m.settings.MockDirs) != 1 || m.settings.MockDirs[0] != a.Dir {
		t.Fatalf("没打开的集合应从开关清单里清掉：%v", m.settings.MockDirs)
	}
	for _, route := range m.mock.routes {
		if route.Dir == closed {
			t.Fatalf("不该给已关闭的集合起桩：%+v", route)
		}
	}
}

// TestClosingLastRootStopsMock 关掉唯一集合：开关清空、服务停止、面板空。
func TestClosingLastRootStopsMock(t *testing.T) {
	a, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := New(a, "", nil)
	m.settings.MockAddr = "127.0.0.1:0"
	defer m.stopMock()
	m.toggleMockCollection(a.Dir, true)
	if !m.mock.running {
		t.Fatalf("开一台后服务应运行：%+v", m.mock)
	}

	m.closeRoot(0)

	if list := m.mockCollections(); len(list) != 0 {
		t.Fatalf("关到空后不该有集合行：%+v", list)
	}
	if len(m.settings.MockDirs) != 0 || m.settings.MockEnabled {
		t.Fatalf("关到空后开关与服务总闸都应清空：dirs=%v enabled=%v", m.settings.MockDirs, m.settings.MockEnabled)
	}
	if m.mock.running {
		t.Fatal("关到空后桩服务应停止")
	}
	if loaded := settings.Load(); len(loaded.MockDirs) != 0 {
		t.Fatalf("清理没落盘：%v", loaded.MockDirs)
	}
}

// TestMockPanelFollowsClosedCollection 界面层核对：Mock 面板的开关行随集合树变化。
func TestMockPanelFollowsClosedCollection(t *testing.T) {
	a, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load A: %v", err)
	}
	bDir := writeSecondCollection(t, "订单", "/orders")
	b, err := explorer.Load(bDir)
	if err != nil {
		t.Fatalf("Load B: %v", err)
	}
	m := New(a, "", nil)
	m.roots = append(m.roots, &rootState{col: b})
	driver := openWindow(t, m)
	m.openMock()
	pump(t, driver)
	if !hasControl(driver, "启用 订单") {
		t.Fatalf("面板应列出两个集合的开关：%v", painted(driver))
	}

	m.closeRoot(1)
	m.openMock()
	pump(t, driver)
	if hasControl(driver, "启用 订单") {
		t.Fatalf("已关闭的集合不该再出现在面板里：%v", painted(driver))
	}
}

// 真正的服务验证：两台集合各自一条请求，谁的开关开着就只回谁。
func TestMockServiceRoutesFollowEnabledDirs(t *testing.T) {
	a, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1")) // 里面是 /healthz
	if err != nil {
		t.Fatalf("Load A: %v", err)
	}
	b := writeSecondCollection(t, "订单", "/orders")
	bCol, err := explorer.Load(b)
	if err != nil {
		t.Fatalf("Load B: %v", err)
	}
	m := New(a, "", nil)
	m.roots = append(m.roots, &rootState{col: bCol})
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
