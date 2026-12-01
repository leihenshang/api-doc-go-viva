package view

import (
	"os"
	"strings"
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
	for _, want := range []string{"GitHub 仓库", wantRepoURL, "配置目录", "检查更新", "api-doc-go"} {
		if !shows(driver, want) {
			t.Fatalf("关于页缺 %q：%v", want, painted(driver))
		}
	}
	// 仓库入口只剩猫头图标：按钮上不再写仓库名（地址就在下面一行），靠 hit 标签点击。
	if !hasControl(driver, "打开 GitHub 仓库") {
		t.Fatalf("关于页的仓库图标按钮不可点击：%v", painted(driver))
	}
	// 入口上一个字都不该画：名字只能在 tooltip / 无障碍标签里，不在画面上。
	if shows(driver, "打开 GitHub 仓库") {
		t.Fatalf("仓库入口不该画文字：%v", painted(driver))
	}
	// 按钮文字确实没了：快照里不该再有「恰好等于仓库名」的文本
	// （URL 那一行是完整地址，不会与它相等，所以这条不会被误伤）。
	for _, label := range driver.Snapshot().Labels {
		if label.Value == "leihenshang/api-doc-go-viva" {
			t.Fatalf("仓库按钮不该再带文字标签：%v", painted(driver))
		}
	}
	// 按钮文字也可能只以 caption 命中区出现（不画成独立 Label）。
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == "leihenshang/api-doc-go-viva" {
			t.Fatalf("仓库按钮不该再带文字标签：%v", painted(driver))
		}
	}
	// 空文字按钮不能塌成 0 宽：图标本身就是唯一的点击目标。
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label != "打开 GitHub 仓库" || hit.IsLabel {
			continue
		}
		if hit.Bounds.Width < 16 || hit.Bounds.Height < 16 {
			t.Fatalf("猫头按钮的点击区太小：%.1f×%.1f", hit.Bounds.Width, hit.Bounds.Height)
		}
	}
	if dir, err := settings.Dir(); err == nil && !shows(driver, dir) {
		t.Fatalf("关于页没显示配置目录 %q：%v", dir, painted(driver))
	}
	if !hasControl(driver, "检查更新") {
		t.Fatalf("关于页的「检查更新」不是可点击按钮：%v", painted(driver))
	}
	// 「更新」下面那行来源说明也去掉了：标题本身已经说清楚。
	if shows(driver, "从 GitHub Releases 取最新版本号") {
		t.Fatalf("关于页不该再显示更新来源说明：%v", painted(driver))
	}

	// 图标形状无头快照看不见：源码层核对用的是猫头而不是地球。
	source, err := os.ReadFile("dialogs.go")
	if err != nil {
		t.Fatalf("读 dialogs.go: %v", err)
	}
	if !strings.Contains(string(source), "Icon(c, IconGitHub)") {
		t.Fatal("关于页的仓库按钮应改用 GitHub 猫头图标")
	}

	for _, gone := range []string{"输入法", "不可用", "本地数据", "打开回收站", "发布仓库", "偏好文件", "当前环境"} {
		if shows(driver, gone) {
			t.Fatalf("关于页不该再出现 %q：%v", gone, painted(driver))
		}
	}
}
