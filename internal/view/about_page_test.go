package view

import (
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// TestSettingsAboutShowsRepoConfigDirAndUpdate 用无头 Driver 核对「关于」分区：
// 仓库地址（含可点击的图标按钮）、配置目录与「检查更新」都在，
// 已移除的输入法说明与「本地数据」入口不再出现。
func TestSettingsAboutShowsRepoConfigDirAndUpdate(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)

	click(t, driver, "设置")
	pump(t, driver)
	if hasControl(driver, "设置分区 本地数据") {
		t.Fatalf("设置不该再有「本地数据」分区：%v", painted(driver))
	}
	click(t, driver, "设置分区 关于")
	pump(t, driver)

	// 期望值写死字面量而不是复用被测常量：常量写错时测试也必须失败。
	const wantRepoURL = "https://github.com/leihenshang/api-doc-go-viva"
	const wantRepoLabel = "leihenshang/api-doc-go-viva"
	for _, want := range []string{"GitHub 仓库", wantRepoURL, "配置目录", "检查更新", "api-doc-go"} {
		if !shows(driver, want) {
			t.Fatalf("关于页缺 %q：%v", want, painted(driver))
		}
	}
	if !hasControl(driver, wantRepoLabel) {
		t.Fatalf("仓库地址按钮不可点击：%v", painted(driver))
	}
	if dir, err := settings.Dir(); err == nil && !shows(driver, dir) {
		t.Fatalf("关于页没显示配置目录 %q：%v", dir, painted(driver))
	}
	if !hasControl(driver, "检查更新") {
		t.Fatalf("关于页的「检查更新」不是可点击按钮：%v", painted(driver))
	}

	for _, gone := range []string{"输入法", "不可用", "本地数据", "打开回收站", "发布仓库", "偏好文件", "当前环境"} {
		if shows(driver, gone) {
			t.Fatalf("关于页不该再出现 %q：%v", gone, painted(driver))
		}
	}
}
