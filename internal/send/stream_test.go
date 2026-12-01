package send

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/leihenshang/api-doc-go-share/collection"
)

// sseServer 起一个按给定片段逐条推送的事件流。
// gap 控制每条之间的间隔：测「首字节延迟」与「逐条到达」都要它。
func sseServer(t *testing.T, frames []string, gap time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		flush, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("响应不支持 flush")
		}
		flush.Flush()
		for _, frame := range frames {
			_, _ = w.Write([]byte(frame))
			flush.Flush()
			if gap > 0 {
				time.Sleep(gap)
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func ssePlan(srv *httptest.Server) Plan {
	file := &collection.RequestFile{}
	file.Info.Name = "流式"
	file.Info.Type = "sse"
	file.HTTP.Method = "GET"
	file.HTTP.URL = srv.URL + "/stream"
	return Plan{File: file, Timeout: 5 * time.Second, MaxBody: 1 << 20}
}

// 基本解析：event / id / data 各归其位，条数与顺序正确。
func TestStreamSSEParsesEvents(t *testing.T) {
	frames := []string{
		"event: message\nid: 1\ndata: {\"delta\":\"你\"}\n\n",
		"event: message\nid: 2\ndata: {\"delta\":\"好\"}\n\n",
		"data: 末条没有 event\n\n",
	}
	srv := sseServer(t, frames, 0)
	out := StreamSSE(context.Background(), ssePlan(srv), nil)

	if out.Err != "" {
		t.Fatalf("不该报错：%s", out.Err)
	}
	if out.MessageCount() != 3 {
		t.Fatalf("应有 3 条消息，实际 %d（events=%+v）", out.MessageCount(), out.Events)
	}
	messages := []StreamEvent{}
	for _, event := range out.Events {
		if event.Kind == "message" {
			messages = append(messages, event)
		}
	}
	if messages[0].ID != "1" || messages[0].Name != "message" || !strings.Contains(messages[0].Data, "你") {
		t.Fatalf("第一条解析不对：%+v", messages[0])
	}
	if messages[2].Name != "" {
		t.Fatalf("没写 event: 时 Name 应为空，实际 %q", messages[2].Name)
	}
	// 握手信息要填全：状态码、content-type、协议
	if out.Outcome.Status != 200 {
		t.Fatalf("状态码应为 200，实际 %d", out.Outcome.Status)
	}
	if !strings.Contains(out.Outcome.ContentType, "text/event-stream") {
		t.Fatalf("content-type 没记：%q", out.Outcome.ContentType)
	}
	// open / close 事件都要有
	var hasOpen, hasClose bool
	for _, event := range out.Events {
		if event.Kind == "open" {
			hasOpen = true
		}
		if event.Kind == "close" {
			hasClose = true
		}
	}
	if !hasOpen || !hasClose {
		t.Fatalf("缺 open/close：%+v", out.Events)
	}
}

// 多行 data 按规范用 \n 连接；心跳注释单独成 comment 事件。
func TestStreamSSEMultiLineDataAndComment(t *testing.T) {
	frames := []string{
		": keep-alive\n\n",
		"data: 第一行\ndata: 第二行\n\n",
	}
	srv := sseServer(t, frames, 0)
	out := StreamSSE(context.Background(), ssePlan(srv), nil)
	if out.Err != "" {
		t.Fatalf("不该报错：%s", out.Err)
	}
	var message, comment StreamEvent
	for _, event := range out.Events {
		if event.Kind == "message" {
			message = event
		}
		if event.Kind == "comment" {
			comment = event
		}
	}
	if message.Data != "第一行\n第二行" {
		t.Fatalf("多行 data 应拼成两行，实际 %q", message.Data)
	}
	if !strings.Contains(comment.Data, "keep-alive") {
		t.Fatalf("心跳注释没收到：%+v", comment)
	}
}

// 首字节延迟与逐条到达：gap 必须体现在 At 上。
func TestStreamSSERecordsArrivalTimes(t *testing.T) {
	frames := []string{"data: a\n\n", "data: b\n\n", "data: c\n\n"}
	srv := sseServer(t, frames, 30*time.Millisecond)
	out := StreamSSE(context.Background(), ssePlan(srv), nil)
	if out.Err != "" {
		t.Fatalf("不该报错：%s", out.Err)
	}
	messages := []StreamEvent{}
	for _, event := range out.Events {
		if event.Kind == "message" {
			messages = append(messages, event)
		}
	}
	if len(messages) != 3 {
		t.Fatalf("应有 3 条，实际 %d", len(messages))
	}
	// 相邻两条至少隔 20ms（30ms 的间隔，留点余量）
	if gap := messages[2].At - messages[1].At; gap < 20*time.Millisecond {
		t.Fatalf("第 2、3 条间隔太小（%v），时间戳没按实际到达记", gap)
	}
	if out.FirstByte() <= 0 {
		t.Fatalf("首字节延时应大于 0，实际 %v", out.FirstByte())
	}
}

// 取消：ctx 取消要标 Stopped 且不报错。
func TestStreamSSEStopsOnCancel(t *testing.T) {
	// 服务端持续推，够久让客户端有机会取消
	frames := make([]string, 0, 200)
	for i := 0; i < 200; i++ {
		frames = append(frames, fmt.Sprintf("data: %d\n\n", i))
	}
	srv := sseServer(t, frames, 5*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	out := StreamSSE(ctx, ssePlan(srv), nil)
	if !out.Stopped {
		t.Fatalf("取消后应标 Stopped（events=%d err=%q）", len(out.Events), out.Err)
	}
	if out.Err != "" {
		t.Fatalf("主动停止不算错误，实际 %q", out.Err)
	}
}

// 不是事件流时明确报错，并把 body 当普通响应带回来。
func TestStreamSSERejectsNonEventStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":"not a stream"}`))
	}))
	defer srv.Close()

	out := StreamSSE(context.Background(), ssePlan(srv), nil)
	if out.Err == "" || !strings.Contains(out.Err, "不是事件流") {
		t.Fatalf("应提示不是事件流，实际 %q", out.Err)
	}
	if !strings.Contains(out.Outcome.Body, "not a stream") {
		t.Fatalf("普通响应体应带回：%q", out.Outcome.Body)
	}
}

// 上限：超过 maxStreamEvents 后停止累积，Dropped 记数。
func TestStreamSSEDropsBeyondLimit(t *testing.T) {
	frames := make([]string, 0, maxStreamEvents+50)
	for i := 0; i < maxStreamEvents+50; i++ {
		frames = append(frames, fmt.Sprintf("data: %d\n\n", i))
	}
	srv := sseServer(t, frames, 0)
	out := StreamSSE(context.Background(), ssePlan(srv), nil)
	if out.MessageCount() != maxStreamEvents+50 {
		// 消息数按实际收到的算；但累积不该超过上限
		if len(out.Events) > maxStreamEvents+2 { // +open/close
			t.Fatalf("事件数超上限：%d", len(out.Events))
		}
	}
	if out.Dropped == 0 {
		t.Fatalf("超出上限应有丢弃计数（events=%d）", len(out.Events))
	}
}
