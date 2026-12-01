package view

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/send"
)

// writeSSECollection 造一个含一条 SSE 请求的集合，返回集合目录与请求相对路径。
// writeCollectionWithSSE 是给不带 GUI 的用例用的薄封装：只要集合目录。
func writeCollectionWithSSE(t *testing.T) string {
	dir, _ := writeSSECollection(t)
	return dir
}

func writeSSECollection(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	manifest := "info:\n  name: 流式集合\n  description: 测试\ntype: collection\n"
	if err := os.WriteFile(filepath.Join(dir, "opencollection.yml"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("写清单: %v", err)
	}
	reqPath := filepath.Join(dir, "stream.yml")
	body := `info:
  name: 流式对话
  type: sse
  seq: 1
http:
  method: POST
  url: "http://127.0.0.1:1/v1/chat"
  headers:
    - name: Accept
      value: text/event-stream
  body:
    type: none
`
	if err := os.WriteFile(reqPath, []byte(body), 0o644); err != nil {
		t.Fatalf("写请求: %v", err)
	}
	return dir, "stream.yml"
}

// 流式请求在响应区要显示「首字节 / 条数 / 总时长」，正文是事件列表。
func TestStreamResponseRendersEvents(t *testing.T) {
	dir, rel := writeSSECollection(t)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)
	driver := openWindow(t, m)
	defer driver.Close()

	// 打开这条 SSE 请求
	clickText(t, driver, "流式对话")
	pump(t, driver)

	// 注入一条「已结束」的流结果
	events := []send.StreamEvent{
		{Kind: "open", At: 10 * time.Millisecond},
		{Kind: "message", Name: "message", Data: `{"delta":"你"}`, At: 320 * time.Millisecond, Size: 13},
		{Kind: "message", Name: "message", Data: `{"delta":"好"}`, At: 350 * time.Millisecond, Size: 13},
		{Kind: "close", At: 420 * time.Millisecond, Code: 1000},
	}
	m.stream = &send.Stream{
		Events:  events,
		Outcome: send.Outcome{Status: 200, ContentType: "text/event-stream"},
	}
	snap := append([]send.StreamEvent(nil), events...)
	m.streamLive.Store(&snap)
	m.streamBusy = false
	m.invalidator.Invalidate()
	pump(t, driver)

	// 状态行三个数字
	for _, want := range []string{"首字节", "2 条", "共 0.42s"} {
		if !shows(driver, want) {
			t.Fatalf("状态行缺 %q：%v", want, painted(driver))
		}
	}
	// 事件内容与类型标记
	for _, want := range []string{"已连接", "关闭", "delta"} {
		if !shows(driver, want) {
			t.Fatalf("事件列表缺 %q：%v", want, painted(driver))
		}
	}
	_ = rel
}

// 流式进行中（还没有任何事件）显示加载态，不是「暂无数据」。
func TestStreamLoadingStateShowsSpinner(t *testing.T) {
	dir, _ := writeSSECollection(t)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)
	driver := openWindow(t, m)
	defer driver.Close()

	clickText(t, driver, "流式对话")
	pump(t, driver)

	m.streamBusy = true
	m.stream = nil
	m.streamLive.Store(nil)
	m.invalidator.Invalidate()
	pump(t, driver)

	if !shows(driver, "正在接收事件") {
		t.Fatalf("进行中应显示加载态：%v", painted(driver))
	}
	if shows(driver, "这条流还没有数据") {
		t.Fatal("进行中不该显示空态")
	}
}

// 流结束后没有事件：显示空态。
func TestStreamEmptyStateAfterFinish(t *testing.T) {
	dir, _ := writeSSECollection(t)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)
	driver := openWindow(t, m)
	defer driver.Close()

	clickText(t, driver, "流式对话")
	pump(t, driver)

	m.streamBusy = false
	m.stream = &send.Stream{}
	m.streamLive.Store(nil)
	m.invalidator.Invalidate()
	pump(t, driver)

	if !shows(driver, "这条流还没有数据") {
		t.Fatalf("结束后无事件应显示空态：%v", painted(driver))
	}
}

// 界面发出去的消息要能和后台收到的事件按时间合并显示。
//
// 单独维护 wsSent 而不是塞进 streamLive：那个快照归后台 sink 独占，
// 它每次用 buf 整片覆盖，界面插进去的会被下一次推送抹掉。
func TestStreamEventsMergeSentByTime(t *testing.T) {
	col, err := explorer.Load(writeCollectionWithSSE(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)

	// 后台收到两条
	received := []send.StreamEvent{
		{Kind: "open", At: 5 * time.Millisecond},
		{Kind: "message", Name: "text", Data: `{"hello":"连上了"}`, At: 10 * time.Millisecond, Size: 20},
		{Kind: "message", Name: "text", Data: "echo: ping", At: 30 * time.Millisecond, Size: 10},
	}
	m.stream = &send.Stream{Events: received}
	snap := append([]send.StreamEvent(nil), received...)
	m.streamLive.Store(&snap)

	// 界面在中间发了一条
	m.wsSent = []send.StreamEvent{{Kind: "sent", Name: "text", Data: "ping", At: 20 * time.Millisecond, Size: 4}}

	events := m.streamEvents()
	if len(events) != 4 {
		t.Fatalf("应合并成 4 条，实际 %d：%+v", len(events), events)
	}
	// 按 At 升序：5, 10, 20(sent), 30
	if events[2].Kind != "sent" || events[2].Data != "ping" {
		t.Fatalf("sent 应排在 20ms 位置，实际 %+v", events[2])
	}
	if events[3].Data != "echo: ping" {
		t.Fatalf("最后一条应是 echo，实际 %+v", events[3])
	}
}

// 换请求时本地发出的记录要清掉，不然切回来还挂着上一条的。
func TestClearTabStateDropsSentEvents(t *testing.T) {
	col, err := explorer.Load(writeCollectionWithSSE(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)
	m.wsSent = []send.StreamEvent{{Kind: "sent", Data: "ping"}}
	m.clearTabState()
	if len(m.wsSent) != 0 {
		t.Fatalf("换请求后 wsSent 应清空，实际 %d 条", len(m.wsSent))
	}
}

// 配对延迟：算「发出去到下一条收到」的间隔。
func TestReplyDelay(t *testing.T) {
	events := []send.StreamEvent{
		{Kind: "open", At: 0},
		{Kind: "sent", At: 100 * time.Millisecond, Data: "ping"},
		{Kind: "message", At: 120 * time.Millisecond, Data: "echo: ping"},
		{Kind: "sent", At: 200 * time.Millisecond, Data: "ping2"},
		{Kind: "comment", At: 210 * time.Millisecond}, // 心跳：跳过继续找
		{Kind: "message", At: 260 * time.Millisecond, Data: "echo: ping2"},
		{Kind: "sent", At: 300 * time.Millisecond, Data: "no-reply"},
		{Kind: "close", At: 400 * time.Millisecond},
	}

	if delay, ok := replyDelay(1, events); !ok || delay != 20*time.Millisecond {
		t.Fatalf("第 1 条 sent 的延迟应为 20ms，实际 %v（ok=%v）", delay, ok)
	}
	if delay, ok := replyDelay(3, events); !ok || delay != 60*time.Millisecond {
		t.Fatalf("跨心跳的延迟应为 60ms（跳过 comment），实际 %v（ok=%v）", delay, ok)
	}
	if _, ok := replyDelay(6, events); ok {
		t.Fatal("后面只有 close 时不该给延迟")
	}
	if _, ok := replyDelay(2, events); ok {
		t.Fatal("message 不是 sent，不该算延迟")
	}
	if _, ok := replyDelay(99, events); ok {
		t.Fatal("越界不该 panic 也不该给值")
	}
}

// 退避：ctx 取消要立刻返回 false（用户点了停止就别再等了）。
func TestWaitBackoffStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if waitBackoff(ctx, 2) {
		t.Fatal("ctx 已取消时应返回 false")
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("取消后不该还在等退避，实际等了 %v", elapsed)
	}
}

// 正常退避：第 0 次是 500ms 量级。
func TestWaitBackoffWaits(t *testing.T) {
	start := time.Now()
	if !waitBackoff(context.Background(), 0) {
		t.Fatal("正常情况应返回 true")
	}
	if elapsed := time.Since(start); elapsed < 400*time.Millisecond {
		t.Fatalf("第 0 次退避应约 500ms，实际 %v", elapsed)
	}
}

// 重连场景：streamLive 是累积的整场历史，m.stream 只是最后一次连接的片段。
// 取数据时必须优先累积快照，否则重连后前面几次的事件全丢。
func TestStreamEventsPrefersAccumulatedSnapshot(t *testing.T) {
	col, err := explorer.Load(writeCollectionWithSSE(t))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := New(col, "", nil)

	// 最后一次连接：只有 1 条
	m.stream = &send.Stream{Events: []send.StreamEvent{
		{Kind: "message", At: 900 * time.Millisecond, Data: "connection:4"},
	}}
	// 整场历史：4 次连接 + 3 条重连提示
	accumulated := []send.StreamEvent{
		{Kind: "open", At: 0},
		{Kind: "message", At: 10 * time.Millisecond, Data: "connection:1"},
		{Kind: "reconnect", At: 0, Data: "连接断开，第 1 次重连"},
		{Kind: "message", At: 300 * time.Millisecond, Data: "connection:2"},
		{Kind: "reconnect", At: 0, Data: "连接断开，第 2 次重连"},
		{Kind: "message", At: 600 * time.Millisecond, Data: "connection:3"},
		{Kind: "reconnect", At: 0, Data: "连接断开，第 3 次重连"},
		{Kind: "message", At: 900 * time.Millisecond, Data: "connection:4"},
	}
	snap := append([]send.StreamEvent(nil), accumulated...)
	m.streamLive.Store(&snap)

	events := m.streamEvents()
	if len(events) != len(accumulated) {
		t.Fatalf("应返回累积的 %d 条，实际 %d（说明退回了 m.stream 那一段）",
			len(accumulated), len(events))
	}
	// 重连提示也在
	reconnects := 0
	for _, event := range events {
		if event.Kind == "reconnect" {
			reconnects++
		}
	}
	if reconnects != 3 {
		t.Fatalf("应有 3 条重连提示，实际 %d", reconnects)
	}
}

// 重连提示没有自己的时间，取已有事件里最大的那个。
func TestLastEventAt(t *testing.T) {
	events := []send.StreamEvent{
		{At: 100 * time.Millisecond},
		{At: 350 * time.Millisecond},
		{At: 200 * time.Millisecond},
	}
	if got := lastEventAt(events); got != 350*time.Millisecond {
		t.Fatalf("应取最大值 350ms，实际 %v", got)
	}
	if got := lastEventAt(nil); got != 0 {
		t.Fatalf("空列表应为 0，实际 %v", got)
	}
}
