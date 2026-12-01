package view

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// bearerTransport 给 MCP HTTP 客户端补上 Bearer 令牌（服务端默认拒绝无令牌请求）。
type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

// TestMCPSkipConsentSwitch 开关标签必须表达真实语义：勾上 = 跳过确认。
// 点过之后偏好变为 MCPConsentDisabled=true，confirmMCPWrite 直接放行、不排队弹窗。
func TestMCPSkipConsentSwitch(t *testing.T) {
	col, err := explorer.Load(filepath.Join("..", "explorer", "testdata", "docs"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	original := model.settings.MCPConsentDisabled
	t.Cleanup(func() {
		model.settings.MCPConsentDisabled = original
		_ = settings.Save(model.settings)
	})
	driver := openWindow(t, model)
	model.OpenMCPSettings()
	pump(t, driver)

	if !hasControl(driver, "跳过写操作确认") {
		t.Fatalf("MCP 设置里应有「跳过写操作确认」开关：%v", painted(driver))
	}
	click(t, driver, "跳过写操作确认")
	pump(t, driver)
	if !model.settings.MCPConsentDisabled {
		t.Fatal("点过「跳过写操作确认」后 MCPConsentDisabled 应为 true")
	}
	if err := model.confirmMCPWrite(context.Background(), "create_doc", nil); err != nil {
		t.Fatalf("跳过确认后不应弹窗，confirmMCPWrite 应直接返回 nil：%v", err)
	}
	if req := model.mcpConsent.take(); req != nil {
		t.Fatalf("跳过确认时不应有待确认请求：%+v", req)
	}
}

// TestMCPAfterWriteRefreshesTree MCP 写工具成功后的信号让界面重扫磁盘，
// 原本不在内存快照里的请求出现在集合树上。
func TestMCPAfterWriteRefreshesTree(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	if shows(driver, "MCP新增接口") {
		t.Fatal("刷新前不该看到新请求")
	}
	if _, err := explorer.CreateRequest(col.Dir, "", "MCP新增接口", "GET", "http://example.invalid/new"); err != nil {
		t.Fatalf("CreateRequest: %v", err)
	}
	// 走真实 AfterWrite 回调：信号 + 唤醒都收敛到 mcpAfterWrite 一处实现。
	cb := model.mcpAfterWrite()
	if cb == nil {
		t.Fatal("mcpAfterWrite 不应返回 nil")
	}
	cb("create_request", nil)
	waitFor(t, driver, "MCP新增接口")
}

// TestMCPRealWriteWakesUI 走真实 HTTP MCP 调用：startMCP 注册的 AfterWrite 回调
// 必须既能投递重扫信号、又能唤醒窗口——测试里不手动调 Invalidate。
func TestMCPRealWriteWakesUI(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := writeCollection(t, "http://example.invalid")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	addr := listener.Addr().String()
	_ = listener.Close()

	model.settings.MCPEnabled = true
	model.settings.MCPConsentDisabled = true // 跳过确认，避免测试里点弹窗
	model.settings.MCPAddr = addr
	model.settings.MCPAllow = []settings.MCPAllowEntry{{Dir: dir, Writable: true}}
	model.startMCP()
	t.Cleanup(model.stopMCP)

	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("MCP 服务没起来：%v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0.0.1"}, nil)
	transport := &sdk.StreamableClientTransport{
		Endpoint:             "http://" + addr + "/mcp",
		DisableStandaloneSSE: true,
		HTTPClient: &http.Client{
			Timeout:   5 * time.Second,
			Transport: bearerTransport{token: model.settings.MCPToken, base: http.DefaultTransport},
		},
	}
	cs, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{
		Name: "create_group", Arguments: map[string]any{"name": "真实写唤醒"},
	})
	if err != nil || res == nil || res.IsError {
		t.Fatalf("create_group: err=%v res=%+v", err, res)
	}
	// 没有任何手动 Invalidate：只能靠真实回调唤醒并重扫。
	waitFor(t, driver, "真实写唤醒")
}

// TestMCPChangedReloadsEveryRoot 多个集合根时一次信号重扫全部根，
// 且连续写入被合并（通道缓冲 1），两个根的新条目都能在画面上出现。
func TestMCPChangedReloadsEveryRoot(t *testing.T) {
	first, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load first: %v", err)
	}
	second, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load second: %v", err)
	}
	model := New(first, "", nil)
	model.roots = append(model.roots, &rootState{col: second})
	driver := openWindow(t, model)
	// 树只展开活动根：让第二个根处于活动态，画面上才能看到它的新条目。
	model.activateRoot(1)
	pump(t, driver)

	for _, tc := range []struct {
		dir  string
		name string
	}{
		{first.Dir, "根一新增"}, {second.Dir, "根二新增"},
	} {
		if _, err := explorer.CreateRequest(tc.dir, "", tc.name, "GET", "http://example.invalid/new"); err != nil {
			t.Fatalf("CreateRequest: %v", err)
		}
		// 与真实回调一致：缓冲满就丢，多次写合并成一次刷新。
		select {
		case model.mcpHost.changed <- struct{}{}:
		default:
		}
	}
	model.invalidator.Invalidate()
	waitFor(t, driver, "根二新增")
	if len(model.roots[0].col.Entries) != 3 || len(model.roots[1].col.Entries) != 3 {
		t.Fatalf("两个根都该重扫到 3 条：%d / %d",
			len(model.roots[0].col.Entries), len(model.roots[1].col.Entries))
	}
}

// TestRefreshCollectionMenu 集合菜单的「刷新集合」手动重扫磁盘并更新画面。
func TestRefreshCollectionMenu(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	if _, err := explorer.CreateRequest(col.Dir, "", "手动刷新接口", "GET", "http://example.invalid/manual"); err != nil {
		t.Fatalf("CreateRequest: %v", err)
	}
	if shows(driver, "手动刷新接口") {
		t.Fatal("点刷新前不该看到新请求")
	}
	click(t, driver, "更多 验证集合")
	pump(t, driver)
	click(t, driver, "刷新集合")
	waitFor(t, driver, "手动刷新接口")
}
