package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// TestSearchAndListDocs 检索命中名称 / 地址，文档清单带路径。
func TestSearchAndListDocs(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	hits := toolText(t, cs, "search_requests", map[string]any{"query": "login"})
	if !strings.Contains(hits, "用户/登录.yml") || !strings.Contains(hits, "POST") {
		t.Fatalf("按地址没搜到：%q", hits)
	}
	hits = toolText(t, cs, "search_requests", map[string]any{"query": "登录"})
	if !strings.Contains(hits, "用户/登录.yml") {
		t.Fatalf("按名称没搜到：%q", hits)
	}
	if miss := toolText(t, cs, "search_requests", map[string]any{"query": "不存在的东西"}); !strings.Contains(miss, "没有匹配") {
		t.Fatalf("没命中应给人话：%q", miss)
	}

	docs := toolText(t, cs, "list_docs", map[string]any{})
	if !strings.Contains(docs, "docs/指南.md") || !strings.Contains(docs, "指南") {
		t.Fatalf("文档清单不对：%q", docs)
	}
}

// TestGroupLifecycle 新建分组 → 改名 → 删除（进回收站）。
func TestGroupLifecycle(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	created := toolText(t, cs, "create_group", map[string]any{"name": "订单"})
	if !strings.Contains(created, "订单") {
		t.Fatalf("create_group = %q", created)
	}
	if _, err := os.Stat(filepath.Join(dir, "订单")); err != nil {
		t.Fatalf("目录没建出来：%v", err)
	}

	// 分组名存在 folder.yml 里：改名只改显示名，目录名不动（与界面一致）。
	if text := toolText(t, cs, "rename_group", map[string]any{"folder": "订单", "name": "交易"}); !strings.Contains(text, "交易") {
		t.Fatalf("rename_group = %q", text)
	}
	if _, err := os.Stat(filepath.Join(dir, "订单", "folder.yml")); err != nil {
		t.Fatalf("目录不该跟着改名：%v", err)
	}
	renamed := findFolder(dir, "订单")
	if renamed == nil || renamed.Name != "交易" {
		t.Fatalf("folder.yml 里的名字没改：%+v", renamed)
	}

	if text := toolText(t, cs, "delete_group", map[string]any{"folder": "交易"}); !strings.Contains(text, "回收站") {
		t.Fatalf("delete_group = %q", text)
	}
	if _, err := os.Stat(filepath.Join(dir, "交易")); err == nil {
		t.Fatal("删掉的分组还在")
	}
	if items, err := explorer.ListTrash(dir); err != nil || len(items) == 0 {
		t.Fatalf("回收站里应有东西：%v %+v", err, items)
	}
}

// TestDocLifecycle 新建（带正文）→ 追加 → 读 → 删。
func TestDocLifecycle(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	created := toolText(t, cs, "create_doc", map[string]any{"name": "接入指南", "content": "# 接入指南\n\n先申请 token。"})
	// 回执第一行仍是「已新建文档 <path>」，后面才是结构化字段。
	rel := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(created, "\n", 2)[0], "已新建文档 "))
	if !strings.HasSuffix(rel, ".md") {
		t.Fatalf("create_doc 没给出路径：%q", created)
	}

	if text := toolText(t, cs, "update_doc", map[string]any{
		"path": rel, "content": "再配一个环境。", "append": true,
	}); !strings.Contains(text, "追加") {
		t.Fatalf("update_doc = %q", text)
	}
	body := toolText(t, cs, "get_doc", map[string]any{"path": rel})
	if !strings.Contains(body, "先申请 token") || !strings.Contains(body, "再配一个环境") {
		t.Fatalf("追加后正文不对：%q", body)
	}

	if text := toolText(t, cs, "delete_doc", map[string]any{"path": rel}); !strings.Contains(text, "回收站") {
		t.Fatalf("delete_doc = %q", text)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil {
		t.Fatal("删掉的文档还在")
	}
}

// TestExampleSaveDelete 存示例（自动带方法 / 地址）→ 列出 → 删。
func TestExampleSaveDelete(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	saved := toolText(t, cs, "save_example", map[string]any{
		"path": "用户/登录.yml", "name": "登录成功", "status": 200,
		"body": `{"token":"t-1"}`, "duration_ms": 12,
		"headers": map[string]any{"Content-Type": "application/json"},
	})
	if !strings.Contains(saved, "已保存示例") {
		t.Fatalf("save_example = %q", saved)
	}
	examples := explorer.Examples(dir, "用户/登录.yml")
	if len(examples) != 1 || examples[0].Name != "登录成功" || examples[0].Status != 200 {
		t.Fatalf("示例没落盘：%+v", examples)
	}
	if examples[0].URL != "http://example.invalid/login" || examples[0].Method != "POST" {
		t.Fatalf("示例应带上请求的方法与地址：%+v", examples[0])
	}

	list := toolText(t, cs, "list_examples", map[string]any{"path": "用户/登录.yml"})
	if !strings.Contains(list, "登录成功") {
		t.Fatalf("list_examples = %q", list)
	}

	if text := toolText(t, cs, "delete_example", map[string]any{
		"path": "用户/登录.yml", "name": "登录成功",
	}); !strings.Contains(text, "已删除示例") {
		t.Fatalf("delete_example = %q", text)
	}
	if left := explorer.Examples(dir, "用户/登录.yml"); len(left) != 0 {
		t.Fatalf("删除后还有示例：%+v", left)
	}
}

// TestEnvLifecycle 新建（带初始变量）→ 改名 → 列 → 删。
func TestEnvLifecycle(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	if text := toolText(t, cs, "create_env", map[string]any{
		"name": "staging", "vars": map[string]any{"host": "https://s.example"},
	}); !strings.Contains(text, "staging") {
		t.Fatalf("create_env = %q", text)
	}
	if text := toolText(t, cs, "rename_env", map[string]any{"old": "staging", "new": "pre"}); !strings.Contains(text, "pre") {
		t.Fatalf("rename_env = %q", text)
	}
	envs := toolText(t, cs, "list_envs", map[string]any{})
	if !strings.Contains(envs, "pre") || !strings.Contains(envs, "https://s.example") {
		t.Fatalf("改名后环境不对：%q", envs)
	}
	if text := toolText(t, cs, "delete_env", map[string]any{"name": "pre"}); !strings.Contains(text, "已删除环境") {
		t.Fatalf("delete_env = %q", text)
	}
	if names, err := explorer.ListEnvs(dir); err == nil && len(names) != 0 {
		t.Fatalf("删除后还剩环境：%v", names)
	}
}

// TestDeleteRequestsBatch 批量删除：成功的报路径，找不到的单独列出来。
func TestDeleteRequestsBatch(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	text := toolText(t, cs, "delete_requests", map[string]any{
		"paths": []any{"用户/登录.yml", "不存在.yml"},
	})
	if !strings.Contains(text, "已移入回收站 1 条") {
		t.Fatalf("批量结果不对：%q", text)
	}
	if !strings.Contains(text, "不存在.yml") {
		t.Fatalf("应列出没处理的条目：%q", text)
	}
	if _, err := os.Stat(filepath.Join(dir, "用户", "登录.yml")); err == nil {
		t.Fatal("请求还在原处")
	}
}

// TestCreateDocFolderRelativeToCollectionRoot MCP 入参 folder 按集合根解析：
// 真实落盘、回执 group/id 正确、list_docs 能查到，且不再写 docs/<folder>/。
func TestCreateDocFolderRelativeToCollectionRoot(t *testing.T) {
	dir := writeCollection(t)
	group := filepath.Join(dir, "申诉管理")
	if err := os.MkdirAll(group, 0o755); err != nil {
		t.Fatalf("建分组目录: %v", err)
	}
	if err := os.WriteFile(filepath.Join(group, "folder.yml"), []byte("info:\n  name: 申诉管理\nseq: 1\n"), 0o644); err != nil {
		t.Fatalf("写 folder.yml: %v", err)
	}
	cs := openSession(t, func() []string { return []string{dir} })

	created := toolText(t, cs, "create_doc", map[string]any{
		"folder": "申诉管理", "name": "接入说明", "content": "# 说明\n通知单号。",
	})
	for _, want := range []string{"申诉管理/接入说明.md", "path=申诉管理/接入说明.md", "group=申诉管理"} {
		if !strings.Contains(created, want) {
			t.Fatalf("回执缺少 %q：%q", want, created)
		}
	}
	if id := receiptField(created, "id"); id == "" || id == "—" {
		t.Fatalf("回执 id 不该为空：%q", created)
	}
	if _, err := os.Stat(filepath.Join(group, "接入说明.md")); err != nil {
		t.Fatalf("文件没落在分组目录：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "申诉管理", "接入说明.md")); !os.IsNotExist(err) {
		t.Fatalf("不该落在 docs/申诉管理/：%v", err)
	}
	if docs := toolText(t, cs, "list_docs", map[string]any{"folder": "申诉管理"}); !strings.Contains(docs, "申诉管理/接入说明.md") {
		t.Fatalf("list_docs folder 过滤 = %q", docs)
	}
}

// TestCreateDocMissingFolderErrorViaMCP 不存在的分组：错误文案可见，目录不被创建。
func TestCreateDocMissingFolderErrorViaMCP(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	errText := toolErrorText(t, cs, "create_doc", map[string]any{
		"folder": "不存在目录", "name": "说明",
	})
	for _, want := range []string{"不存在目录", "目标目录不存在", "请先创建目录", "请先创建该目录再创建文档"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("错误文案缺少 %q：%q", want, errText)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "不存在目录")); !os.IsNotExist(err) {
		t.Fatalf("目录被自动创建了：%v", err)
	}
}

// TestListDocsKeepsLegacyDocsPrefix 老位置 docs/<folder>/x.md 仍能被 list_docs(folder=X) 命中。
func TestListDocsKeepsLegacyDocsPrefix(t *testing.T) {
	dir := writeCollection(t)
	legacy := filepath.Join(dir, "docs", "申诉管理")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatalf("建老位置: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "老文档.md"), []byte("# 老文档\n"), 0o644); err != nil {
		t.Fatalf("写老文档: %v", err)
	}
	cs := openSession(t, func() []string { return []string{dir} })

	docs := toolText(t, cs, "list_docs", map[string]any{"folder": "申诉管理"})
	if !strings.Contains(docs, "docs/申诉管理/老文档.md") {
		t.Fatalf("老位置没被兼容：%q", docs)
	}
	// 新位置与老位置可以同时在过滤结果里出现。
	if err := os.MkdirAll(filepath.Join(dir, "申诉管理"), 0o755); err != nil {
		t.Fatalf("建新位置: %v", err)
	}
	toolText(t, cs, "create_doc", map[string]any{"folder": "申诉管理", "name": "新文档"})
	docs = toolText(t, cs, "list_docs", map[string]any{"folder": "申诉管理"})
	if !strings.Contains(docs, "docs/申诉管理/老文档.md") || !strings.Contains(docs, "申诉管理/新文档.md") {
		t.Fatalf("新旧位置没同时列出：%q", docs)
	}
}
