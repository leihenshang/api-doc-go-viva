package view

// 流式请求（SSE / WebSocket）的事件流视图。
//
// 单独一个文件：这是响应区里的一条并列分支，塞进 panes.go 会让那个已经很长
// 的函数更难读。渲染只读 m.streamLive（原子快照）与 m.stream（结束后结果）。

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/send"
	"github.com/vivaui/viva/base"
	"github.com/vivaui/viva/ui"
)

// isStreamEntry 判断这条请求是不是流式的（决定响应区走哪套视图）。
func isStreamEntry(entry *explorer.Entry) bool {
	return entry != nil && (entry.Kind == explorer.KindSSE || entry.Kind == explorer.KindWS)
}

// streamStats 是状态行上的三个数字：首字节 / 条数 / 时长。
//
// 首字节延迟是流式调试最有价值的指标（服务端什么时候开始吐第一条），
// 所以它排在最前；消息条数与总时长跟着。
func (m *Model) streamStats() string {
	events := m.streamEvents()
	if len(events) == 0 {
		return ""
	}
	first := ""
	count := 0
	for _, event := range events {
		if event.Kind == "message" || event.Kind == "sent" {
			count++
			if first == "" {
				first = formatMillis(event.At)
			}
		}
	}
	parts := make([]string, 0, 4)
	if first != "" {
		parts = append(parts, "首字节 "+first)
	}
	parts = append(parts, strconv.Itoa(count)+" 条")
	if last := formatMillis(events[len(events)-1].At); last != "" {
		parts = append(parts, "共 "+last)
	}
	if stopped := m.streamDropped(); stopped > 0 {
		parts = append(parts, "丢弃 "+strconv.Itoa(stopped))
	}
	return strings.Join(parts, " · ")
}

// streamEvents 读实时快照（没有实时快照时退回结束后的完整结果），
// 再把界面自己发出的消息合并进来按时间排序。
func (m *Model) streamEvents() []send.StreamEvent {
	var base []send.StreamEvent
	if live := m.streamLive.Load(); live != nil && len(*live) > 0 {
		base = *live
	} else if m.stream != nil {
		base = m.stream.Events
	}
	if len(m.wsSent) == 0 {
		return base
	}
	merged := make([]send.StreamEvent, 0, len(base)+len(m.wsSent))
	merged = append(merged, base...)
	merged = append(merged, m.wsSent...)
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].At < merged[j].At })
	return merged
}

// streamDropped 是超出上限被丢掉的事件数（只在流结束后知道）。
func (m *Model) streamDropped() int {
	if m.stream == nil {
		return 0
	}
	return m.stream.Dropped
}

// formatMillis 把时长写成「0.32s」这种一眼能读的形式。
func formatMillis(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 2, 64) + "s"
}

// streamBody 是响应区正文里的事件流列表。
func (m *Model) streamBody(c ui.C) {
	theme := c.Theme()
	events := m.streamEvents()
	if len(events) == 0 {
		// 加载态与空态分开：还在连的时候不能说「暂无事件」。
		if m.streamBusy {
			ui.Row(c).Gap(px(8)).Items(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "正在接收事件…").FontSize(fs(11)).Muted()
			})
			return
		}
		ui.Text(c, "这条流还没有数据。").
			FontSize(12).Muted().MaxLines(2)
		return
	}
	ui.Column(c).FillWidth().Gap(px(2)).Children(func() {
		for index, event := range events {
			m.streamEventRow(c, event, index, events, theme)
		}
		// 丢弃提示：不静默截断，明确告诉用户「后面还有，只是没留」。
		if dropped := m.streamDropped(); dropped > 0 {
			ui.Text(c, "已丢弃 "+strconv.Itoa(dropped)+" 条（超过上限 2000 条 / 8MB）").
				FontSize(fs(10)).Color(theme.Warning)
		}
	})
}

// streamEventRow 是一条事件：时间戳 + 类型 + 内容。
//
// 时间戳固定宽度右对齐，事件列表才扫得动；内容单行 Ellipsis（全局 EllipsisTooltips
// 已开，悬停能看全文）。
func (m *Model) streamEventRow(c ui.C, event send.StreamEvent, index int,
	events []send.StreamEvent, theme *base.Theme) {
	tint := theme.MutedForeground
	label := event.Name
	switch event.Kind {
	case "message":
		tint = theme.Foreground
		if label == "" {
			label = "data"
		}
	case "sent":
		tint = theme.Primary
		label = "→ " + label
		if event.Initial {
			// 连上自动发的（ws.onOpen）要和手点发的分开：排查订阅问题时
			// 分不清哪种就会误以为「我没发过这条」。
			label += " (初始)"
		}
	case "comment":
		tint = theme.MutedForeground
		label = "心跳"
	case "open":
		tint = theme.Success
		label = "已连接"
	case "close":
		tint = theme.MutedForeground
		label = "关闭"
	case "error":
		tint = theme.Danger
		label = "错误"
	case "reconnect":
		tint = theme.Warning
		label = "重连"
	}
	ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).PadY(px(1)).Children(func() {
		ui.Text(c, formatMillis(event.At)).FontSize(fs(10)).Mono().Muted().
			Width(px(56)).Shrink(0)
		ui.Text(c, label).FontSize(fs(10)).Mono().Color(tint).Width(px(64)).Shrink(0).Ellipsis()
		if event.Data == "" {
			ui.Text(c, "").Grow(1)
			return
		}
		ui.Text(c, event.Data).FontSize(fs(11)).Mono().Color(tint).
			Grow(1).MinWidth(0).Ellipsis()
		// 配对延迟：这条发出去之后，隔多久收到了下一条。调试双向接口时
		// 「发出去到回包」比两个绝对时间戳有用得多。
		if event.Kind == "sent" {
			if delay, ok := replyDelay(index, events); ok {
				ui.Text(c, "+"+formatMillis(delay)).FontSize(fs(10)).Mono().
					Muted().Shrink(0).Tooltip("发出到下一条收到的间隔")
			}
		}
	})
}

// replyDelay 算「这一条发出后，隔多久收到下一条消息」。
//
// 只在紧邻的下一条是 message 时给值：中间夹着心跳 / 关闭事件时
// 那个差值是「到心跳的间隔」，不是回包延迟，给出来会误导。
func replyDelay(index int, events []send.StreamEvent) (time.Duration, bool) {
	if index < 0 || index >= len(events) {
		return 0, false
	}
	sent := events[index]
	if sent.Kind != "sent" {
		return 0, false
	}
	for i := index + 1; i < len(events); i++ {
		switch events[i].Kind {
		case "message":
			return events[i].At - sent.At, true
		case "comment", "open":
			continue // 心跳/连接事件跳过，继续往后找
		default:
			return 0, false // 遇到关闭或错误：这次没有回包
		}
	}
	return 0, false
}

// stopStream 让用户主动结束正在跑的流。
//
// 只取消 context，收尾（标记 Stopped、补 close 事件、清 busy）都由发送侧那条
// goroutine 自己完成 —— 界面线程不碰后台状态。
func (m *Model) stopStream() {
	if m.streamStop == nil {
		return
	}
	// WebSocket 要先关连接再取消 ctx：只取消的话连接会挂到读循环自己超时。
	m.closeWS()
	m.streamStop()
	m.streamStop = nil
}

// wsSendRow 是 WebSocket 连上后出现的「再发一条」输入行。
//
// 连上之前不显示：没有连接时输入框只是个摆设。位置在地址栏与响应区之间，
// 与「发出去的消息」和「收到的消息」在同一条视线上。
func (m *Model) wsSendRow(c ui.C, entry *explorer.Entry) {
	if entry == nil || entry.Kind != explorer.KindWS || m.wsConn.Load() == nil {
		return
	}
	ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).Children(func() {
		ui.TextField(c, &m.wsDraft, "消息", "连上后可以再发一条，回车或点右侧按钮").
			Grow(1).MinWidth(0)
		sendButton := ui.Button(c, "发送消息").Icon(IconSend).Small()
		if ui.Shortcut(c, 0, "enter") || sendButton.Clicked() {
			c.After(m.sendWSMessage)
		}
	})
}

// sendWSMessage 发一条文本消息，并把这条「发出去」也记进事件流。
//
// 本地记一条 sent 事件是必要的：否则界面上只有收到的，看不出自己发过什么，
// 调试订阅/心跳类接口时没法对照。
func (m *Model) sendWSMessage() {
	conn := m.wsConn.Load()
	text := m.wsDraft
	if conn == nil || strings.TrimSpace(text) == "" {
		return
	}
	if err := conn.Send(context.Background(), text); err != nil {
		m.missing = "发送失败：" + err.Error()
		m.invalidator.Invalidate()
		return
	}
	m.wsDraft = ""
	m.missing = ""
	// 记进界面自己的列表，渲染时与后台快照合并 —— 不碰 streamLive。
	at := time.Duration(0)
	if events := m.streamEvents(); len(events) > 0 {
		at = events[len(events)-1].At
	}
	m.wsSent = append(m.wsSent, send.StreamEvent{
		Kind: "sent", Name: "text", Data: text, Size: len(text), At: at,
	})
	m.invalidator.Invalidate()
}

// closeWS 断掉持握中的连接（停止时、或换集合时调用）。
func (m *Model) closeWS() {
	if conn := m.wsConn.Load(); conn != nil {
		_ = conn.Close()
		m.wsConn.Store(nil)
	}
}

// WebSocket 断线重连的上限与退避基数。
const (
	maxWSReconnect  = 3
	wsReconnectBase = 500 * time.Millisecond
)

// waitBackoff 等一段退避时间；ctx 结束（用户停止）时返回 false。
//
// 指数退避（0.5s / 1s / 2s）而不是固定间隔：服务端一时起不来时，
// 固定 0.5s 会连着砸三次很快就用完重试次数。
func waitBackoff(ctx context.Context, attempt int) bool {
	wait := wsReconnectBase << attempt
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}

// lastEventAt 取已有事件里最大的时间戳。
//
// 重连提示没有自己的时间（它不来自网络），写死 0 会让它排在列表最前面、
// 看着像四次连接同时发生。用「上一条的时间」至少能保证它在正确的次序上。
func lastEventAt(events []send.StreamEvent) time.Duration {
	var latest time.Duration
	for _, event := range events {
		if event.At > latest {
			latest = event.At
		}
	}
	return latest
}
