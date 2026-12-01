package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// writeCollection 造一个最小集合：清单 + 一条请求 + 一篇文档。
func writeCollection(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("建目录 %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("写文件 %s: %v", full, err)
		}
	}
	write("opencollection.yml", "opencollection: 1.0.0\ninfo:\n  name: 验证集合\n")
	write("用户/登录.yml", `info:
  name: 登录
  type: http
  seq: 1
summary: 账号密码换令牌
http:
  method: POST
  url: http://example.invalid/login
  headers:
    - name: Content-Type
      value: application/json
      enabled: true
  params:
    - name: page
      value: "1"
      enabled: true
  body:
    type: json
    raw: '{"user":"a"}'
docs: |-
  ## 说明
  登录接口。
`)
	write("docs/指南.md", "---\nname: 指南\n---\n# 指南\n正文。\n")
	return dir
}

// openSession 建一个内存传输的 MCP 会话（与服务端真实握手）。
func openSession(t *testing.T, dirs func() []string) *sdk.ClientSession {
	t.Helper()
	server, err := NewServer(Config{Service: &Service{Roots: dirs}})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t1, t2 := sdk.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatalf("server.Connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0.0.1"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// toolText 调用一个工具并取出第一段文本。
func toolText(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("调用 %s: %v", name, err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s 没有返回内容", name)
	}
	text, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("%s 返回的不是文本：%T", name, res.Content[0])
	}
	return text.Text
}

// TestRegistersTheFiveTools 工具集与 Wails 版的只读 + 发送子集一致。
func TestRegistersTheFiveTools(t *testing.T) {
	cs := openSession(t, func() []string { return nil })
	res, err := cs.ListTools(context.Background(), &sdk.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	for _, want := range []string{"list_workspaces", "list_requests", "get_request", "get_doc", "send_request"} {
		if !got[want] {
			t.Fatalf("缺少工具 %s（实际 %v）", want, got)
		}
	}
	// 补齐移动 / 重命名 / 批量创建 / OpenAPI 导入后共 30 个。
	if len(got) != 30 {
		t.Fatalf("应有 30 个工具，实际 %d 个：%v", len(got), got)
	}
}

// TestListAndReadTools 走一遍读取链路：工作区 → 列表 → 请求定义 → 文档。
func TestListAndReadTools(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	list := toolText(t, cs, "list_workspaces", nil)
	// 别名按目录哈希生成，不再依赖打开顺序；只断言前缀与集合名。
	if !strings.Contains(list, "ws_") || !strings.Contains(list, "验证集合") {
		t.Fatalf("list_workspaces = %q", list)
	}
	if strings.Contains(list, dir) {
		t.Fatalf("工作区列表不该暴露真实路径：%q", list)
	}

	entries := toolText(t, cs, "list_requests", map[string]any{})
	if !strings.Contains(entries, "用户/登录.yml") || !strings.Contains(entries, "docs/指南.md") {
		t.Fatalf("list_requests = %q", entries)
	}

	request := toolText(t, cs, "get_request", map[string]any{"path": "用户/登录.yml"})
	for _, want := range []string{"POST", "http://example.invalid/login", "Content-Type", "page", `{"user":"a"}`} {
		if !strings.Contains(request, want) {
			t.Fatalf("get_request 缺少 %q：\n%s", want, request)
		}
	}

	doc := toolText(t, cs, "get_doc", map[string]any{"path": "docs/指南.md"})
	if !strings.Contains(doc, "# 指南") {
		t.Fatalf("get_doc = %q", doc)
	}
}

// TestPathEscapeRejected 工具入参只能是集合内的相对路径。
func TestPathEscapeRejected(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })
	for _, bad := range []string{"../secret.yml", "/etc/passwd"} {
		res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
			Name: "get_request", Arguments: map[string]any{"path": bad},
		})
		// 工具错误由 SDK 包成 IsError 结果（也可能直接返回 error），两种都算拒绝。
		if err == nil && res != nil && !res.IsError {
			t.Fatalf("路径 %q 应被拒绝", bad)
		}
	}
}

// TestNoWorkspaceIsAnAnswer 没打开集合时给出可读提示而不是空指针。
func TestNoWorkspaceIsAnAnswer(t *testing.T) {
	cs := openSession(t, func() []string { return nil })
	text := toolText(t, cs, "list_workspaces", nil)
	if !strings.Contains(text, "没有可访问的集合") {
		t.Fatalf("list_workspaces = %q", text)
	}
}

// TestReadOnlyHidesWriteTools 只读模式：写工具与发送工具都不注册。
func TestReadOnlyHidesWriteTools(t *testing.T) {
	svc := &Service{Roots: func() []string { return nil }}
	server, err := NewServer(Config{Service: svc, ReadOnly: true})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	names := toolNames(t, server)
	for _, hidden := range []string{
		"save_request", "create_request", "move_request", "rename_request",
		"create_requests", "import_openapi", "set_env_var", "send_request", "run_collection",
		"delete_request", "delete_requests", "create_group", "rename_group", "delete_group",
		"create_doc", "update_doc", "delete_doc", "save_example", "delete_example",
		"create_env", "rename_env", "delete_env",
	} {
		if names[hidden] {
			t.Fatalf("只读模式下不该有 %s：%v", hidden, names)
		}
	}
	if !names["list_requests"] || !names["list_envs"] || !names["search_requests"] || !names["list_docs"] {
		t.Fatalf("读工具应仍在：%v", names)
	}
}

// TestGroupsFilterTools 只勾「环境变量」时，只剩环境相关工具。
func TestGroupsFilterTools(t *testing.T) {
	svc := &Service{Roots: func() []string { return nil }}
	server, err := NewServer(Config{Service: svc, Groups: []string{GroupEnv}})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	names := toolNames(t, server)
	if !names["list_envs"] {
		t.Fatalf("环境组应包含 list_envs：%v", names)
	}
	if names["list_requests"] || names["get_doc"] {
		t.Fatalf("别的组不该注册：%v", names)
	}
	// 写工具属于「写」组，没勾就不该出现。
	if names["set_env_var"] {
		t.Fatalf("没勾写组不该有 set_env_var：%v", names)
	}
}

// TestAuditMasksSecrets 审计落盘时把 token / password 之类的值打码。
func TestAuditMasksSecrets(t *testing.T) {
	dir := t.TempDir()
	audit := NewAudit(filepath.Join(dir, "audit.jsonl"))
	audit.Record("set_env_var", true, SetEnvArgs{
		Env: "dev", Name: "token", Value: "super-secret",
	}, time.Now(), errors.New("boom"))

	entries := audit.Load()
	if len(entries) != 1 || entries[0].Tool != "set_env_var" || entries[0].OK {
		t.Fatalf("审计记录不对：%+v", entries)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
	if err != nil {
		t.Fatalf("读审计文件: %v", err)
	}
	if strings.Contains(string(raw), "super-secret") {
		t.Fatalf("敏感值没打码：%s", raw)
	}
	if !strings.Contains(string(raw), "••••") {
		t.Fatalf("应留下打码标记：%s", raw)
	}
	// 敏感词要按「包含」匹配：api_token / user_password 这类命名最常见，
	// 之前只有 name 恰好等于 token 才打码，这些全漏。
	for _, name := range []string{"api_token", "user_password", "X-API-KEY"} {
		audit.Record("set_env_var", true, SetEnvArgs{
			Env: "dev", Name: name, Value: "leaky-" + name,
		}, time.Now(), nil)
	}
	if raw2, _ := os.ReadFile(filepath.Join(dir, "audit.jsonl")); strings.Contains(string(raw2), "leaky-") {
		t.Fatalf("名字里含敏感词的变量值没打码：%s", raw2)
	}

	if err := audit.Clear(); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if len(audit.Load()) != 0 {
		t.Fatal("清空后不该还有记录")
	}
}

// toolNames 通过一次真实的 MCP 会话列出注册了哪些工具。
func toolNames(t *testing.T, server *sdk.Server) map[string]bool {
	t.Helper()
	ctx := context.Background()
	clientTransport, serverTransport := sdk.NewInMemoryTransports()
	go func() { _ = server.Run(ctx, serverTransport) }()
	session, err := sdk.NewClient(&sdk.Implementation{Name: "probe", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("连接: %v", err)
	}
	defer func() { _ = session.Close() }()
	list, err := session.ListTools(ctx, &sdk.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	out := map[string]bool{}
	for _, tool := range list.Tools {
		out[tool.Name] = true
	}
	return out
}

// TestWriteToolAsksConfirm 写工具执行前必须先问应用：
// Confirm 返回错误时工具不落盘，审计里也记成失败（write=true / ok=false）。
//
// 这个用例同时守住 NewServer 把 cfg.Confirm 传进 ToolOptions —— 漏传时
// 界面上永远不会弹确认框，写操作直接生效。
func TestWriteToolAsksConfirm(t *testing.T) {
	dir := writeCollection(t)
	audit := NewAudit("")
	asked := 0
	server, err := NewServer(Config{
		Service: &Service{Roots: func() []string { return []string{dir} }},
		Audit:   audit,
		Confirm: func(context.Context, string, any) error {
			asked++
			return errors.New("用户拒绝了这次写操作")
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t1, t2 := sdk.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatalf("server.Connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0.0.1"}, nil)
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	res, err := cs.CallTool(ctx, &sdk.CallToolParams{
		Name:      "create_request",
		Arguments: map[string]any{"name": "AI-拒绝测试", "method": "GET", "url": "http://example.invalid/x"},
	})
	if err != nil {
		t.Fatalf("CallTool: %v", err)
	}
	if !res.IsError {
		t.Fatalf("被拒绝的写操作应返回错误结果：%+v", res.Content)
	}
	if asked != 1 {
		t.Fatalf("写工具必须先问应用一次，实际问了 %d 次", asked)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "AI-拒绝测试.yml")); statErr == nil {
		t.Fatal("被拒绝后不该落盘")
	}
	rows := audit.Load()
	if len(rows) != 1 || !rows[0].Write || rows[0].OK {
		t.Fatalf("审计应记一条 write=true / ok=false：%+v", rows)
	}
}

// 列表里文档写「名称（路径）」、gRPC 写 GRPC：
// 之前文档只写文件名（同一篇 README 在 list_docs 里是名字、在 list_requests 里是文件名），
// gRPC 条目的方法列是空的，看不出类型。
func TestListRequestsLabelsDocsAndGRPC(t *testing.T) {
	dir := writeCollection(t)
	cs := openSession(t, func() []string { return []string{dir} })

	entries := toolText(t, cs, "list_requests", map[string]any{})
	if !strings.Contains(entries, "指南（docs/指南.md）") {
		t.Fatalf("文档应写成「名称（路径）」：\n%s", entries)
	}
	if strings.Contains(entries, "- MD  docs/指南.md") {
		t.Fatalf("还是只有文件名：\n%s", entries)
	}
}

// 变量没解析出来时，错误要带上缺了哪个变量，否则只有一句
// 「unsupported protocol scheme」——看不出该去设什么。
func TestSendRequestReportsMissingVars(t *testing.T) {
	dir := writeCollection(t)
	if err := os.WriteFile(filepath.Join(dir, "缺变量.yml"), []byte(`info:
  name: 缺变量
  type: http
  seq: 2
http:
  method: GET
  url: '{{host}}/health'
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := openSession(t, func() []string { return []string{dir} })

	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "send_request", Arguments: map[string]any{"path": "缺变量.yml"},
	})
	if err != nil {
		t.Fatalf("调用失败：%v", err)
	}
	if !res.IsError {
		t.Fatal("应当返回错误结果")
	}
	msg := ""
	for _, part := range res.Content {
		if text, ok := part.(*sdk.TextContent); ok {
			msg += text.Text
		}
	}
	if !strings.Contains(msg, "未解析变量") || !strings.Contains(msg, "host") {
		t.Fatalf("错误信息应点名缺的变量：%q", msg)
	}
	if strings.Contains(msg, "%7B%7B") {
		t.Fatalf("地址里的花括号应还原成 {{ }}：%q", msg)
	}
}
