package syncengine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSyncCollection 造一个最小集合：清单 + 一条带 uid 的请求 + 一个带 uid 的分组。
func writeSyncCollection(t *testing.T) string {
	return writeSyncCollectionUID(t, "uid-users", "uid-login")
}

// writeSyncCollectionUID 指定 uid：真服务端联调要每次用新 uid，否则重复推同一个条目
// 会拿 base_rev=0 去撞服务端已有版本，稳定地报 conflict。
func writeSyncCollectionUID(t *testing.T, folderUID, requestUID string) string {
	t.Helper()
	dir := t.TempDir()
	must := func(rel, body string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	must("opencollection.yml", "opencollection: 1.0.0\ninfo:\n  name: 同步集合\n")
	must("users/login.yml", `info:
  name: 登录
  type: http
  seq: 1
meta:
  uid: `+requestUID+`

http:
  method: POST
  url: http://example.invalid/api/login
`)
	must("users/folder.yml", "info:\n  name: users\n  seq: 1\nmeta:\n  uid: "+folderUID+"\n")
	return dir
}

// 打开集合要能按文件里的 meta.uid 建索引，没同步过的条目都是脏的。
func TestOpenCollectionIndexesUIDs(t *testing.T) {
	dir := writeSyncCollection(t)
	col, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = col.Close() }()

	if _, err := col.ReadRequest("uid-login"); err != nil {
		t.Fatalf("按 uid 应能读到请求：%v", err)
	}
	if _, err := col.ReadRequest("uid-nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在的 uid 应返回 ErrNotFound，实际 %v", err)
	}

	dirty, err := col.DirtyNodes()
	if err != nil {
		t.Fatalf("DirtyNodes: %v", err)
	}
	if len(dirty) != 2 { // 请求 + 分组
		t.Fatalf("应有两个脏节点，实际 %d：%+v", len(dirty), dirty)
	}
}

// MarkSynced 之后该条目不再脏；内容改了要重新变脏。
func TestMarkSyncedClearsDirty(t *testing.T) {
	dir := writeSyncCollection(t)
	col, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = col.Close() }()

	node, err := col.nodeOf("uid-login")
	if err != nil {
		t.Fatalf("nodeOf: %v", err)
	}
	if err := col.MarkSynced("uid-login", node.Hash, 42); err != nil {
		t.Fatalf("MarkSynced: %v", err)
	}
	dirty, _ := col.DirtyNodes()
	for _, item := range dirty {
		if item.UID == "uid-login" {
			t.Fatalf("标记同步后不该再脏：%+v", item)
		}
	}

	// 改文件 → 重新变脏
	path := filepath.Join(dir, "users/login.yml")
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(data, []byte("\n# 改动\n")...), 0o644); err != nil {
		t.Fatalf("改文件: %v", err)
	}
	if err := col.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	dirty, _ = col.DirtyNodes()
	var found bool
	for _, item := range dirty {
		if item.UID == "uid-login" {
			found = true
		}
	}
	if !found {
		t.Fatal("内容变了应重新变脏（Rebuild 要保留 syncedHash 才能比出来）")
	}
}

// 待推送删除队列：加、去重、删掉已推送的。
func TestPendingDeletesQueue(t *testing.T) {
	dir := writeSyncCollection(t)
	col, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = col.Close() }()

	if got := col.LoadPendingDeletes(); len(got) != 0 {
		t.Fatalf("初始应为空：%+v", got)
	}
	if err := col.AddPendingDelete(PendingDelete{UID: "u1", Type: "request", Path: "a.yml"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := col.AddPendingDelete(PendingDelete{UID: "u1", Type: "request"}); err != nil {
		t.Fatalf("重复 Add: %v", err)
	}
	if err := col.AddPendingDelete(PendingDelete{UID: "u2", Type: "folder"}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if got := col.LoadPendingDeletes(); len(got) != 2 {
		t.Fatalf("同 uid 应去重，实际 %d：%+v", len(got), got)
	}

	if err := col.RemovePendingDeletes([]PendingDelete{{UID: "u1"}}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	left := col.LoadPendingDeletes()
	if len(left) != 1 || left[0].UID != "u2" {
		t.Fatalf("应只剩 u2：%+v", left)
	}

	if err := col.RemovePendingDeletes(left); err != nil {
		t.Fatalf("Remove all: %v", err)
	}
	if got := col.LoadPendingDeletes(); len(got) != 0 {
		t.Fatalf("清空后应为空：%+v", got)
	}
}

// 冲突副本落盘在 .sync/conflicts 下，内容包含本地与服务端两段。
func TestSaveConflictSnapshot(t *testing.T) {
	dir := writeSyncCollection(t)
	col, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = col.Close() }()

	rel, err := col.SaveConflictSnapshot("request", "uid-login", "login", "users/login.yml",
		[]byte("本地内容"), "服务端内容", 42)
	if err != nil {
		t.Fatalf("SaveConflictSnapshot: %v", err)
	}
	if !strings.HasPrefix(rel, ".sync/conflicts/") {
		t.Fatalf("副本应落在 .sync/conflicts 下：%q", rel)
	}
	raw, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("读副本: %v", err)
	}
	for _, want := range []string{"本地内容", "服务端内容", "uid-login", "42"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("副本里缺 %q：\n%s", want, raw)
		}
	}
}

// viva 没有的功能要明确报「不支持」，不能装作成功。
func TestUnsupportedFeatures(t *testing.T) {
	dir := writeSyncCollection(t)
	col, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = col.Close() }()

	if _, err := col.UpsertGlobal(Var{Name: "g"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("UpsertGlobal 应返回 ErrUnsupported，实际 %v", err)
	}
}
