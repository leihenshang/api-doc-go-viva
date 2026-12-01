package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// 树里三种菜单（集合 / 条目 / 分组）共用一个 menuOpen。
// 只要有一个「我是谁」的标记没被清掉，两个 ui.Menu 就会同时认为自己开着 —— 界面叠两层。
// 所以唯一入口 openTreeMenu 必须把三个标记一起写，这里逐对验证。
func TestOpenTreeMenuClearsOtherMarkers(t *testing.T) {
	m := &Model{}

	m.openTreeMenu(2, "", "")
	if !m.menuOpen || m.menuRoot != 2 || m.menuEntry != "" || m.menuFolder != "" {
		t.Fatalf("打开集合菜单后应为 root=2 且另两个为空，实际 open=%v root=%d entry=%q folder=%q",
			m.menuOpen, m.menuRoot, m.menuEntry, m.menuFolder)
	}

	// 集合菜单还开着时直接点条目「⋯」
	m.openTreeMenu(-1, "users/login.yml", "")
	if !m.menuOpen || m.menuRoot != -1 || m.menuEntry != "users/login.yml" || m.menuFolder != "" {
		t.Fatalf("切到条目菜单后集合标记应清掉，实际 open=%v root=%d entry=%q folder=%q",
			m.menuOpen, m.menuRoot, m.menuEntry, m.menuFolder)
	}

	// 条目菜单还开着时点分组「⋯」
	m.openTreeMenu(-1, "", "users")
	if !m.menuOpen || m.menuRoot != -1 || m.menuEntry != "" || m.menuFolder != "users" {
		t.Fatalf("切到分组菜单后条目标记应清掉，实际 open=%v root=%d entry=%q folder=%q",
			m.menuOpen, m.menuRoot, m.menuEntry, m.menuFolder)
	}

	// 再从分组切回集合
	m.openTreeMenu(0, "", "")
	if !m.menuOpen || m.menuRoot != 0 || m.menuEntry != "" || m.menuFolder != "" {
		t.Fatalf("从分组切回集合后分组标记应清掉，实际 open=%v root=%d entry=%q folder=%q",
			m.menuOpen, m.menuRoot, m.menuEntry, m.menuFolder)
	}
}

// 关闭后三个标记不该被改动：下次打开前由 openTreeMenu 统一覆写，
// 但 close 本身不能把「刚才开的是哪个」搞乱（否则 ⋯ 的可见性会猜错）。
func TestMenuCloseKeepsMarkersUntilNextOpen(t *testing.T) {
	m := &Model{}
	m.openTreeMenu(-1, "a.yml", "")
	m.menuOpen = false
	if m.menuEntry != "a.yml" {
		t.Fatalf("关闭菜单不该清掉归属标记，实际 entry=%q", m.menuEntry)
	}
	// 但可见性判断要带上 menuOpen：否则标记还在时 ⋯ 会一直亮着（不悬停也不消失）。
	if entryMenuVisible(false, false, m.menuOpen && m.menuEntry == "a.yml") {
		t.Fatal("菜单关闭后 ⋯ 不该因残留标记而保持可见")
	}
	m.openTreeMenu(-1, "", "docs")
	if m.menuEntry != "" {
		t.Fatalf("下次打开分组菜单时条目标记应被清空，实际 entry=%q", m.menuEntry)
	}
}

// TestCreateDocInSelectedFolder 无头验证行菜单口径：带 folder 的新建落在所选分组，
// 无参调用仍落 docs/；docs/ 不存在时错误文案显示出来且不建目录。
func TestCreateDocInSelectedFolder(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: UI分组集合\n")
	group := filepath.Join(dir, "申诉管理")
	if err := os.MkdirAll(group, 0o755); err != nil {
		t.Fatalf("建分组目录: %v", err)
	}
	writeFile(t, filepath.Join(group, "folder.yml"), "info:\n  name: 申诉管理\nseq: 1\n")
	writeFile(t, filepath.Join(group, "提交.yml"), `info:
  name: 提交
  type: http
  seq: 1
http:
  method: POST
  url: http://example.invalid/appeal
  headers: []
  body:
    type: none
`)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)

	// 行菜单「新建文档」传当前条目的父目录（parentDir），这里按同一口径调用。
	var entry *explorer.Entry
	for _, item := range model.col.Entries {
		if item.File == "申诉管理/提交.yml" {
			entry = item
		}
	}
	if entry == nil {
		t.Fatalf("树里没有分组条目：%+v", model.col.Entries)
	}
	folder := parentDir(entry.File)
	if folder != "申诉管理" {
		t.Fatalf("行菜单应传父目录，实际 %q", folder)
	}
	model.createDoc(folder)
	if model.pendingSelect != "申诉管理/新建文档.md" {
		t.Fatalf("新建后待选路径 = %q", model.pendingSelect)
	}
	pump(t, driver)
	if model.createErr != "" {
		t.Fatalf("分组存在时不该报错：%q", model.createErr)
	}
	if _, err := os.Stat(filepath.Join(group, "新建文档.md")); err != nil {
		t.Fatalf("文档没落在选中分组：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "新建文档.md")); !os.IsNotExist(err) {
		t.Fatalf("不该落在 docs/：%v", err)
	}

	// 无参调用落默认 docs/；这里 docs/ 不存在，错误应可见且不创建目录。
	model.createDoc()
	pump(t, driver)
	if !strings.Contains(model.createErr, "docs") || !strings.Contains(model.createErr, "请先创建目录") {
		t.Fatalf("默认目录缺失的错误文案不对：%q", model.createErr)
	}
	if !shows(driver, "请先创建目录") {
		t.Fatalf("错误文案没显示到界面：%v", painted(driver))
	}
	if _, err := os.Stat(filepath.Join(dir, "docs")); !os.IsNotExist(err) {
		t.Fatalf("docs/ 不该被自动创建：%v", err)
	}
}
