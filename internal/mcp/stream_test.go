package mcp

import (
	"strings"
	"testing"
	"time"

	"github.com/leihenshang/api-doc-go-share/collection"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/send"
)

func sseEntry() *explorer.Entry {
	file := &collection.RequestFile{}
	file.Info.Name = "流式对话"
	file.Info.Type = "sse"
	file.HTTP.Method = "POST"
	file.HTTP.URL = "http://127.0.0.1:1/v1/chat"
	return &explorer.Entry{Name: "流式对话", Kind: explorer.KindSSE, Method: "POST",
		URL: file.HTTP.URL, Payload: file}
}

// 正常情况：条数、首字节、总时长都在，且不该说「已截断」。
func TestFormatStreamReportNormal(t *testing.T) {
	stream := send.Stream{
		Outcome: send.Outcome{Status: 200, Reason: "OK", ContentType: "text/event-stream"},
		Events: []send.StreamEvent{
			{Kind: "open", At: 5 * time.Millisecond},
			{Kind: "message", Name: "message", Data: `{"delta":"你"}`, At: 320 * time.Millisecond, Size: 13},
			{Kind: "message", Name: "message", Data: `{"delta":"好"}`, At: 340 * time.Millisecond, Size: 13},
			{Kind: "close", At: 360 * time.Millisecond, Code: 1000},
		},
	}
	out := formatStreamReport(stream, sseEntry(), "dev", 50, 10*time.Second)

	for _, want := range []string{
		"类型：SSE（流式）", "握手：200 OK", "收到：2 条消息",
		"首字节 0.32s", "共 0.36s", `"delta":"你"`, "message",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("报告缺 %q：\n%s", want, out)
		}
	}
	if strings.Contains(out, "已截断") {
		t.Fatalf("没到上限不该说已截断：\n%s", out)
	}
}

// 收满 limit 时要明确告知截断，并给出调大的提示。
func TestFormatStreamReportTruncated(t *testing.T) {
	events := []send.StreamEvent{{Kind: "open", At: time.Millisecond}}
	for i := 0; i < 3; i++ {
		events = append(events, send.StreamEvent{
			Kind: "message", Name: "message", Data: `{"n":1}`, At: time.Duration(i+1) * 10 * time.Millisecond,
			Size: 7,
		})
	}
	stream := send.Stream{Events: events, Stopped: true}
	out := formatStreamReport(stream, sseEntry(), "dev", 3, 10*time.Second)

	if !strings.Contains(out, "已截断") {
		t.Fatalf("收满上限应说已截断：\n%s", out)
	}
	if !strings.Contains(out, "stream_limit") || !strings.Contains(out, "stream_timeout_ms") {
		t.Fatalf("提示里应指出可调的两个参数：\n%s", out)
	}
}

// 一条消息都没收到时要说清楚，而不是空白。
func TestFormatStreamReportNoMessages(t *testing.T) {
	stream := send.Stream{Events: []send.StreamEvent{{Kind: "open", At: 10 * time.Millisecond}}}
	out := formatStreamReport(stream, sseEntry(), "dev", 50, 10*time.Second)
	if !strings.Contains(out, "没有收到消息") {
		t.Fatalf("应说明没收到消息：\n%s", out)
	}
}

// WebSocket 的类型标签要与 SSE 区分。
func TestFormatStreamReportWebSocketLabel(t *testing.T) {
	entry := sseEntry()
	entry.Kind = explorer.KindWS
	entry.Payload.Info.Type = "websocket"
	stream := send.Stream{Events: []send.StreamEvent{
		{Kind: "message", Name: "text", Data: "hi", At: time.Millisecond, Size: 2},
	}}
	out := formatStreamReport(stream, entry, "dev", 50, 10*time.Second)
	if !strings.Contains(out, "类型：WebSocket（流式）") {
		t.Fatalf("类型标签不对：\n%s", out)
	}
}

// 事件里超长的 data 要截断，避免一条就吃掉整个上下文。
func TestFormatStreamReportClipsLongData(t *testing.T) {
	long := strings.Repeat("x", 2000)
	stream := send.Stream{Events: []send.StreamEvent{
		{Kind: "message", Name: "message", Data: long, At: time.Millisecond, Size: len(long)},
	}}
	out := formatStreamReport(stream, sseEntry(), "dev", 50, 10*time.Second)
	if strings.Contains(out, long) {
		t.Fatal("超长 data 没截断")
	}
	if !strings.Contains(out, "…") && !strings.Contains(out, "...") {
		t.Fatalf("截断处应有省略标记：\n%s", out[:min(len(out), 400)])
	}
}
