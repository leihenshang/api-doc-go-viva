package view

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// readJoinedFile 读集合里的一个文件（断言「没被写盘」用）。
func readJoinedFile(t *testing.T, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("读 %s: %v", name, err)
	}
	return string(raw)
}

// TestGenerateFieldsNeedsManualSave 「从当前响应生成」只标脏，不排自动保存：
// 内容要用户自己 Ctrl+S 落盘（否则自动保存在两秒后把文件悄悄改了）。
func TestGenerateFieldsNeedsManualSave(t *testing.T) {
	dir := writeCollection(t, "http://example.invalid")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)

	before := readJoinedFile(t, dir, "健康检查.yml")
	model.resp.Body = `{"id": 1, "name": "neo"}`
	model.hasResp = true
	model.generateFields()

	if !model.req.dirty {
		t.Fatal("生成字段后应标脏（标签上要有保存点）")
	}
	if model.autoSavePending {
		t.Fatal("生成类操作不该排自动保存：要留给用户自己保存")
	}
	// 自动保存的泵跑一次：没有排期就不该动磁盘。
	model.pumpAutoSave()
	if after := readJoinedFile(t, dir, "健康检查.yml"); after != before {
		t.Fatalf("生成后不应自动写盘：\n改前：%s\n改后：%s", before, after)
	}
	// 手动保存才落盘。
	model.saveRequest()
	if model.req.dirty || model.req.conflict {
		t.Fatalf("手动保存应成功且清掉脏标记：dirty=%v conflict=%v err=%q", model.req.dirty, model.req.conflict, model.req.err)
	}
	if !strings.Contains(readJoinedFile(t, dir, "健康检查.yml"), "neo") {
		t.Fatal("手动保存后字段应写进请求文件")
	}
}

// TestAutoSaveRefreshesBaseHash 自动保存之后紧接着按 Ctrl+S 不能报「文件已被其它程序修改」：
// 那次改动就是自动保存自己写的，基线哈希必须跟着更新。
func TestAutoSaveRefreshesBaseHash(t *testing.T) {
	dir := writeCollection(t, "http://example.invalid")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)

	entry := model.entryByFile("健康检查.yml")
	if entry == nil {
		t.Fatal("找不到当前条目")
	}
	model.req.url = "http://example.invalid/auto"
	model.markEdited()
	model.autoSaveRequest(entry)
	if model.req.conflict {
		t.Fatal("自动保存本身不该报冲突")
	}

	// 模拟用户接着按 Ctrl+S。
	model.req.url = "http://example.invalid/auto2"
	model.markEdited()
	model.saveRequest()
	if model.req.conflict {
		t.Fatalf("自动保存之后再手动保存不该报「文件已被其它程序修改」：%q", model.req.err)
	}
	if model.req.err != "" {
		t.Fatalf("手动保存报错：%q", model.req.err)
	}
	if !strings.Contains(readJoinedFile(t, dir, "健康检查.yml"), "auto2") {
		t.Fatal("手动保存的内容没写进文件")
	}
}

// TestDirtyTabShowsDotAndAsksOnClose 有未保存改动的标签：名字后面有保存点；
// 点关闭先弹确认，选「保存并关闭」后文件已更新、标签消失。
func TestDirtyTabShowsDotAndAsksOnClose(t *testing.T) {
	dir := writeCollection(t, "http://example.invalid")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)
	if model.tabDirty(0) {
		t.Fatal("刚打开的标签不该是脏的")
	}

	model.req.url = "http://example.invalid/dirty"
	model.markEditedManual()
	model.invalidator.Invalidate()
	pump(t, driver)
	if !model.tabDirty(0) {
		t.Fatal("改过之后标签应判定为脏")
	}
	if !shows(driver, "●") {
		t.Fatalf("脏标签的名字后面应有保存点：%v", painted(driver))
	}
	// 保存点不能缩到看不见：● 在 fs(9) 下文本盒宽约 9（fs(12) 时约 12，旧的 • 只有 6）。
	// 这次按需求把字号又缩小了 25%（12 → 9），阈值跟着落到 [7,10)。
	for _, label := range driver.Snapshot().Labels {
		if label.Value != "●" {
			continue
		}
		if w := label.Bounds.Width; w < 7 || w >= 10 {
			t.Fatalf("保存点宽度不对：%.1f（fs(9) 的盒宽约 9，应落在 [7,10)）", w)
		}
		if h := label.Bounds.Height; h < 7 {
			t.Fatalf("保存点高度太小：%.1f（fs(9) 下应有 9 以上）", h)
		}
	}

	click(t, driver, "关闭 健康检查")
	pump(t, driver)
	if !model.ui.unsavedOpen {
		t.Fatalf("关闭脏标签应先确认：%v", painted(driver))
	}
	click(t, driver, "保存并关闭")
	pump(t, driver)
	pump(t, driver)
	if model.ui.unsavedOpen || len(model.tabs) != 0 {
		t.Fatalf("保存并关闭后标签应消失：open=%v tabs=%d", model.ui.unsavedOpen, len(model.tabs))
	}
	if !strings.Contains(readJoinedFile(t, dir, "健康检查.yml"), "/dirty") {
		t.Fatal("「保存并关闭」应把改动写进文件")
	}
}

// TestURLVarChipsHighlightVariables 地址栏下面列出 URL 里的变量：变量名高亮 + 当前值；
// URL 没有变量时这一行不出现。
func TestURLVarChipsHighlightVariables(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "{{host}}/healthz"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	model.vars = map[string]string{"host": "https://api.example.com"}
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)

	if !hasControl(driver, "变量 host") {
		t.Fatalf("URL 里的 {{host}} 应有高亮 chip：%v", painted(driver))
	}
	if !shows(driver, "https://api.example.com") {
		t.Fatalf("chip 后面应显示当前环境里的值：%v", painted(driver))
	}

	// 换成不含变量的地址：chips 行整行消失。
	model.req.url = "http://example.invalid/plain"
	model.invalidator.Invalidate()
	pump(t, driver)
	if hasControl(driver, "变量 host") {
		t.Fatalf("URL 没有变量时不该有 chips：%v", painted(driver))
	}
}

// TestSummaryRowKeepsLayoutHeight 概述文本态与编辑态同一行高：进编辑时下面的内容不跳。
func TestSummaryRowKeepsLayoutHeight(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)

	segmentY := func() float32 {
		for _, label := range driver.Snapshot().Labels {
			if label.Value == "请求参数" {
				return label.Bounds.Y
			}
		}
		return -1
	}
	before := segmentY()
	click(t, driver, "编辑接口概述")
	pump(t, driver)
	pump(t, driver)
	if !model.ui.summaryEditing {
		t.Fatalf("点编辑图标应进编辑态：%v", painted(driver))
	}
	if after := segmentY(); after < 0 || before < 0 || after-before > 2 || before-after > 2 {
		t.Fatalf("进编辑态后下面的分段条不该移动：编辑前 y=%.1f 编辑后 y=%.1f", before, after)
	}
}
