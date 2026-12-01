package mcp

import (
	"context"
	"errors"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestAfterWriteOnlyOnSuccess 写成功通知宿主；读工具、确认拒绝、执行失败都不通知。
func TestAfterWriteOnlyOnSuccess(t *testing.T) {
	dir := writeCollection(t)
	var mu sync.Mutex
	type call struct {
		tool string
		in   any
	}
	var calls []call
	server, err := NewServer(Config{
		Service: &Service{Roots: func() []string { return []string{dir} }},
		Confirm: func(_ context.Context, tool string, _ any) error {
			if tool == "create_doc" {
				return errors.New("用户拒绝")
			}
			return nil
		},
		AfterWrite: func(tool string, in any) {
			mu.Lock()
			calls = append(calls, call{tool: tool, in: in})
			mu.Unlock()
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

	callTool := func(name string, args map[string]any) {
		t.Helper()
		_, _ = cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	}
	callTool("list_workspaces", nil)                       // 读：不通知
	callTool("create_doc", map[string]any{"name": "拒绝"})   // 确认拒绝：不通知
	callTool("create_group", map[string]any{})             // 失败：不通知
	callTool("create_group", map[string]any{"name": "订单"}) // 成功：通知

	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 {
		t.Fatalf("只应有一次写成功通知，实际 %+v", calls)
	}
	if calls[0].tool != "create_group" {
		t.Fatalf("通知的 tool = %q", calls[0].tool)
	}
	if in, ok := calls[0].in.(CreateGroupArgs); !ok || in.Name != "订单" {
		t.Fatalf("通知的入参 = %+v", calls[0].in)
	}
}
