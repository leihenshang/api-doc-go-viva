package explorer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCreateCollectionCreatesManifestAndEnv 新建集合：目录、清单、默认环境都要有，
// 且展示名用用户输入的原文（不是目录名）。
func TestCreateCollectionCreatesManifestAndEnv(t *testing.T) {
	root := filepath.Join(t.TempDir(), "collections")
	dir, err := CreateCollection(root, "登录接口")
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		t.Fatalf("集合应建在默认根下面：%s", dir)
	}
	// 目录名是 slug（ASCII 友好），展示名才是中文——两者解耦是刻意的。
	if base := filepath.Base(dir); base != "登录接口" {
		t.Fatalf("目录名应保留可读的中文名，实际 %q", base)
	}
	manifest, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		t.Fatalf("读清单: %v", err)
	}
	if !strings.Contains(string(manifest), "登录接口") {
		t.Fatalf("清单里应写展示名：\n%s", manifest)
	}
	if _, err := os.Stat(filepath.Join(dir, "environments", defaultEnvName+".yml")); err != nil {
		t.Fatalf("应同时建出默认环境：%v", err)
	}
	// 根目录权限 0700：清单与环境里可能有明文内容，同机其他用户不该能进。
	if info, err := os.Stat(root); err != nil {
		t.Fatalf("stat root: %v", err)
	} else if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("默认根权限应为 0700，实际 %o", perm)
	}
}

// TestCreateCollectionAvoidsOverwrite 同名不覆盖：已经有一个同名集合时，新集合落到 -2。
func TestCreateCollectionAvoidsOverwrite(t *testing.T) {
	root := t.TempDir()
	first, err := CreateCollection(root, "demo")
	if err != nil {
		t.Fatalf("第一次: %v", err)
	}
	second, err := CreateCollection(root, "demo")
	if err != nil {
		t.Fatalf("第二次: %v", err)
	}
	if first == second {
		t.Fatal("同名集合不能落到同一个目录")
	}
	if base := filepath.Base(second); base != "demo-2" {
		t.Fatalf("第二个应避让成 demo-2，实际 %q", base)
	}
	// 第一个的内容不能被碰。
	if _, err := os.Stat(filepath.Join(first, manifestName)); err != nil {
		t.Fatalf("已有集合被破坏：%v", err)
	}
}

// TestCreateCollectionReusesEmptyDir 用户预先建好的空目录直接复用，不在旁边堆 -2。
func TestCreateCollectionReusesEmptyDir(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "pre"), 0o700); err != nil {
		t.Fatalf("准备空目录: %v", err)
	}
	dir, err := CreateCollection(root, "pre")
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if base := filepath.Base(dir); base != "pre" {
		t.Fatalf("应复用空目录 pre，实际 %q", base)
	}
}

// TestCreateCollectionSlug 目录名的清洗规则：空白、非法字符、Windows 保留名、空名字。
func TestCreateCollectionSlug(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"登录 接口", "登录-接口"},
		{"  a/b:c*d?e\"f<g>h|i  ", "abcdefghi"},
		{"many   spaces", "many-spaces"},
		{"..dots..", "dots"},
		{"CON", "collection-CON"},
		{"com1", "collection-com1"},
		{"   ", "collection"},
		{strings.Repeat("长", 100), strings.Repeat("长", maxSlugRunes)},
	}
	for _, tc := range cases {
		if got := slugCollectionDir(tc.name); got != tc.want {
			t.Errorf("slugCollectionDir(%q) = %q，期望 %q", tc.name, got, tc.want)
		}
	}
}

// TestCreateCollectionRejectsEmptyName 空名字直接拒绝，不建目录。
func TestCreateCollectionRejectsEmptyName(t *testing.T) {
	root := t.TempDir()
	if _, err := CreateCollection(root, "   "); err == nil {
		t.Fatal("空名字应报错")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatalf("空名字不该留下任何目录：%v", entries)
	}
}

// TestCreateCollectionKeepsExistingCollections 根目录里已有别的集合时，新集合不碰它们，
// 且根目录本身永远不会被初始化成集合（否则 Load 会把子集合当成分组）。
func TestCreateCollectionKeepsExistingCollections(t *testing.T) {
	root := t.TempDir()
	if _, err := CreateCollection(root, "one"); err != nil {
		t.Fatalf("第一个: %v", err)
	}
	if _, err := CreateCollection(root, "two"); err != nil {
		t.Fatalf("第二个: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, manifestName)); err == nil {
		t.Fatal("根目录本身不该有集合清单（子集合会被当成分组）")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read root: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("根目录下应正好两个集合，实际 %d 个", len(entries))
	}
}
