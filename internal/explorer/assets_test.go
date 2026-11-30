package explorer

import (
	"os"
	"path/filepath"
	"testing"
)

// 内容寻址：hash 为空则由内容算，同名命中不重写，路径在 <集合>/assets/<hash>。
func TestSaveLoadAsset(t *testing.T) {
	col := &Collection{Dir: t.TempDir()}
	data := []byte("png-bytes")

	hash, err := col.SaveAsset("", data)
	if err != nil {
		t.Fatalf("SaveAsset: %v", err)
	}
	if !IsAssetHash(hash) {
		t.Fatalf("算出的 hash 形状不对：%q", hash)
	}
	if !col.HasAsset(hash) {
		t.Fatal("保存后应判定为已存在")
	}
	if want := filepath.Join(col.Dir, "assets", hash); col.AssetPath(hash) != want {
		t.Fatalf("路径 = %q，期望 %q", col.AssetPath(hash), want)
	}

	back, err := col.LoadAsset(hash)
	if err != nil {
		t.Fatalf("LoadAsset: %v", err)
	}
	if string(back) != string(data) {
		t.Fatalf("读回不一致：%q", back)
	}

	// 同内容再存一次：命中已有文件，不报错也不改变 hash
	again, err := col.SaveAsset("", data)
	if err != nil || again != hash {
		t.Fatalf("同内容应命中同一 hash：%q %v", again, err)
	}
}

// hash 只认 64 位小写 hex —— 挡路径穿越。
func TestSaveAssetRejectsBadHash(t *testing.T) {
	col := &Collection{Dir: t.TempDir()}
	for _, bad := range []string{"../escape", "abc", "../../../etc/passwd"} {
		if _, err := col.SaveAsset(bad, []byte("x")); err == nil {
			t.Fatalf("%q 应被拒", bad)
		}
	}
	if _, err := col.SaveAsset("", nil); err == nil {
		t.Fatal("空内容应被拒")
	}
	if _, err := col.LoadAsset("../../etc/passwd"); err == nil {
		t.Fatal("读取非法 hash 应被拒")
	}
}

// 没存过的 hash：HasAsset 为假。
func TestHasAssetMissing(t *testing.T) {
	col := &Collection{Dir: t.TempDir()}
	if col.HasAsset("") {
		t.Fatal("空 hash 不该判定存在")
	}
	sum := make([]byte, 64)
	for i := range sum {
		sum[i] = 'a'
	}
	if col.HasAsset(string(sum)) {
		t.Fatal("没存过的不该判定存在")
	}
	if _, err := col.LoadAsset(string(sum)); !os.IsNotExist(err) {
		t.Fatalf("读取不存在的资源应返回 NotExist：%v", err)
	}
}
