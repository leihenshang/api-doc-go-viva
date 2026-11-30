package view

import (
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// 详情页要有「字段字典」区块，并能打开编辑弹窗、保存后落盘。
func TestOverviewFieldMappingsBlock(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)
	driver := openWindow(t, m)
	defer driver.Close()

	// 详情页默认就显示这块
	if !shows(driver, "字段字典") {
		t.Fatalf("详情页没有字段字典区块：%v", painted(driver))
	}
	if !shows(driver, "还没有字段") {
		t.Fatalf("空字典应给出说明：%v", painted(driver))
	}

	// 打开弹窗并加一行
	m.openFieldMappings()
	pump(t, driver)
	// 断言弹窗独有的东西：「字段字典」详情页也有，拿它当判据会假绿。
	if !shows(driver, "添加一行") {
		t.Fatalf("弹窗没打开（找不到「添加一行」）：%v", painted(driver))
	}
	m.ui.fmRows = append(m.ui.fmRows, fmRow{field: "data.list[].id", typ: "string", desc: "主键"})
	m.saveFieldMappings()
	pump(t, driver)

	items, err := explorer.ListFieldMappings(col.Dir)
	if err != nil {
		t.Fatalf("ListFieldMappings: %v", err)
	}
	if len(items) != 1 || items[0].Field != "data.list[].id" || items[0].Type != "string" {
		t.Fatalf("没落盘：%+v", items)
	}
	// 保存后弹窗关闭、详情页能看到这一条
	if m.ui.fmOpen {
		t.Fatal("保存后弹窗应关闭")
	}
	if !shows(driver, "data.list[].id") {
		t.Fatalf("详情页没显示新字段：%v", painted(driver))
	}
}

// 空字段行会被丢掉；删行后保存要真的少一条。
func TestSaveFieldMappingsSkipsEmptyAndRemoves(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)

	m.ui.fmRows = []fmRow{
		{field: "a.b", typ: "int", desc: "一"},
		{field: "   "}, // 空行：应被丢掉
		{field: "c.d", typ: "bool", desc: "二"},
	}
	m.saveFieldMappings()
	if items, _ := explorer.ListFieldMappings(col.Dir); len(items) != 2 {
		t.Fatalf("空行应被丢掉，实际 %d 条：%+v", len(items), items)
	}

	m.openFieldMappings()
	if len(m.ui.fmRows) != 2 {
		t.Fatalf("弹窗应载入 2 行，实际 %d", len(m.ui.fmRows))
	}
	m.removeFieldMappingRow(0)
	m.saveFieldMappings()
	items, _ := explorer.ListFieldMappings(col.Dir)
	if len(items) != 1 || items[0].Field != "c.d" {
		t.Fatalf("删行后应只剩 c.d：%+v", items)
	}
}
