package view

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// 关掉最后一个集合：回到空态（m.col 置空 → 右侧显示「请选择集合」），
// 但不能碰磁盘上的文件。
func TestCloseLastCollectionLeavesEmptyState(t *testing.T) {
	dir := writeCollection(t, "http://127.0.0.1:1")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)
	if len(m.roots) != 1 {
		t.Fatalf("前提是只有一个集合，实际 %d", len(m.roots))
	}

	m.closeRoot(0)

	if len(m.roots) != 0 {
		t.Fatalf("应关空，实际还剩 %d", len(m.roots))
	}
	if m.col != nil {
		t.Fatal("关空后 m.col 应为 nil（界面据此显示空态提示）")
	}
	if m.active != -1 {
		t.Fatalf("关空后 active 应为 -1，实际 %d", m.active)
	}
	if !m.overview {
		t.Fatal("关空后应回到概览态的等价状态")
	}
	// 文件必须还在：关闭只是从应用移除
	if _, err := os.Stat(filepath.Join(dir, "opencollection.yml")); err != nil {
		t.Fatalf("集合文件不该被删：%v", err)
	}
}

// 有多个集合时，关掉非活动那个不应改变当前选中。
func TestCloseInactiveRootKeepsSelection(t *testing.T) {
	dir := writeCollection(t, "http://127.0.0.1:1")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)
	// 再塞一个同样的根，凑出两个
	m.roots = append(m.roots, m.roots[0])
	m.active = 0

	m.closeRoot(1)
	if len(m.roots) != 1 {
		t.Fatalf("应剩 1 个，实际 %d", len(m.roots))
	}
	if m.active != 0 {
		t.Fatalf("关非活动集合不该改选中，实际 active=%d", m.active)
	}
	if m.col == nil {
		t.Fatal("还有集合时 m.col 不该为 nil")
	}
}
