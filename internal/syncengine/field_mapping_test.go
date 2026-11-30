package syncengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// 字段字典：服务端下发的条目要落进 field_mappings.yml，并保留已有条目。
func TestEnginePullFieldMappings(t *testing.T) {
	snapshot := `{"cursor":9,"items":[
		{"type":"field_mapping","uid":"uid-fm1","op":"upsert","item_rev":8,
		 "payload":{"field":"data.list[].id","field_type":"string","description":"主键"}}
	],"has_more":false}`
	srv := fakeSyncServer(t, snapshot)

	dir := writeSyncCollection(t)
	// 先放一条本地已有的，验证合并不覆盖
	if err := explorer.SaveFieldMappings(dir, []explorer.FieldMapping{
		{UID: "uid-local", Field: "data.name", Type: "string", Description: "名称"},
	}); err != nil {
		t.Fatalf("SaveFieldMappings: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{
		Linked: true, ServerURL: srv.URL, ProjectID: 1, Mode: ModeMirror,
	}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Skipped != 0 {
		t.Fatalf("字段字典现在能落盘，不该跳过：%v", rep.Errors)
	}

	items, err := explorer.ListFieldMappings(dir)
	if err != nil {
		t.Fatalf("ListFieldMappings: %v", err)
	}
	got := map[string]explorer.FieldMapping{}
	for _, item := range items {
		got[item.UID] = item
	}
	if got["uid-local"].Field != "data.name" {
		t.Fatalf("本地已有条目被冲掉了：%+v", items)
	}
	remote, ok := got["uid-fm1"]
	if !ok {
		t.Fatalf("服务端的字段字典没落地：%+v", items)
	}
	if remote.Field != "data.list[].id" || remote.Type != "string" || remote.Description != "主键" {
		t.Fatalf("落地内容不对：%+v", remote)
	}
}

// 门面的三个方法 + 必填校验。
func TestCollectionFieldMappingCRUD(t *testing.T) {
	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	if list, err := coll.ListFieldMappings(); err != nil || len(list) != 0 {
		t.Fatalf("初始应为空：%v %v", list, err)
	}
	if err := coll.SaveFieldMappings([]FieldMapping{
		{UID: "f1", Request: "data.id", Mappings: map[string]string{"type": "int64", "description": "主键"}},
	}); err != nil {
		t.Fatalf("SaveFieldMappings: %v", err)
	}

	// 落盘到集合根
	raw, err := os.ReadFile(filepath.Join(dir, explorer.FieldMappingFile))
	if err != nil {
		t.Fatalf("读文件: %v", err)
	}
	if !strings.Contains(string(raw), "data.id") {
		t.Fatalf("文件内容不对：\n%s", raw)
	}

	list, err := coll.ListFieldMappings()
	if err != nil || len(list) != 1 || list[0].Request != "data.id" {
		t.Fatalf("读回不对：%+v %v", list, err)
	}
	if list[0].Mappings["type"] != "int64" {
		t.Fatalf("类型没读回：%+v", list[0])
	}

	if err := coll.DeleteFieldMapping("f1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if list, _ := coll.ListFieldMappings(); len(list) != 0 {
		t.Fatalf("删完应为空：%+v", list)
	}
	// 空列表时文件要删掉，不留空壳
	if _, err := os.Stat(filepath.Join(dir, explorer.FieldMappingFile)); !os.IsNotExist(err) {
		t.Fatalf("空字典应删文件：%v", err)
	}
}
