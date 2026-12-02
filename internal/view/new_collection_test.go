package view

import (
	"os"
	"path/filepath"
	"testing"
)

// isolateAppDirs 把配置与数据目录都指到临时目录：默认集合位置是从环境变量推出来的，
// 不隔离的话用例会往真实 ~/.local/share 里建目录，把用户数据弄脏。
func isolateAppDirs(t *testing.T) (dataDir, configDir string) {
	t.Helper()
	dataDir, configDir = t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataDir)
	t.Setenv("XDG_CONFIG_HOME", configDir)
	return dataDir, configDir
}

// TestNewCollectionUsesDefaultRoot 首屏「新建集合」：不选目录，直接建在默认位置，
// 建完自动打开、默认环境被选上、并进入最近列表。
func TestNewCollectionUsesDefaultRoot(t *testing.T) {
	dataDir, _ := isolateAppDirs(t)
	model := New(nil, "", nil)
	driver := openWindow(t, model)

	if !shows(driver, "新集合将保存在") {
		t.Fatalf("首屏应常驻显示默认位置：%v", painted(driver))
	}
	click(t, driver, "新建集合")
	pump(t, driver)
	pump(t, driver)
	if !model.ui.newColOpen {
		t.Fatalf("点「新建集合」应打开弹窗：%v", painted(driver))
	}
	if err := driver.Type("登录接口"); err != nil {
		t.Fatalf("Type: %v", err)
	}
	pump(t, driver)
	click(t, driver, "创建")
	pump(t, driver)
	pump(t, driver)
	pump(t, driver)

	dir := filepath.Join(dataDir, "api-doc-viva", "collections", "登录接口")
	if _, err := os.Stat(filepath.Join(dir, "opencollection.yml")); err != nil {
		t.Fatalf("集合应建在默认根下（%s）：%v", dir, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "environments", "默认.yml")); err != nil {
		t.Fatalf("应同时建出默认环境：%v", err)
	}
	if model.col == nil || model.col.Dir != dir {
		t.Fatalf("建完应自动打开：col.Dir=%q 期望 %q", model.col.Dir, dir)
	}
	if model.envName == "" {
		t.Fatal("建完应自动选上默认环境（否则环境下拉是空的）")
	}
	if len(model.settings.RecentCollections) == 0 || model.settings.RecentCollections[0] != dir {
		t.Fatalf("新集合应进入最近列表：%v", model.settings.RecentCollections)
	}
}

// TestNewCollectionHonoursConfiguredRoot 设置里指定过默认位置时，新集合建在那边。
func TestNewCollectionHonoursConfiguredRoot(t *testing.T) {
	_, _ = isolateAppDirs(t)
	custom := filepath.Join(t.TempDir(), "my-collections")
	model := New(nil, "", nil)
	driver := openWindow(t, model)
	model.settings.CollectionRoot = custom

	click(t, driver, "新建集合")
	pump(t, driver)
	pump(t, driver)
	if err := driver.Type("demo"); err != nil {
		t.Fatalf("Type: %v", err)
	}
	pump(t, driver)
	click(t, driver, "创建")
	pump(t, driver)
	pump(t, driver)

	dir := filepath.Join(custom, "demo")
	if _, err := os.Stat(filepath.Join(dir, "opencollection.yml")); err != nil {
		t.Fatalf("应建在设置的默认位置（%s）：%v", dir, err)
	}
}

// TestNewCollectionRejectsEmptyName 名字为空：弹窗留着、给出提示、不建任何目录。
func TestNewCollectionRejectsEmptyName(t *testing.T) {
	dataDir, _ := isolateAppDirs(t)
	model := New(nil, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "新建集合")
	pump(t, driver)
	pump(t, driver)
	click(t, driver, "创建")
	pump(t, driver)

	if !model.ui.newColOpen {
		t.Fatal("名字为空时弹窗不该关掉")
	}
	if model.ui.newColErr == "" {
		t.Fatal("应提示需要填名字")
	}
	root := filepath.Join(dataDir, "api-doc-viva", "collections")
	if entries, err := os.ReadDir(root); err == nil && len(entries) > 0 {
		t.Fatalf("空名字不该建出目录：%v", entries)
	}
}
