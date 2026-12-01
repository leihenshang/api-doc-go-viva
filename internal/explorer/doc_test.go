package explorer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDocs(t *testing.T) {
	col, err := Load(filepath.Join("testdata", "docs"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := map[string]*Entry{}
	for _, entry := range col.Entries {
		got[entry.Name] = entry
	}
	// 子目录 README 不是条目；根目录 README、frontmatter 名、文件名回退都在。
	if _, hidden := got["子目录 README"]; hidden {
		t.Fatalf("子目录 README 不应成为条目：%+v", col.Entries)
	}
	want := []string{"指南", "子目录文档", "README", "手写笔记"}
	if len(col.Entries) != len(want) {
		t.Fatalf("载入 %d 条，期望 %d：%+v", len(col.Entries), len(want), col.Entries)
	}
	for i, name := range want {
		if col.Entries[i].Name != name {
			t.Errorf("第 %d 条 = %q，期望 %q", i, col.Entries[i].Name, name)
		}
		if !col.Entries[i].IsDoc() {
			t.Errorf("%s 应是文档条目", name)
		}
	}
	guide := got["指南"]
	if guide.Seq != 1 || !strings.Contains(guide.Content, "带 frontmatter 的文档") {
		t.Fatalf("frontmatter/正文解析不对：%+v", guide)
	}
	if !strings.Contains(guide.Front, "uid: viva-poc-doc-guide") {
		t.Fatalf("原始 frontmatter 应保留：%q", guide.Front)
	}
	if got["手写笔记"].Content != "随手记\n" {
		t.Fatalf("无 frontmatter 时全文即正文：%q", got["手写笔记"].Content)
	}
	if !strings.HasPrefix(got["手写笔记"].UID, "md-") {
		t.Fatalf("无 uid 时应由路径哈希生成：%q", got["手写笔记"].UID)
	}
}

func TestCreateDocAddsSuffixInsteadOfOverwriting(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\n")
	// CreateDoc 不再自动建目录：默认落点 docs/ 必须事先存在。
	if err := os.MkdirAll(filepath.Join(dir, DefaultDocFolder), 0o755); err != nil {
		t.Fatalf("建 docs 目录: %v", err)
	}

	first, err := CreateDoc(dir, "新建文档")
	if err != nil {
		t.Fatalf("CreateDoc: %v", err)
	}
	second, err := CreateDoc(dir, "新建文档")
	if err != nil {
		t.Fatalf("CreateDoc 第二次: %v", err)
	}
	if first != "docs/新建文档.md" || second != "docs/新建文档-2.md" {
		t.Fatalf("路径 = %q / %q", first, second)
	}
	body, err := os.ReadFile(filepath.Join(dir, "docs", "新建文档.md"))
	if err != nil {
		t.Fatalf("读新文档: %v", err)
	}
	if !strings.HasPrefix(string(body), "# 新建文档") {
		t.Fatalf("新文档正文 = %q", body)
	}
	if _, err := CreateDoc(dir, "../逃逸"); err == nil {
		t.Fatal("非法名字应被拒绝")
	}
}

func TestSaveDocKeepsFrontmatter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docs")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	original := "---\nuid: u1\nname: 标题\n---\n旧正文\n"
	if err := os.WriteFile(filepath.Join(path, "a.md"), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	front := "---\nuid: u1\nname: 标题\n---\n"
	if err := SaveDoc(dir, "docs/a.md", front, "新正文\n"); err != nil {
		t.Fatalf("SaveDoc: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(path, "a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != front+"新正文\n" {
		t.Fatalf("保存结果 = %q", data)
	}
	info, err := os.Stat(filepath.Join(path, "a.md"))
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("权限应保持 0644：%v %v", info, err)
	}
	if err := SaveDoc(dir, "../escape.md", "", "x"); err == nil {
		t.Fatal("越界路径应被拒绝")
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录 %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写 %s: %v", path, err)
	}
}

// newDocCollection 造一个只有清单的集合：不预建 docs/，专门验证「不自动建目录」。
func newDocCollection(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: 分组文档集合\n")
	return dir
}

// TestCreateDocInExistingArbitraryFolder 分组目录在集合根下（不是 docs/<folder>）：
// 真实落盘、Load 能扫到、重名补 -2，且不碰 docs/。
func TestCreateDocInExistingArbitraryFolder(t *testing.T) {
	dir := newDocCollection(t)
	folder := filepath.Join(dir, "申诉管理")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatalf("建分组目录: %v", err)
	}
	write(t, filepath.Join(folder, "folder.yml"), "info:\n  name: 申诉管理\nseq: 1\n")

	rel, err := CreateDocIn(dir, "申诉管理", "说明")
	if err != nil {
		t.Fatalf("CreateDocIn: %v", err)
	}
	if rel != "申诉管理/说明.md" {
		t.Fatalf("相对路径 = %q，期望 申诉管理/说明.md", rel)
	}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("读新文档: %v", err)
	}
	if !strings.HasPrefix(string(data), "# 说明\n\n") {
		t.Fatalf("标题行不对: %q", data)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "申诉管理", "说明.md")); !os.IsNotExist(err) {
		t.Fatalf("不该落到 docs/申诉管理/：%v", err)
	}

	rel2, err := CreateDocIn(dir, "申诉管理", "说明")
	if err != nil || rel2 != "申诉管理/说明-2.md" {
		t.Fatalf("重名应补 -2：rel=%q err=%v", rel2, err)
	}
	col, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	found := 0
	for _, entry := range col.Entries {
		if entry.File == rel || entry.File == rel2 {
			if !entry.IsDoc() {
				t.Fatalf("%s 不是文档条目：%+v", entry.File, entry)
			}
			found++
		}
	}
	if found != 2 {
		t.Fatalf("Load 只扫到 %d 篇分组文档，期望 2：%+v", found, col.Entries)
	}
}

// TestCreateDocInNestedFolder 多级分组也按相对集合根解析。
func TestCreateDocInNestedFolder(t *testing.T) {
	dir := newDocCollection(t)
	if err := os.MkdirAll(filepath.Join(dir, "交易", "申诉"), 0o755); err != nil {
		t.Fatalf("建多级目录: %v", err)
	}
	rel, err := CreateDocIn(dir, "交易/申诉", "流程")
	if err != nil || rel != "交易/申诉/流程.md" {
		t.Fatalf("多级分组 rel=%q err=%v", rel, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "交易", "申诉", "流程.md")); err != nil {
		t.Fatalf("多级分组没落盘：%v", err)
	}
}

// TestCreateDocInMissingFolderReportsAndDoesNotCreate 目录不存在：明确报错且不创建。
func TestCreateDocInMissingFolderReportsAndDoesNotCreate(t *testing.T) {
	dir := newDocCollection(t)
	_, err := CreateDocIn(dir, "申诉管理", "说明")
	if err == nil {
		t.Fatal("目标目录不存在时应报错")
	}
	for _, want := range []string{"申诉管理", "目标目录不存在", "请先创建目录", "请先创建该目录再创建文档"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误文案缺少 %q：%v", want, err)
		}
	}
	for _, rel := range []string{"申诉管理", "docs", filepath.Join("docs", "申诉管理")} {
		if _, statErr := os.Stat(filepath.Join(dir, rel)); !os.IsNotExist(statErr) {
			t.Fatalf("不该自动创建 %s：%v", rel, statErr)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("集合里多出了文件：%v %+v", err, entries)
	}
}

// TestCreateDocDefaultFolderMissing 老调用（folder 为空）遇到 docs/ 不存在也报错，不偷偷建。
func TestCreateDocDefaultFolderMissing(t *testing.T) {
	dir := newDocCollection(t)
	if _, err := CreateDoc(dir, "说明"); err == nil {
		t.Fatal("docs/ 不存在时应报错")
	} else {
		for _, want := range []string{"docs", "请先创建目录"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("错误文案缺少 %q：%v", want, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, DefaultDocFolder)); !os.IsNotExist(err) {
		t.Fatalf("docs/ 不该被自动创建：%v", err)
	}
}

// TestCreateDocDefaultFolderExistsKeepsLegacy 旧行为不回归：docs/ 已存在时仍落 docs/ 且 -2 生效。
func TestCreateDocDefaultFolderExistsKeepsLegacy(t *testing.T) {
	dir := newDocCollection(t)
	if err := os.MkdirAll(filepath.Join(dir, DefaultDocFolder), 0o755); err != nil {
		t.Fatalf("建 docs: %v", err)
	}
	first, err := CreateDoc(dir, "说明")
	if err != nil || first != "docs/说明.md" {
		t.Fatalf("首篇 rel=%q err=%v", first, err)
	}
	second, err := CreateDocIn(dir, "", "说明")
	if err != nil || second != "docs/说明-2.md" {
		t.Fatalf("第二篇 rel=%q err=%v", second, err)
	}
}

// TestCreateDocInRejectsIllegalFolders 逐项验证路径校验：任何非法输入都不落盘。
func TestCreateDocInRejectsIllegalFolders(t *testing.T) {
	for _, folder := range []string{"/abs", `a\b`, "../outside", "a/../b", "a//b", ".", "   ", ".sync", "a/.sync"} {
		t.Run(folder, func(t *testing.T) {
			dir := newDocCollection(t)
			_, err := CreateDocIn(dir, folder, "坏文档")
			if err == nil {
				t.Fatalf("folder %q 应被拒绝", folder)
			}
			if !strings.Contains(err.Error(), "不合法") {
				t.Fatalf("folder %q 的错误没指出非法点：%v", folder, err)
			}
			entries, readErr := os.ReadDir(dir)
			if readErr != nil || len(entries) != 1 {
				t.Fatalf("folder %q 不该落盘：%v %+v", folder, readErr, entries)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "..", "outside")); !os.IsNotExist(statErr) {
				t.Fatalf("folder %q 写到了集合外：%v", folder, statErr)
			}
		})
	}
}

// TestCreateDocInRejectsSymlinkEscape 符号链接指向集合外时拒绝；
// 指向集合内的正常链接不应被误伤。
func TestCreateDocInRejectsSymlinkEscape(t *testing.T) {
	dir := newDocCollection(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "外链")); err != nil {
		t.Fatalf("建外部 symlink: %v", err)
	}
	if _, err := CreateDocIn(dir, "外链", "越界文档"); err == nil ||
		!strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("指向集合外的 symlink 应被拒绝：%v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "越界文档.md")); !os.IsNotExist(err) {
		t.Fatalf("集合外被写入了文件：%v", err)
	}

	inside := filepath.Join(dir, "真目录")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatalf("建集合内目录: %v", err)
	}
	if err := os.Symlink(inside, filepath.Join(dir, "内链")); err != nil {
		t.Fatalf("建内部 symlink: %v", err)
	}
	if rel, err := CreateDocIn(dir, "内链", "正常文档"); err != nil || rel != "内链/正常文档.md" {
		t.Fatalf("集合内 symlink 应可用：rel=%q err=%v", rel, err)
	}
	if _, err := os.Stat(filepath.Join(inside, "正常文档.md")); err != nil {
		t.Fatalf("集合内 symlink 没落盘：%v", err)
	}

	// 中间段 symlink：`中间段` 指向集合外且其下 b/ 真实存在，folder=中间段/b 也必须被拒。
	midOutside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(midOutside, "b"), 0o755); err != nil {
		t.Fatalf("建集合外 b/: %v", err)
	}
	if err := os.Symlink(midOutside, filepath.Join(dir, "中间段")); err != nil {
		t.Fatalf("建中间段 symlink: %v", err)
	}
	if _, err := CreateDocIn(dir, "中间段/b", "越界文档2"); err == nil ||
		!strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("中间段 symlink 越界应被拒绝：%v", err)
	}
	if _, err := os.Stat(filepath.Join(midOutside, "b", "越界文档2.md")); !os.IsNotExist(err) {
		t.Fatalf("中间段 symlink 把文件写到集合外了：%v", err)
	}
}

// TestCreateDocInRejectsFileAsFolder folder 指向文件而不是目录时明确报错。
func TestCreateDocInRejectsFileAsFolder(t *testing.T) {
	dir := newDocCollection(t)
	write(t, filepath.Join(dir, "申诉管理"), "这是文件不是目录")
	_, err := CreateDocIn(dir, "申诉管理", "说明")
	if err == nil {
		t.Fatal("folder 指向文件时应报错")
	}
	for _, want := range []string{"不是目录", "申诉管理", "请先创建目录"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误文案缺少 %q：%v", want, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "申诉管理"))
	if err != nil || string(data) != "这是文件不是目录" {
		t.Fatalf("原文件被改动：%q %v", data, err)
	}
}

// TestCreateDocInRejectsIllegalNames 名称校验（分隔符 / 超长）保留且不落盘。
func TestCreateDocInRejectsIllegalNames(t *testing.T) {
	dir := newDocCollection(t)
	if err := os.MkdirAll(filepath.Join(dir, DefaultDocFolder), 0o755); err != nil {
		t.Fatalf("建 docs: %v", err)
	}
	for _, name := range []string{"a/b", `a\b`, strings.Repeat("长", 121)} {
		if _, err := CreateDocIn(dir, "", name); err == nil ||
			!strings.Contains(err.Error(), "文档名不合法") {
			t.Fatalf("name %q 应被现有校验拒绝：%v", name, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, DefaultDocFolder))
	if err != nil || len(entries) != 0 {
		t.Fatalf("非法名字不该落盘：%v %+v", err, entries)
	}
}
