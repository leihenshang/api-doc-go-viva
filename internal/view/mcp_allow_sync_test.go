package view

import (
	"path/filepath"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// openTwoGrantedCollections 造一个「两个集合都打开、都已授权」的模型，
// 面板列表与白名单都已按当前根重建（相当于保存过一次设置）。
func openTwoGrantedCollections(t *testing.T) (*Model, *explorer.Collection, *explorer.Collection) {
	t.Helper()
	first, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load first: %v", err)
	}
	second, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load second: %v", err)
	}
	model := New(first, "", nil)
	model.roots = append(model.roots, &rootState{col: second})
	model.settings.MCPAllow = []settings.MCPAllowEntry{
		{Dir: filepath.Clean(first.Dir), Writable: true},
		{Dir: filepath.Clean(second.Dir)},
	}
	model.refreshMCPRoots()
	model.refreshMCPAllowRows()
	t.Cleanup(func() {
		model.settings.MCPAllow = nil
		_ = settings.Save(model.settings)
	})
	return model, first, second
}

// TestClosingRootDropsMCPAllowRow 集合树上关掉一个集合，MCP 面板里对应的行、
// 白名单里的授权、以及服务端的可访问根都要一起消失。
func TestClosingRootDropsMCPAllowRow(t *testing.T) {
	model, first, second := openTwoGrantedCollections(t)
	if len(model.ui.mcpAllow) != 2 {
		t.Fatalf("两个集合都该在面板里：%+v", model.ui.mcpAllow)
	}
	if dirs := model.mcpRoots(); len(dirs) != 2 {
		t.Fatalf("两个集合都该对 AI 可见：%v", dirs)
	}

	model.closeRoot(1)

	if len(model.ui.mcpAllow) != 1 || model.ui.mcpAllow[0].Dir != filepath.Clean(first.Dir) {
		t.Fatalf("面板应只剩第一个集合：%+v", model.ui.mcpAllow)
	}
	if len(model.settings.MCPAllow) != 1 || model.settings.MCPAllow[0].Dir != filepath.Clean(first.Dir) {
		t.Fatalf("白名单应只剩第一个集合：%+v", model.settings.MCPAllow)
	}
	if dirs := model.mcpRoots(); len(dirs) != 1 || dirs[0] != filepath.Clean(first.Dir) {
		t.Fatalf("关掉的集合不该再对 AI 可见（second=%s）：%v", second.Dir, dirs)
	}
	// 白名单是落盘的：重启后也不该再出现。
	if loaded := settings.Load(); len(loaded.MCPAllow) != 1 || loaded.MCPAllow[0].Dir != filepath.Clean(first.Dir) {
		t.Fatalf("清理没落盘：%+v", loaded.MCPAllow)
	}
}

// TestClosingLastRootClearsMCPAllow 关到最后一个集合也要收敛：
// 面板清空、白名单清空、AI 看不到任何集合。
func TestClosingLastRootClearsMCPAllow(t *testing.T) {
	dir := writeCollection(t, "http://example.invalid")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	model.settings.MCPAllow = []settings.MCPAllowEntry{{Dir: filepath.Clean(col.Dir), Writable: true}}
	model.refreshMCPRoots()
	model.refreshMCPAllowRows()
	t.Cleanup(func() {
		model.settings.MCPAllow = nil
		_ = settings.Save(model.settings)
	})

	model.closeRoot(0)

	if len(model.roots) != 0 {
		t.Fatalf("应回到空态：%d 个根", len(model.roots))
	}
	if len(model.ui.mcpAllow) != 0 {
		t.Fatalf("空态不该有工作区行：%+v", model.ui.mcpAllow)
	}
	if len(model.settings.MCPAllow) != 0 {
		t.Fatalf("空态白名单应清空：%+v", model.settings.MCPAllow)
	}
	if dirs := model.mcpRoots(); len(dirs) != 0 {
		t.Fatalf("空态不该暴露集合：%v", dirs)
	}
	if loaded := settings.Load(); len(loaded.MCPAllow) != 0 {
		t.Fatalf("空态清理没落盘：%+v", loaded.MCPAllow)
	}
}

// TestMCPAllowRowsIgnoreUnopenedCollections 旧版本留在偏好里的「已关闭集合」授权
// 不该在面板上冒出来：面板只按当前打开的根重建，残留条目顺手清掉。
func TestMCPAllowRowsIgnoreUnopenedCollections(t *testing.T) {
	dir := writeCollection(t, "http://example.invalid")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	stale := t.TempDir() // 没在这个窗口里打开过
	model.settings.MCPAllow = []settings.MCPAllowEntry{{Dir: stale, Writable: true}}
	t.Cleanup(func() {
		model.settings.MCPAllow = nil
		_ = settings.Save(model.settings)
	})

	model.refreshMCPAllowRows()

	if len(model.ui.mcpAllow) != 1 || model.ui.mcpAllow[0].Dir != filepath.Clean(col.Dir) {
		t.Fatalf("面板只该列打开的集合：%+v", model.ui.mcpAllow)
	}
	if model.ui.mcpAllow[0].Allowed {
		t.Fatal("未打开集合的残留授权不该算到当前集合头上")
	}
	if len(model.settings.MCPAllow) != 0 {
		t.Fatalf("未打开集合的白名单条目应清理：%+v", model.settings.MCPAllow)
	}
	if loaded := settings.Load(); len(loaded.MCPAllow) != 0 {
		t.Fatalf("清理没落盘：%+v", loaded.MCPAllow)
	}
}

// TestOpeningCollectionAddsMCPAllowRow 反向也一致：新打开的集合立刻出现在面板里，
// 且默认未授权——已有的授权不会连带放行新打开的目录。
func TestOpeningCollectionAddsMCPAllowRow(t *testing.T) {
	first, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load first: %v", err)
	}
	model := New(first, "", nil)
	model.settings.MCPAllow = []settings.MCPAllowEntry{{Dir: filepath.Clean(first.Dir), Writable: true}}
	model.refreshMCPRoots()
	model.refreshMCPAllowRows()
	t.Cleanup(func() {
		model.settings.MCPAllow = nil
		_ = settings.Save(model.settings)
	})

	second, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load second: %v", err)
	}
	model.adoptCollection(second)

	if len(model.ui.mcpAllow) != 2 {
		t.Fatalf("新打开的集合应出现在面板里：%+v", model.ui.mcpAllow)
	}
	added := model.ui.mcpAllow[1]
	if added.Dir != filepath.Clean(second.Dir) {
		t.Fatalf("第二行应是新集合：%+v", added)
	}
	if added.Allowed {
		t.Fatal("新打开的集合不该继承授权")
	}
	if len(model.settings.MCPAllow) != 1 || model.settings.MCPAllow[0].Dir != filepath.Clean(first.Dir) {
		t.Fatalf("白名单不该被新集合改写：%+v", model.settings.MCPAllow)
	}
	if dirs := model.mcpRoots(); len(dirs) != 1 || dirs[0] != filepath.Clean(first.Dir) {
		t.Fatalf("未授权的新集合不该对 AI 可见：%v", dirs)
	}
}

// TestMCPPanelFollowsClosedCollection 界面层核对一遍：面板上先能看到两个集合，
// 关掉一个后重开面板，被关掉的那个集合不再画出来。
//
// 这里按集合显示名（重名会带序号后缀）判断，不按完整路径：路径列是定宽省略号，
// 同一父目录下的两个集合在画面上只剩相同的前缀。
func TestMCPPanelFollowsClosedCollection(t *testing.T) {
	model, _, _ := openTwoGrantedCollections(t)
	driver := openWindow(t, model)
	model.OpenMCPSettings()
	pump(t, driver)
	if !shows(driver, "验证集合 · 001") || !shows(driver, "验证集合 · 002") {
		t.Fatalf("面板应列出两个集合：%v", painted(driver))
	}

	model.closeRoot(1)
	model.OpenMCPSettings()
	pump(t, driver)

	// 只剩一个集合时不再有重名，序号后缀消失，只剩名字本身。
	if len(model.ui.mcpAllow) != 1 {
		t.Fatalf("面板应只剩一行：%+v", model.ui.mcpAllow)
	}
	if shows(driver, "验证集合 · 002") {
		t.Fatalf("已关闭的集合不该再出现在面板里：%v", painted(driver))
	}
}
