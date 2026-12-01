package view

import (
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// TestNewCollectionAutoSelectsDefaultEnv 走真实无头弹窗：点「初始化并打开」后，
// 新集合应自动选中初始化时创建的默认环境，环境变量弹窗不再提示「先选一个环境」。
//
// 这里用字面量「默认」而不是 explorer 包里未导出的 defaultEnvName：常量写错时
// 测试也必须失败，不能拿同一个错误常量自证。
func TestNewCollectionAutoSelectsDefaultEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	base := makeCollection(t, "起点", "接口")
	col, err := explorer.Load(base)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)

	empty := t.TempDir()
	model.openCollection(empty) // 等价于用户在「打开集合」里选了一个空目录
	// 真实 UI 里这个回调由 c.After 触发，框架会自动失效；测试里直接调模型方法需手动触发重绘。
	model.invalidator.Invalidate()
	pump(t, driver)
	if !model.ui.initOpen {
		t.Fatal("缺清单应先弹初始化确认")
	}
	click(t, driver, "初始化并打开") // 对应真实 UI 的初始化确认按钮
	pump(t, driver)

	if model.ui.initOpen {
		t.Fatal("确认后初始化弹窗应关闭")
	}
	if model.col == nil || model.col.Dir != empty {
		got := "<nil>"
		if model.col != nil {
			got = model.col.Dir
		}
		t.Fatalf("确认后应打开新集合，实际 %q（期望 %q）", got, empty)
	}
	names, err := explorer.ListEnvs(empty)
	if err != nil || len(names) != 1 || names[0] != "默认" {
		t.Fatalf("初始化应只建一个「默认」环境：%v %v", names, err)
	}
	if model.envName != "默认" {
		t.Fatalf("新集合应自动选中默认环境，实际 %q", model.envName)
	}
	if model.ui.envPick != "默认" {
		t.Fatalf("环境下拉应与当前环境同步，实际 %q", model.ui.envPick)
	}
	if got := settings.Load().Envs[empty]; got != "默认" {
		t.Fatalf("新集合的选择应记到自己的目录，实际 %q", got)
	}

	model.openEnvEditor()
	if model.ui.envErr != "" {
		t.Fatalf("打开环境变量不该报错：%q", model.ui.envErr)
	}
	if !model.ui.envOpen {
		t.Fatal("环境变量弹窗应打开")
	}
	if model.ui.envSel != "默认" {
		t.Fatalf("环境变量弹窗应停在默认环境，实际 %q", model.ui.envSel)
	}
}

// TestNewCollectionKeepsExistingEnvMemory 确认初始化只影响新集合：
// 老集合按 settings.Envs[dir] 记住的环境不能被新集合的「默认」覆盖。
func TestNewCollectionKeepsExistingEnvMemory(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	base := makeCollection(t, "老集合", "接口")
	if err := explorer.CreateEnv(base, "something"); err != nil {
		t.Fatalf("CreateEnv: %v", err)
	}
	pref := settings.Default()
	pref.Envs[base] = "something" // 用户上次在这个集合里选的环境
	if err := settings.Save(pref); err != nil {
		t.Fatalf("Save: %v", err)
	}
	col, err := explorer.Load(base)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	if model.envName != "something" {
		t.Fatalf("已有集合应恢复记忆中的环境，实际 %q", model.envName)
	}

	empty := t.TempDir()
	model.openCollection(empty)
	model.invalidator.Invalidate() // 见上一个用例：真实 UI 由 c.After 自动失效
	pump(t, driver)
	click(t, driver, "初始化并打开")
	pump(t, driver)

	if got := settings.Load().Envs[base]; got != "something" {
		t.Fatalf("新集合不该覆盖老集合的环境记忆，实际 %q", got)
	}
	if got := settings.Load().Envs[empty]; got != "默认" {
		t.Fatalf("新集合应记自己的默认环境，实际 %q", got)
	}

	model.openCollection(base) // 切回老集合（多根切换）
	pump(t, driver)
	if model.col.Dir != base {
		t.Fatalf("应切回老集合：%q", model.col.Dir)
	}
	if model.envName != "something" || model.ui.envPick != "something" {
		t.Fatalf("切回老集合应恢复它自己的环境：envName=%q envPick=%q", model.envName, model.ui.envPick)
	}
}
