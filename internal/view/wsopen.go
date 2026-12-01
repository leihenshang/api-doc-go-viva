package view

// WebSocket「连接后自动发送」（ws.onOpen）的界面侧。
//
// 单独成文件：它只属于 WS 请求页，塞进已有的分段文件会让那些已经很长的函数更难读。
// 落盘形状由 explorer 负责（顶层 ws: 段，靠 Extra 承载），这里只管草稿与界面。

import (
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/vivaui/viva/ui"
)

// splitOnOpenLines 把编辑区的多行文本拆成要发送的几条。
//
// 空行跳过：编辑区里留空行是常见的排版习惯，不该被当成「发一个空消息」。
func splitOnOpenLines(text string) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

// wsOnOpenPane 是 WebSocket 请求页的「连接后自动发送」编辑区。
//
// 只在 websocket 类型显示：SSE 没有「连上再发」的概念，请求发出去就是全部。
func (m *Model) wsOnOpenPane(c ui.C, entry *explorer.Entry) {
	if entry == nil || entry.Kind != explorer.KindWS {
		return
	}
	ui.Column(c).FillWidth().Gap(px(4)).Children(func() {
		ui.Row(c).Gap(px(6)).Items(ui.Center).Children(func() {
			ui.Text(c, "连接后自动发送").FontSize(fs(11)).Bold()
			ui.Text(c, "一行一条；连上（含重连）后按顺序发").
				FontSize(fs(10)).Muted().Ellipsis()
		})
		area := ui.TextArea(c, &m.req.wsOnOpen, "连接后自动发送",
			`{"type":"subscribe","channel":"ticker"}`).
			FillWidth().Height(px(72)).FontSize(fs(11)).Mono()
		if area.Changed() {
			m.markEdited()
		}
	})
}
