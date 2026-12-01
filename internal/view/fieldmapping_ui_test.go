package view

import (
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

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
