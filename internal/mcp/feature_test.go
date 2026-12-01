package mcp

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// receiptField 从一行「key=value key2=value2」回执里取一个字段值。
func receiptField(text, key string) string {
	parts := strings.SplitN(text, key+"=", 2)
	if len(parts) < 2 {
		return ""
	}
	fields := strings.Fields(parts[1])
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// toolErrorText 取工具失败时的文本（SDK 可能走 IsError 结果，也可能直接返回 error）。
func toolErrorText(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if res == nil {
		return ""
	}
	var b strings.Builder
	for _, part := range res.Content {
		if text, ok := part.(*sdk.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

// TestCreateDocInFolder 文档按 create_request 同款语义落在集合根下的分组目录，
// list_docs 按 folder 能查到，路径穿越 / 目录不存在被拒绝。
func TestCreateDocInFolder(t *testing.T) {
	dir := writeCollection(t)
	if err := os.MkdirAll(filepath.Join(dir, "申诉管理"), 0o755); err != nil {
		t.Fatalf("建分组目录: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "申诉管理", "folder.yml"), []byte("info:\n  name: 申诉管理\n"), 0o644); err != nil {
		t.Fatalf("写 folder.yml: %v", err)
	}
	cs := openSession(t, func() []string { return []string{dir} })

	created := toolText(t, cs, "create_doc", map[string]any{
		"folder": "申诉管理", "name": "接入说明", "content": "# 说明\n通知单号在这里。",
	})
	if !strings.Contains(created, "申诉管理/接入说明.md") || strings.Contains(created, "docs/申诉管理/") {
		t.Fatalf("create_doc = %q", created)
	}
	if receiptField(created, "group") != "申诉管理" {
		t.Fatalf("回执 group 不是最终目录：%q", created)
	}
	if _, err := os.Stat(filepath.Join(dir, "申诉管理", "接入说明.md")); err != nil {
		t.Fatalf("文件没落到 申诉管理/：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "申诉管理", "接入说明.md")); !os.IsNotExist(err) {
		t.Fatalf("不该再落到 docs/申诉管理/：%v", err)
	}
	if docs := toolText(t, cs, "list_docs", map[string]any{"folder": "申诉管理"}); !strings.Contains(docs, "申诉管理/接入说明.md") {
		t.Fatalf("list_docs folder 过滤 = %q", docs)
	}
	for _, bad := range []string{"../越界", "/abs", `a\b`, "a//b"} {
		if errText := toolErrorText(t, cs, "create_doc", map[string]any{
			"folder": bad, "name": "坏文档",
		}); !strings.Contains(errText, "不合法") {
			t.Fatalf("folder %q 没被拒绝：%q", bad, errText)
		}
	}

	// 目录不存在：按新语义明确报错，并且绝不创建该目录。
	missing := "未建的分组"
	errText := toolErrorText(t, cs, "create_doc", map[string]any{
		"folder": missing, "name": "说明",
	})
	for _, want := range []string{missing, "目标目录不存在", "请先创建目录"} {
		if !strings.Contains(errText, want) {
			t.Fatalf("目录不存在的错误缺少 %q：%q", want, errText)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, missing)); !os.IsNotExist(err) {
		t.Fatalf("不存在的分组目录被自动创建了：%v", err)
	}
}

// TestCreateRequestBodyAndDocs json 体、form 体、概述与详细说明都能从 get_request 读回。
func TestCreateRequestBodyAndDocs(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	jsonText := toolText(t, cs, "create_request", map[string]any{
		"name": "提交申诉", "method": "POST", "url": "http://example.invalid/appeal",
		"body_type": "json", "body": `{"reason":"重复扣费"}`,
		"description": "提交一笔申诉", "docs": "## 详细说明\n需要订单号",
		"headers": map[string]any{"X-App": "viva"},
	})
	rel := strings.Fields(strings.SplitN(jsonText, "\n", 2)[0])[1]
	got := toolText(t, cs, "get_request", map[string]any{"path": rel})
	for _, want := range []string{"概述：提交一笔申诉", "请求体（json）", `{"reason":"重复扣费"}`,
		"文档：", "需要订单号", "X-App: viva"} {
		if !strings.Contains(got, want) {
			t.Fatalf("get_request 缺少 %q：\n%s", want, got)
		}
	}

	formText := toolText(t, cs, "create_request", map[string]any{
		"name": "表单提交", "method": "POST", "url": "http://example.invalid/form",
		"body_type": "form", "body": `{"a":"1","b":"2"}`,
	})
	formRel := strings.Fields(strings.SplitN(formText, "\n", 2)[0])[1]
	formGot := toolText(t, cs, "get_request", map[string]any{"path": formRel})
	if !strings.Contains(formGot, "请求体（form）") || !strings.Contains(formGot, "a = 1") || !strings.Contains(formGot, "b = 2") {
		t.Fatalf("form 体没落盘：\n%s", formGot)
	}
	if bad := toolErrorText(t, cs, "create_request", map[string]any{
		"name": "坏表单", "method": "POST", "url": "http://example.invalid/x", "body_type": "form", "body": "not-json",
	}); !strings.Contains(bad, "JSON 对象") {
		t.Fatalf("form 解析失败应给出清楚错误：%q", bad)
	}
	if bad := toolErrorText(t, cs, "create_request", map[string]any{
		"name": "坏类型", "method": "POST", "url": "http://example.invalid/x", "body_type": "yaml",
	}); !strings.Contains(bad, "body_type") {
		t.Fatalf("未知 body_type 应列出合法值：%q", bad)
	}
}

// TestSearchCoversDocBody 搜索命中文档正文时标注「命中：正文」；名称命中标注原四字段。
func TestSearchCoversDocBody(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })
	toolText(t, cs, "create_doc", map[string]any{"name": "文档A", "content": "正文里有通知单号 ABC。"})

	hits := toolText(t, cs, "search_requests", map[string]any{"query": "通知单号"})
	if !strings.Contains(hits, "命中：正文") {
		t.Fatalf("正文搜索没标注命中字段：%q", hits)
	}
	nameHits := toolText(t, cs, "search_requests", map[string]any{"query": "登录"})
	if !strings.Contains(nameHits, "命中：名称/路径/方法/地址") {
		t.Fatalf("名称搜索没标注命中字段：%q", nameHits)
	}
}

// TestStableWorkspaceAlias 同一目录别名稳定、不同目录不同、按名称仍能解析。
func TestStableWorkspaceAlias(t *testing.T) {
	dir := writeCollection(t)
	other := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir, other} })

	aliasRe := regexp.MustCompile(`ws_[0-9a-f]{8}`)
	first := aliasRe.FindString(toolText(t, cs, "list_workspaces", nil))
	second := aliasRe.FindString(toolText(t, cs, "list_workspaces", nil))
	if first == "" || first != second {
		t.Fatalf("别名应跨调用稳定：%q / %q", first, second)
	}
	all := aliasRe.FindAllString(toolText(t, cs, "list_workspaces", nil), -1)
	if len(all) < 2 || all[0] == all[1] {
		t.Fatalf("不同目录别名不该相同：%v", all)
	}
	if got := toolText(t, cs, "list_requests", map[string]any{"workspace": "验证集合"}); !strings.Contains(got, "用户/登录.yml") {
		t.Fatalf("按集合名解析失败：%q", got)
	}
	if errText := toolErrorText(t, cs, "list_requests", map[string]any{"workspace": first}); strings.Contains(errText, "找不到工作区") {
		t.Fatalf("按别名解析失败：%q", errText)
	}

	empty := openSession(t, func() []string { return nil })
	msg := toolErrorText(t, empty, "list_requests", nil)
	for _, want := range []string{"打开集合目录", "MCP 设置", "list_workspaces"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("无工作区提示缺少 %q：%q", want, msg)
		}
	}
}

// TestURLVariableWarning 未定义变量给出可操作提示；定义了就不提示。
func TestURLVariableWarning(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	first := toolText(t, cs, "create_request", map[string]any{
		"name": "占位地址", "method": "GET", "url": "{{baseUrl}}/api",
	})
	for _, want := range []string{"URL 变量未定义：baseUrl", "set_env_var"} {
		if !strings.Contains(first, want) {
			t.Fatalf("缺变量提示缺少 %q：%q", want, first)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "占位地址.yml")); err != nil {
		t.Fatalf("缺变量也该创建请求：%v", err)
	}

	toolText(t, cs, "create_env", map[string]any{
		"name": "dev", "vars": map[string]any{"baseUrl": "http://127.0.0.1:28083"},
	})
	second := toolText(t, cs, "create_request", map[string]any{
		"name": "已定义地址", "method": "GET", "url": "{{baseUrl}}/api",
	})
	if strings.Contains(second, "URL 变量未定义") {
		t.Fatalf("变量已定义就不该提示：%q", second)
	}
}

// TestURLVariableWarningUsesDefaultEnv 提示口径必须跟 send_request 一致：
// 变量定义在别的环境不能掩盖默认环境里的缺失（否则创建不提示、发送才失败）。
func TestURLVariableWarningUsesDefaultEnv(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })
	toolText(t, cs, "create_env", map[string]any{
		"name": "aaa", "vars": map[string]any{"other": "x"},
	})
	toolText(t, cs, "create_env", map[string]any{
		"name": "zzz", "vars": map[string]any{"baseUrl": "http://example.invalid"},
	})

	text := toolText(t, cs, "create_request", map[string]any{
		"name": "跨环境", "method": "GET", "url": "{{baseUrl}}/x",
	})
	if !strings.Contains(text, "URL 变量未定义：baseUrl") || !strings.Contains(text, "环境 aaa") {
		t.Fatalf("默认环境缺变量时应提示并说明按哪个环境解析：%q", text)
	}
}

// TestSetEnvVarKeepsDisabledState 改变量值不该静默重新启用用户禁用的变量。
func TestSetEnvVarKeepsDisabledState(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })
	toolText(t, cs, "create_env", map[string]any{
		"name": "dev", "vars": map[string]any{"baseUrl": "http://a.invalid"},
	})
	vars, err := explorer.LoadEnvVars(dir, "dev")
	if err != nil || len(vars) != 1 {
		t.Fatalf("LoadEnvVars: %v %+v", err, vars)
	}
	vars[0].Enabled = false
	if err := explorer.SaveEnvAll(dir, "dev", vars); err != nil {
		t.Fatalf("SaveEnvAll: %v", err)
	}

	text := toolText(t, cs, "set_env_var", map[string]any{
		"env": "dev", "name": "baseUrl", "value": "http://b.invalid",
	})
	if !strings.Contains(text, "禁用状态") {
		t.Fatalf("应告知变量仍是禁用状态：%q", text)
	}
	after, err := explorer.LoadEnvVars(dir, "dev")
	if err != nil || len(after) != 1 || after[0].Enabled || after[0].Value != "http://b.invalid" {
		t.Fatalf("禁用状态应保留且值已更新：%v %+v", err, after)
	}
	created := toolText(t, cs, "create_request", map[string]any{
		"name": "禁用变量", "method": "GET", "url": "{{baseUrl}}/x",
	})
	if !strings.Contains(created, "URL 变量未定义：baseUrl") {
		t.Fatalf("禁用变量不该算已定义：%q", created)
	}
}

// TestDetailedNameErrors 名称带斜杠时说明原因，并告诉调用方用 folder 参数。
func TestDetailedNameErrors(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	for _, tc := range []struct {
		tool, prefix string
		args         map[string]any
	}{
		{"create_doc", "文档名不合法", map[string]any{"name": "申诉管理/接口.md"}},
		{"create_request", "名称含非法字符", map[string]any{"name": "申诉管理/接口.md", "method": "GET", "url": "http://example.invalid/x"}},
	} {
		msg := toolErrorText(t, cs, tc.tool, tc.args)
		for _, want := range []string{tc.prefix, "路径分隔符", "folder 参数", "例如"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("%s 的错误缺少 %q：%q", tc.tool, want, msg)
			}
		}
	}
}

// TestMoveAndRenameRequest 移动后新路径可找到；重命名后文件名与 info.name 都更新。
func TestMoveAndRenameRequest(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })
	toolText(t, cs, "create_group", map[string]any{"name": "申诉"})
	toolText(t, cs, "create_group", map[string]any{"name": "归档"})

	toolText(t, cs, "create_request", map[string]any{"name": "待处理", "folder": "申诉", "method": "GET", "url": "http://example.invalid/x"})
	oldRel := "申诉/待处理.yml"
	toolText(t, cs, "move_request", map[string]any{"path": oldRel, "folder": "归档"})
	newRel := "归档/待处理.yml"
	moved := findRequest(dir, newRel)
	if moved == nil || moved.Payload == nil {
		t.Fatalf("移动后 findRequest 找不到新路径 %q", newRel)
	}

	text := toolText(t, cs, "rename_request", map[string]any{"path": newRel, "name": "已处理"})
	renamedRel := strings.Fields(strings.SplitN(text, "path=", 2)[1])[0]
	if renamedRel != "归档/已处理.yml" {
		t.Fatalf("重命名返回路径 = %q", renamedRel)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(renamedRel))); err != nil {
		t.Fatalf("磁盘文件名没更新：%v", err)
	}
	entry := findRequest(dir, renamedRel)
	if entry == nil || entry.Payload.Info.Name != "已处理" {
		t.Fatalf("info.name 没更新：%+v", entry)
	}
	if id := receiptField(text, "id"); id == "" || id == "—" || id != entry.Payload.Meta.UID {
		t.Fatalf("重命名回执 id 应等于磁盘 meta.uid：回执=%q 磁盘=%q", id, entry.Payload.Meta.UID)
	}
}

// TestCreateStructuredReceipt 创建回执带 path/name/id/group，请求还有 method/url/headers。
func TestCreateStructuredReceipt(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })
	toolText(t, cs, "create_group", map[string]any{"name": "分组"})
	// 夹具确实建出了目录：新语义下 create_doc(folder=分组) 依赖它已存在。
	if _, err := os.Stat(filepath.Join(dir, "分组")); err != nil {
		t.Fatalf("create_group 没建出分组目录：%v", err)
	}

	req := toolText(t, cs, "create_request", map[string]any{
		"name": "结构化", "folder": "分组", "method": "GET", "url": "http://example.invalid/x",
	})
	for _, want := range []string{"path=", "name=", "id=", "group=", "method=", "url=", "headers="} {
		if !strings.Contains(req, want) {
			t.Fatalf("请求回执缺少 %q：%q", want, req)
		}
	}
	// 请求的 uid 在 meta.uid，Entry.UID 是空的：回执必须给出非空且与磁盘一致的 id。
	id := receiptField(req, "id")
	if id == "" || id == "—" {
		t.Fatalf("请求回执的 id 不该为空：%q", req)
	}
	entry := findRequest(dir, receiptField(req, "path"))
	if entry == nil || entry.Payload.Meta.UID != id {
		t.Fatalf("请求回执 id=%q 与磁盘 meta.uid 不一致：%+v", id, entry)
	}
	doc := toolText(t, cs, "create_doc", map[string]any{"name": "结构化文档", "folder": "分组"})
	for _, want := range []string{"path=", "name=", "id=", "group="} {
		if !strings.Contains(doc, want) {
			t.Fatalf("文档回执缺少 %q：%q", want, doc)
		}
	}
	if docID := receiptField(doc, "id"); docID == "" || docID == "—" {
		t.Fatalf("文档回执的 id 不该为空：%q", doc)
	}
	if receiptField(doc, "group") != "分组" || !strings.Contains(doc, "分组/结构化文档.md") {
		t.Fatalf("文档回执的路径/分组不对：%q", doc)
	}
}

// TestBatchCreateAndImportOpenAPI 批量建两条；一份最小 OpenAPI 导入出一条请求。
func TestBatchCreateAndImportOpenAPI(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	batch := toolText(t, cs, "create_requests", map[string]any{"requests": []any{
		map[string]any{"name": "批量一", "method": "GET", "url": "http://example.invalid/1"},
		map[string]any{"name": "坏/名字", "method": "GET", "url": "http://example.invalid/bad"},
		map[string]any{"name": "批量二", "method": "GET", "url": "http://example.invalid/2"},
	}})
	if !strings.Contains(batch, "成功 2 条") || !strings.Contains(batch, "失败 1 条") {
		t.Fatalf("批量结果不对：%q", batch)
	}
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	names := map[string]bool{}
	for _, entry := range col.Entries {
		names[entry.Name] = true
	}
	if !names["批量一"] || !names["批量二"] {
		t.Fatalf("批量请求没落盘：%v", names)
	}

	doc := `{"openapi":"3.0.0","info":{"title":"示例","version":"1.0.0"},"paths":{"/ping":{"get":{"summary":"Ping","responses":{"200":{"description":"ok"}}}}}}`
	imported := toolText(t, cs, "import_openapi", map[string]any{
		"content": doc, "base": "http://example.invalid/api",
	})
	if !strings.Contains(imported, "Folders=0") || !strings.Contains(imported, "Requests=1") {
		t.Fatalf("导入结果不对：%q", imported)
	}
	col, err = explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	found := false
	for _, entry := range col.Entries {
		if entry.Name == "Ping" {
			found = true
		}
	}
	if !found {
		t.Fatalf("OpenAPI 请求没落盘：%+v", col.Entries)
	}
}
