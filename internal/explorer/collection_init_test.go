package explorer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInitCollectionWritesManifestAndRefusesExisting(t *testing.T) {
	dir := t.TempDir()
	if err := InitCollection(dir, "新集合"); err != nil {
		t.Fatalf("InitCollection: %v", err)
	}
	col, err := Load(dir)
	if err != nil {
		t.Fatalf("初始化后应能打开: %v", err)
	}
	if col.Name != "新集合" {
		t.Fatalf("集合名 = %q", col.Name)
	}
	data, err := os.ReadFile(filepath.Join(dir, "opencollection.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("清单不应为空")
	}
	// 已有清单时拒绝，绝不覆盖别人的集合。
	if err := InitCollection(dir, "覆盖"); err == nil {
		t.Fatal("已有清单时应拒绝初始化")
	}
	if err := InitCollection(filepath.Join(dir, "不存在"), ""); err == nil {
		t.Fatal("不存在的目录应报错")
	}
}

// 新建集合要带一个默认环境：否则环境下拉是空的，用户选不到东西，
// 界面还会提示「环境加载失败：先选择一个环境」。
func TestInitCollectionCreatesDefaultEnv(t *testing.T) {
	dir := t.TempDir()
	if err := InitCollection(dir, "新集合"); err != nil {
		t.Fatalf("InitCollection: %v", err)
	}
	names, err := ListEnvs(dir)
	if err != nil {
		t.Fatalf("ListEnvs: %v", err)
	}
	if len(names) != 1 || names[0] != defaultEnvName {
		t.Fatalf("应有且只有一个默认环境 %q，实际 %q", defaultEnvName, names)
	}
	// 环境文件要能正常读回（形状对、名字对）
	vars, err := LoadEnvVars(dir, defaultEnvName)
	if err != nil {
		t.Fatalf("默认环境读不回来：%v", err)
	}
	if len(vars) != 0 {
		t.Fatalf("默认环境应是空的，实际 %d 条变量", len(vars))
	}
}

// 已有清单时仍然拒绝（不覆盖别人的集合），也不该留下半个环境目录。
func TestInitCollectionRefusesExistingWithoutSideEffects(t *testing.T) {
	dir := t.TempDir()
	if err := InitCollection(dir, "第一次"); err != nil {
		t.Fatalf("首次 InitCollection: %v", err)
	}
	before, _ := ListEnvs(dir)
	if err := InitCollection(dir, "第二次"); err == nil {
		t.Fatal("已有清单时应拒绝")
	}
	after, _ := ListEnvs(dir)
	if len(after) != len(before) {
		t.Fatalf("被拒绝时不该改动环境目录：%v → %v", before, after)
	}
}
