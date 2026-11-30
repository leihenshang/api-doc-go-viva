package view

import "testing"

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
