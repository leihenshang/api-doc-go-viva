package view

import (
	"github.com/vivaui/viva/base"
	"github.com/vivaui/viva/components"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// 预览区的文字选中。
//
// 为什么不用 ui.TextSelectionArea：它只收集**页面元素**里的 Text（绘制时按节点走），
// 而 Markdown 预览是 MarkdownView 直接画到 canvas 上的字，一个 Text 节点都没有 ——
// 套上它等于什么都没选。viva 给这种自绘文本留的另一条路是 components.MarkdownView：
// OffsetAt 把窗口坐标换算成正文偏移，MarkdownPaint.Selection 把 [Anchor, Focus)
// 高亮画在文字底下。这里就用这两样自己管一份选区。
//
// 选区跟着「哪一段预览」走：内容 / 宽度变了（key 变）就整份作废，否则重排之后
// 偏移会指到别的字上。带 mermaid 的分段预览没有单一 MarkdownView 可换算，暂不支持选字。

// previewSel 是一份预览选区。
type previewSel struct {
	key    string // 选区属于哪一份预览（空表示没有选区）
	anchor int    // 按下处的正文字节偏移
	focus  int    // 此刻的正文字节偏移
	active bool   // 按下还没松开：拖动中
}

// previewSelection 是当前选中的正文，没有选区时返回空串。
func (m *Model) previewSelection() string {
	if m.docs.pv.key == "" || m.docs.pv.anchor == m.docs.pv.focus {
		return ""
	}
	return m.docs.view.SelectedText(base.TextRange{Anchor: m.docs.pv.anchor, Focus: m.docs.pv.focus})
}

// previewPointer 是预览区上的指针：按下定点、拖动扩选、松开定型。
// 坐标换算交给 MarkdownView.OffsetAt——它用的是上一帧 Paint 的原点与度量。
func (m *Model) previewPointer(event gfx.PointerEvent) gfx.EventResult {
	if !m.docs.pvReady {
		// 带 mermaid 的分段预览：没有单一视图可以换算偏移，不做选字。
		return gfx.EventResult{}
	}
	switch event.Kind {
	case gfx.PointerDown:
		if event.Button > gfx.PointerButtonPrimary {
			return gfx.EventResult{}
		}
		offset, ok := m.docs.view.OffsetAt(gfx.Point{X: event.X, Y: event.Y})
		if !ok {
			return gfx.EventResult{}
		}
		m.docs.pv = previewSel{key: m.docs.pvKey, anchor: offset, focus: offset, active: true}
		// 这里拿不到 Box，只能记一个意向：下一帧绘制时由 syncPreviewFocus 请求焦点。
		m.docs.pvRequest = true
		m.invalidator.Invalidate()
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerMove:
		if !m.docs.pv.active {
			return gfx.EventResult{}
		}
		offset, ok := m.docs.view.OffsetAt(gfx.Point{X: event.X, Y: event.Y})
		if !ok || offset == m.docs.pv.focus {
			return gfx.EventResult{}
		}
		m.docs.pv.focus = offset
		m.invalidator.Invalidate()
		return gfx.EventResult{Handled: true, Repaint: true}
	case gfx.PointerUp:
		if !m.docs.pv.active {
			return gfx.EventResult{}
		}
		m.docs.pv.active = false
		m.invalidator.Invalidate()
		return gfx.EventResult{Handled: true, Repaint: true}
	}
	return gfx.EventResult{}
}

// copyPreviewSelection 把选中的正文放进剪贴板，返回是否复制了东西。
func (m *Model) copyPreviewSelection() bool {
	text := m.previewSelection()
	if text == "" {
		return false
	}
	_ = ui.SetClipboardText(text)
	m.invalidator.Invalidate()
	return true
}

// syncPreviewFocus 让预览控件在按下后拿到焦点，并在焦点离开时作废选区。
//
// 为什么需要它：预览的选区是自绘的、不占文本系统的焦点，点一下别的输入框之后
// 高亮会一直留在画面上（用户报的就是这个）。这里在绘制期比对 Canvas 的当前焦点：
// 拿过焦点又丢了，就把选区清掉。pvFocus 是必须的闩 —— 请求焦点的那一帧焦点
// 还没落地，没有它刚选完就立刻被清空。
func (m *Model) syncPreviewFocus(c ui.C, block ui.Box) {
	m.docs.pvID = block.N().ID
	canvas := c.Canvas()
	if canvas == nil {
		return
	}
	if m.docs.pvRequest {
		m.docs.pvRequest = false
		block.RequestFocus()
		m.invalidator.Invalidate()
	}
	if canvas.Focused() == m.docs.pvID {
		m.docs.pvFocus = true
		return
	}
	if m.docs.pvFocus && !m.docs.pv.active && m.docs.pv.key != "" {
		// 焦点走到别处（点输入框、切标签）：选中态不该还留着。
		m.docs.pv = previewSel{}
		m.docs.pvFocus = false
		m.invalidator.Invalidate()
	}
}

// previewPaint 是本帧预览的绘制参数：选区只画给「它属于的那一段预览」。
func (m *Model) previewPaint(x, y float32) components.MarkdownPaint {
	paint := components.MarkdownPaint{Look: m.docs.look, X: x, Y: y}
	if m.docs.pv.key == m.docs.pvKey && m.docs.pv.anchor != m.docs.pv.focus {
		paint.Selection = base.TextRange{Anchor: m.docs.pv.anchor, Focus: m.docs.pv.focus}
	}
	return paint
}
