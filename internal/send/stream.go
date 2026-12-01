package send

// 流式接口（SSE / WebSocket）的发送。
//
// 为什么不复用 Do：Do 的语义是「读完整段 body 后返回一个 Outcome」，而流式要的是
// 「事件一条条到达」。硬把流塞进 Outcome 会波及响应区、示例、历史、MCP 全部调用方。
// 所以这里加一套平行的模型，**只复用 Do 里已经拆好的 build / newClient**：
// 变量替换、认证、代理、mTLS、cookie jar、重定向全都照旧生效。

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/leihenshang/api-doc-go-share/collection"
)

// 流的上限：长连接没有自然结束点，不设上限会把内存吃干。
// 超限后停止累积，只把丢弃数报给界面（不静默截断）。
const (
	maxStreamEvents = 2000
	maxStreamBytes  = 8 << 20
	// maxSSELine 是单行上限：AI 流式响应的大 chunk 会超过 bufio 默认的 64KB。
	maxSSELine = 4 << 20
)

// StreamEvent 是流里的一条事件。
type StreamEvent struct {
	// Kind：open（握手完成）/ message（一条数据）/ comment（SSE 心跳）/ error / close
	Kind string
	// At 是相对开始的时间。首字节延迟与消息间隔都读它。
	At time.Duration
	// ID / Name 对应 SSE 的 id: 与 event:；WebSocket 的 Name 是 text/binary。
	ID   string
	Name string
	Data string
	Size int
	// Code / Reason 只在 close 事件上有意义（WebSocket 关闭码 / 结束原因）。
	Code   int
	Reason string
	// Initial 标记这条 sent 是「连上后自动发的」（ws.onOpen），不是用户手点的。
	// 排查订阅类接口时要分得清这两种，否则看着像自己发过。
	Initial bool
}

// Stream 一轮流式发送的结果。Outcome 只承载握手阶段的信息（状态码、响应头、协议）。
type Stream struct {
	Events  []StreamEvent
	Outcome Outcome
	Missing []string
	Err     string
	// Stopped 表示用户主动停止（不算失败）。
	Stopped bool
	// Dropped 是超出上限被丢掉的事件数。
	Dropped int
}

// FirstByte 返回第一条 message 事件的相对时间；没有消息时返回 0。
func (s Stream) FirstByte() time.Duration {
	for _, event := range s.Events {
		if event.Kind == "message" {
			return event.At
		}
	}
	return 0
}

// MessageCount 返回消息条数（不含 open / comment / close）。
func (s Stream) MessageCount() int {
	count := 0
	for _, event := range s.Events {
		if event.Kind == "message" {
			count++
		}
	}
	return count
}

// TotalDuration 是流从开始到结束的时长（界面上的「共 N 秒」）。
func (s Stream) TotalDuration() time.Duration {
	if len(s.Events) == 0 {
		return 0
	}
	return s.Events[len(s.Events)-1].At
}

// collector 累积事件并执行上限判断，避免在多个发送函数里重复那几行。
type collector struct {
	events  []StreamEvent
	bytes   int
	dropped int
	sink    func(StreamEvent)
}

func newCollector(sink func(StreamEvent)) *collector {
	return &collector{sink: sink}
}

// add 收一条事件；超上限时只记 dropped，不进 slice、也不回调。
func (c *collector) add(event StreamEvent) {
	if len(c.events) >= maxStreamEvents || c.bytes+event.Size > maxStreamBytes {
		c.dropped++
		return
	}
	c.events = append(c.events, event)
	c.bytes += event.Size
	if c.sink != nil {
		c.sink(event)
	}
}

// StreamSSE 发一条 SSE 请求并逐条收事件。
//
// 解析按 SSE 规范：`field: value` 行累积，**空行表示一条事件结束**；
// `data` 有多行时用 \n 连接；`:` 开头是注释（心跳）；id / event / retry 各归其位。
func StreamSSE(ctx context.Context, plan Plan, sink func(StreamEvent)) Stream {
	start := time.Now()
	out := Stream{}
	coll := newCollector(sink)

	req, missing, err := build(ctx, plan)
	if err != nil {
		out.Err = err.Error()
		out.Missing = missing
		return out
	}
	out.Missing = missing
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	client, redirectsPtr, err := newClient(plan)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	noteURL(req.URL)
	resp, err := client.Do(req)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.Request != nil {
		noteURL(resp.Request.URL)
	}
	recordSetCookies(resp.Request.URL, resp.Cookies())
	persist()

	redirects := 0
	if redirectsPtr != nil {
		redirects = *redirectsPtr
	}
	// 握手信息复用 Outcome：状态码、响应头、协议、TLS、落点地址。
	out.Outcome = handshakeOutcome(resp, redirects, req.URL.String(), time.Since(start))

	// 不是事件流：把 body 当普通响应读完，并明确告诉调用方「这不是流」。
	if !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		out.Outcome.Body = string(data)
		out.Outcome.Size = len(data)
		out.Outcome.ContentType = resp.Header.Get("Content-Type")
		out.Err = fmt.Sprintf("不是事件流：Content-Type 是 %q，期望 text/event-stream",
			resp.Header.Get("Content-Type"))
		return out
	}

	coll.add(StreamEvent{Kind: "open", At: time.Since(start)})

	scanner := bufio.NewScanner(resp.Body)
	// 默认单行 64KB 装不下大 chunk。
	scanner.Buffer(make([]byte, 64*1024), maxSSELine)

	var (
		id, name, retry string
		data            []string
		haveData        bool
	)
	dispatch := func() {
		// 只有 data 才算一条消息：纯注释 / 只有 id 的块按规范也要 dispatch，
		// 但那种块对调试没意义，这里只把有 data 的当消息。
		if !haveData {
			id, name, retry = "", "", ""
			return
		}
		value := strings.Join(data, "\n")
		coll.add(StreamEvent{
			Kind: "message", At: time.Since(start), ID: id, Name: name,
			Data: value, Size: len(value),
		})
		id, name, retry = "", "", ""
		data = data[:0]
		haveData = false
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			out.Stopped = true
			break
		}
		line := scanner.Text()
		if line == "" {
			dispatch()
			continue
		}
		if strings.HasPrefix(line, ":") {
			// 心跳注释：不派发事件，但让界面知道连接还活着。
			coll.add(StreamEvent{Kind: "comment", At: time.Since(start), Data: strings.TrimPrefix(line, ":")})
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			field, value = line, ""
		} else {
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "id":
			id = value
		case "event":
			name = value
		case "data":
			data = append(data, value)
			haveData = true
		case "retry":
			retry = value
		}
		_ = retry // 首版不自动重连：只记录不使用（调试场景手动重发更可控）
	}
	// 取消时 Scan 直接返回 false，会跳过循环体里的 ctx 检查 —— 这里补一次，
	// 否则「用户点停止」会被当成「读取失败」。
	if ctx.Err() != nil {
		out.Stopped = true
	} else if err := scanner.Err(); err != nil {
		out.Err = "读取事件流: " + err.Error()
		coll.add(StreamEvent{Kind: "error", At: time.Since(start), Data: err.Error()})
	}
	// 流末尾没有空行时，最后一块也要派发。
	dispatch()

	out.Events = coll.events
	out.Dropped = coll.dropped
	endCode := 1000
	if out.Err != "" {
		endCode = 1006
	}
	coll.add(StreamEvent{Kind: "close", At: time.Since(start), Code: endCode, Reason: closeReason(out)})
	out.Events = coll.events
	return out
}

// closeReason 给 close 事件一个可读的原因。
func closeReason(out Stream) string {
	switch {
	case out.Stopped:
		return "已停止"
	case out.Err != "":
		return "异常断开"
	default:
		return "服务端关闭"
	}
}

// handshakeOutcome 把握手响应填进 Outcome（复用现有类型，不另造一套）。
func handshakeOutcome(resp *http.Response, redirects int, sentURL string, elapsed time.Duration) Outcome {
	remote := ""
	if resp.Request != nil && resp.Request.URL != nil {
		remote = resp.Request.URL.Host
	}
	out := Outcome{
		Status:      resp.StatusCode,
		Reason:      http.StatusText(resp.StatusCode),
		Duration:    elapsed,
		Headers:     headerRows(resp.Header),
		ContentType: resp.Header.Get("Content-Type"),
		Proto:       resp.Proto,
		Redirects:   redirects,
		Remote:      remote,
		URL:         sentURL,
	}
	if resp.TLS != nil {
		out.TLS = tlsLabel(resp)
	}
	return out
}

// WSConn 是一条**可持握**的 WebSocket 连接。
//
// 为什么不是「连上就读到关闭」：双向接口要能在连上之后反复发消息（订阅、心跳、
// 交互式对话），所以连接必须活得比一次调用长。拆成 Connect + ReadLoop：
// 读循环可以跑在后台 goroutine，发送由界面在自己线程里调。
type WSConn struct {
	conn  *websocket.Conn
	start time.Time
	url   string
	// writeMu 串行化写入：界面线程可能连着点几次发送，而 websocket 的写不是并发安全的。
	writeMu sync.Mutex
	closed  atomic.Bool
	// initial 是 onOpen 已经发出去的文本。ReadLoop 开始时把它们补成 sent 事件，
	// 界面才看得见「连上自动发了什么」——否则那些帧是隐形的。
	initial []string
}

// ConnectWS 建好连接（不含读循环），握手信息一并返回。
func ConnectWS(ctx context.Context, plan Plan) (*WSConn, Outcome, error) {
	start := time.Now()
	req, missing, err := build(ctx, plan)
	if err != nil {
		return nil, Outcome{Missing: missing, Err: err.Error()}, err
	}
	target, err := wsURL(req.URL)
	if err != nil {
		return nil, Outcome{Missing: missing, Err: err.Error()}, err
	}
	client, _, err := newClient(plan)
	if err != nil {
		return nil, Outcome{Missing: missing, Err: err.Error()}, err
	}
	conn, resp, err := websocket.Dial(ctx, target, &websocket.DialOptions{
		HTTPClient: client,
		HTTPHeader: wsHeader(req.Header),
	})
	if err != nil {
		out := Outcome{Missing: missing, Err: "连接 WebSocket: " + err.Error()}
		if resp != nil {
			out = handshakeOutcome(resp, 0, target, time.Since(start))
			out.Missing = missing
		}
		return nil, out, err
	}
	handshake := Outcome{}
	if resp != nil {
		handshake = handshakeOutcome(resp, 0, target, time.Since(start))
	}
	handshake.Missing = missing
	out := &WSConn{conn: conn, start: start, url: target}
	// ws.onOpen：连上后按序发初始消息（订阅、认证这类）。
	// 发失败不中断：订阅没成功不代表收不到消息，错误交给上层提示。
	for _, line := range wsOnOpen(plan.File) {
		resolved, _ := Resolve(line, plan.Vars)
		if err := out.Send(ctx, resolved); err != nil {
			return out, handshake, fmt.Errorf("发送初始消息: %w", err)
		}
		out.initial = append(out.initial, resolved)
	}
	return out, handshake, nil
}

// wsOnOpen 读请求文件里 ws.onOpen 的那几行。
//
// 字段放在顶层 ws: 段，靠 RequestFile.Extra 承载（未知顶层键会原样收进去），
// 所以共享模块一行不用改，Wails 版读到也会原样保留。
// YAML 解出来的形态可能是 []any（列表）也可能是 string（手写时只写一行），两种都认。
func wsOnOpen(file *collection.RequestFile) []string {
	if file == nil || file.Extra == nil {
		return nil
	}
	block, ok := file.Extra["ws"].(map[string]any)
	if !ok {
		return nil
	}
	switch value := block["onOpen"].(type) {
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if line, ok := item.(string); ok && strings.TrimSpace(line) != "" {
				out = append(out, line)
			}
		}
		return out
	case string:
		if strings.TrimSpace(value) != "" {
			return []string{value}
		}
	}
	return nil
}

// URL 是真正连上的地址（变量已替换、协议已换）。
func (w *WSConn) URL() string {
	if w == nil {
		return ""
	}
	return w.url
}

// Send 发一条文本消息。
func (w *WSConn) Send(ctx context.Context, text string) error {
	if w == nil || w.closed.Load() {
		return fmt.Errorf("连接已关闭")
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return w.conn.Write(ctx, websocket.MessageText, []byte(text))
}

// ReadLoop 一直读到连接关闭或 ctx 取消，事件逐条交给 sink。
//
// 返回的 Stream 里 Outcome 是零值：握手信息在 ConnectWS 那次返回里已经给过了。
func (w *WSConn) ReadLoop(ctx context.Context, sink func(StreamEvent)) Stream {
	out := Stream{}
	if w == nil {
		out.Err = "连接未建立"
		return out
	}
	coll := newCollector(sink)
	coll.add(StreamEvent{Kind: "open", At: time.Since(w.start)})
	// onOpen 发出去的那些：排在 open 之后、收到的消息之前，标 Initial。
	for _, line := range w.initial {
		coll.add(StreamEvent{
			Kind: "sent", Name: "text", Data: line, Size: len(line),
			At: time.Since(w.start), Initial: true,
		})
	}

	for {
		if ctx.Err() != nil {
			out.Stopped = true
			_ = w.conn.Close(websocket.StatusNormalClosure, "client stop")
			break
		}
		kind, payload, err := w.conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				out.Stopped = true
				break
			}
			// 对端正常关闭不算失败。
			if status := websocket.CloseStatus(err); status != -1 {
				break
			}
			out.Err = err.Error()
			coll.add(StreamEvent{Kind: "error", At: time.Since(w.start), Data: out.Err})
			break
		}
		label := "text"
		if kind == websocket.MessageBinary {
			label = "binary"
		}
		coll.add(StreamEvent{
			Kind: "message", At: time.Since(w.start), Name: label,
			Data: string(payload), Size: len(payload),
		})
	}

	out.Events = coll.events
	out.Dropped = coll.dropped
	coll.add(StreamEvent{Kind: "close", At: time.Since(w.start), Code: 1000, Reason: closeReason(out)})
	out.Events = coll.events
	return out
}

// Close 主动关闭连接（幂等）。
func (w *WSConn) Close() error {
	if w == nil || w.closed.Swap(true) {
		return nil
	}
	return w.conn.Close(websocket.StatusNormalClosure, "closed")
}

// StreamWS 是「连上→读到关闭」的一次性用法。
//
// 保留它是因为大多数场景（点一次看一条流）不需要持握连接；
// 需要连上后反复发消息的走 ConnectWS + ReadLoop。
func StreamWS(ctx context.Context, plan Plan, sink func(StreamEvent)) Stream {
	conn, handshake, err := ConnectWS(ctx, plan)
	if err != nil {
		return Stream{Outcome: handshake, Missing: handshake.Missing, Err: handshake.Err}
	}
	defer func() { _ = conn.Close() }()
	out := conn.ReadLoop(ctx, sink)
	out.Outcome = handshake
	out.Missing = handshake.Missing
	return out
}

// wsURL 把 http(s) 地址换成 ws(s)：请求文件里写 http 地址更自然（和 http 请求一致），
// 连接时再换协议。
func wsURL(u *url.URL) (string, error) {
	if u == nil {
		return "", fmt.Errorf("WebSocket 地址为空")
	}
	out := *u
	switch strings.ToLower(out.Scheme) {
	case "ws", "wss":
		// 已经是 ws 形态，原样用
	case "https":
		out.Scheme = "wss"
	case "http", "":
		out.Scheme = "ws"
	default:
		return "", fmt.Errorf("不支持的 WebSocket 协议：%s", out.Scheme)
	}
	return out.String(), nil
}

// wsHeader 把 http.Header 转成 websocket 的握手头（去掉 host 这类由库自己填的）。
func wsHeader(header http.Header) http.Header {
	out := make(http.Header, len(header))
	for name, values := range header {
		switch http.CanonicalHeaderKey(name) {
		case "Host", "Connection", "Upgrade", "Sec-Websocket-Key",
			"Sec-Websocket-Version", "Sec-Websocket-Extensions":
			continue
		}
		out[name] = values
	}
	return out
}
