package send

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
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

// pushServer 起一个 WebSocket 服务：连上后推两条消息再正常关闭。
// 不写成 echo：客户端不发消息的话，echo 服务端永远不关，测试只能靠超时结束。
func pushServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx := r.Context()
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"n":1}`))
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"n":2}`))
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func wsPlan(srv *httptest.Server) Plan {
	file := &collection.RequestFile{}
	file.Info.Name = "推送"
	file.Info.Type = "websocket"
	file.HTTP.Method = "GET"
	file.HTTP.URL = srv.URL + "/ws"
	return Plan{File: file, Timeout: 5 * time.Second}
}

// 连上后能收到消息，对端正常关闭不算失败。
func TestStreamWSReceivesMessages(t *testing.T) {
	srv := pushServer(t)
	out := StreamWS(context.Background(), wsPlan(srv), nil)

	if out.Err != "" {
		t.Fatalf("不该报错：%s", out.Err)
	}
	if out.MessageCount() != 2 {
		t.Fatalf("应收到 2 条消息，实际 %d（events=%+v）", out.MessageCount(), out.Events)
	}
	messages := []StreamEvent{}
	for _, event := range out.Events {
		if event.Kind == "message" {
			messages = append(messages, event)
		}
	}
	if !strings.Contains(messages[0].Data, `"n":1`) {
		t.Fatalf("第一条内容不对：%q", messages[0].Data)
	}
	if messages[0].Name != "text" {
		t.Fatalf("消息类型应为 text，实际 %q", messages[0].Name)
	}
	// open / close 都要有，且 close 是正常码
	var hasClose bool
	for _, event := range out.Events {
		if event.Kind == "close" && event.Code == 1000 {
			hasClose = true
		}
	}
	if !hasClose {
		t.Fatalf("缺正常关闭事件：%+v", out.Events)
	}
	if out.Stopped {
		t.Fatal("对端关闭不该标成「用户停止」")
	}
}

// wsURL：http → ws、https → wss，已是 ws 的原样。
func TestWSURLConversion(t *testing.T) {
	cases := []struct{ in, want string }{
		{"http://example.com/ws", "ws://example.com/ws"},
		{"https://example.com/ws", "wss://example.com/ws"},
		{"ws://example.com/ws", "ws://example.com/ws"},
	}
	for _, tc := range cases {
		u, err := url.Parse(tc.in)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.in, err)
		}
		got, err := wsURL(u)
		if err != nil {
			t.Fatalf("wsURL %s: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%s → %s，期望 %s", tc.in, got, tc.want)
		}
	}
}

// wsURL：http → ws、https → wss，已是 ws 的原样。

// 连不上时要报错（不是静默成功）。
func TestStreamWSConnectFailure(t *testing.T) {
	plan := Plan{File: &collection.RequestFile{}, Timeout: time.Second}
	plan.File.Info.Type = "websocket"
	plan.File.HTTP.Method = "GET"
	plan.File.HTTP.URL = "http://127.0.0.1:1/ws"
	out := StreamWS(context.Background(), plan, nil)
	if out.Err == "" {
		t.Fatalf("连不上应报错：%+v", out.Events)
	}
}

// 持握连接：连上后可以反复发消息，每发一条服务端回一条。
func TestConnectWSAllowsSendingAfterConnect(t *testing.T) {
	// 服务端：收一条回一条，收到 "bye" 关。
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx := r.Context()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				close(done)
				return
			}
			if string(data) == "bye" {
				_ = conn.Close(websocket.StatusNormalClosure, "done")
				close(done)
				return
			}
			_ = conn.Write(ctx, websocket.MessageText, append([]byte("echo:"), data...))
		}
	}))
	defer srv.Close()

	plan := Plan{File: &collection.RequestFile{}, Timeout: 5 * time.Second}
	plan.File.Info.Type = "websocket"
	plan.File.HTTP.Method = "GET"
	plan.File.HTTP.URL = srv.URL + "/ws"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, _, err := ConnectWS(ctx, plan)
	if err != nil {
		t.Fatalf("ConnectWS: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// 连上之后再发，能收到回显
	events := make(chan StreamEvent, 8)
	go func() { conn.ReadLoop(ctx, func(e StreamEvent) { events <- e }) }()

	if err := conn.Send(context.Background(), "ping"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case event := <-events:
			if event.Kind == "message" && strings.Contains(event.Data, "echo:ping") {
				return // 成功
			}
		case <-deadline:
			t.Fatal("2 秒内没收到回显")
		}
	}
}

// ws.onOpen 放在顶层 ws: 段，靠 Extra 承载。四种形态都要认。
func TestWSOnOpen(t *testing.T) {
	list := &collection.RequestFile{Extra: map[string]any{
		"ws": map[string]any{"onOpen": []any{`{"a":1}`, "  ", `{"b":2}`}},
	}}
	if got := wsOnOpen(list); len(got) != 2 || got[0] != `{"a":1}` || got[1] != `{"b":2}` {
		t.Fatalf("列表形态应跳过空行留下 2 条，实际 %q", got)
	}

	single := &collection.RequestFile{Extra: map[string]any{
		"ws": map[string]any{"onOpen": `{"only":true}`},
	}}
	if got := wsOnOpen(single); len(got) != 1 || got[0] != `{"only":true}` {
		t.Fatalf("单字符串形态应认成一条，实际 %q", got)
	}

	blank := &collection.RequestFile{Extra: map[string]any{
		"ws": map[string]any{"onOpen": "   "},
	}}
	if got := wsOnOpen(blank); len(got) != 0 {
		t.Fatalf("全空白应返回空，实际 %q", got)
	}

	if got := wsOnOpen(nil); got != nil {
		t.Fatalf("nil 应返回 nil，实际 %q", got)
	}
	if got := wsOnOpen(&collection.RequestFile{}); got != nil {
		t.Fatalf("没有 Extra 应返回 nil，实际 %q", got)
	}
}

// 连上后按序发 onOpen，变量要替换；这些帧也要作为 sent 事件回到读循环里。
func TestConnectWSSendsOnOpen(t *testing.T) {
	received := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx := r.Context()
		for i := 0; i < 2; i++ { // 只收前两条（就是 onOpen）
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			received <- string(data)
		}
		_ = conn.Write(ctx, websocket.MessageText, []byte(`{"ok":true}`))
		time.Sleep(100 * time.Millisecond)
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}))
	defer srv.Close()

	plan := Plan{
		File: &collection.RequestFile{
			Extra: map[string]any{"ws": map[string]any{"onOpen": []any{
				`{"type":"sub","ch":"ticker"}`,
				`{"type":"auth","token":"{{token}}"}`,
			}}},
		},
		Vars:    map[string]string{"token": "T-123"},
		Timeout: 5 * time.Second,
	}
	plan.File.Info.Type = "websocket"
	plan.File.HTTP.Method = "GET"
	plan.File.HTTP.URL = srv.URL + "/ws"

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := ConnectWS(ctx, plan)
	if err != nil {
		t.Fatalf("ConnectWS: %v", err)
	}
	defer func() { _ = conn.Close() }()

	// 服务端收到的两条：按序、变量已替换
	first := <-received
	second := <-received
	if first != `{"type":"sub","ch":"ticker"}` {
		t.Fatalf("第一条不对：%q", first)
	}
	if second != `{"type":"auth","token":"T-123"}` {
		t.Fatalf("变量没替换：%q", second)
	}

	// 读循环里应看到这两条 sent（标 Initial）
	var sentCount, initialCount int
	done := make(chan struct{})
	go func() {
		conn.ReadLoop(ctx, func(event StreamEvent) {
			if event.Kind == "sent" {
				sentCount++
				if event.Initial {
					initialCount++
				}
			}
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("读循环没结束")
	}
	if sentCount != 2 || initialCount != 2 {
		t.Fatalf("应有 2 条 sent 且都标 Initial，实际 sent=%d initial=%d", sentCount, initialCount)
	}
}

// 重连必须重发 onOpen：订阅类接口断了不重发就静默丢订阅。
func TestConnectWSResendsOnOpenOnReconnect(t *testing.T) {
	var conns int64
	frames := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&conns, 1)
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		ctx := r.Context()
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		frames <- string(data)
		_ = conn.Close(websocket.StatusNormalClosure, "bye")
	}))
	defer srv.Close()

	plan := Plan{
		File: &collection.RequestFile{
			Extra: map[string]any{"ws": map[string]any{"onOpen": []any{`{"sub":1}`}}},
		},
		Timeout: 5 * time.Second,
	}
	plan.File.Info.Type = "websocket"
	plan.File.HTTP.Method = "GET"
	plan.File.HTTP.URL = srv.URL + "/ws"

	// 连两次（模拟一次重连），每次都该收到 onOpen
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		conn, _, err := ConnectWS(ctx, plan)
		if err != nil {
			cancel()
			t.Fatalf("第 %d 次 ConnectWS: %v", i+1, err)
		}
		select {
		case frame := <-frames:
			if frame != `{"sub":1}` {
				cancel()
				t.Fatalf("第 %d 次收到的 onOpen 不对：%q", i+1, frame)
			}
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatalf("第 %d 次没收到 onOpen", i+1)
		}
		_ = conn.Close()
		cancel()
	}
}
