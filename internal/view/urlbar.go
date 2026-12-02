package view

import (
	"sort"
	"strings"
	"unicode"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/text"
	"github.com/vivaui/viva/ui"
)

// 地址栏的文本编辑。
//
// 地址栏绑的是 *ui.Field 而不是 *string：候选补全、「{{」补全与 Tab 选取都要知道
// **光标在哪**、都要把文本插到光标处，而绑字符串只剩整段赋值（那正是「点添加，
// 变量名后面的 URL 就没了」的原因）。真源仍是 m.req.url，两边的同步由 syncURLEdits
// 接管，urlMirror 记住上次一致时的文本，用来判断这一帧是谁改了它。
//
// 四条规则：
//
//	打字       框里变 → 真源跟上（并重算参数表与候选）。
//	程序改     真源变（打开请求、参数表回写、域名变量化）→ 框里跟上，光标尽量留住。
//	插入候选   插到光标处（有选区就替换选区），不覆盖别的字符。
//	交回焦点   整理一次：域名在环境里配成了变量就换成 {{变量}}（见 commitURL）。

// urlField 返回地址栏的文本框；第一次调用时建。
//
// 用指针字段而不是值字段：ui.TextField 按 Field 的地址认身份，
// 值复制会让每次绘制都换一个控件，焦点与光标跟着丢。
func (m *Model) urlField() *ui.Field {
	if m.urlBox == nil {
		m.urlBox = &ui.Field{}
	}
	return m.urlBox
}

// urlEditor 返回地址框的文本模型（保证已经建好）。
// GetEditor 之前必须先跑一次 Text：editor 是懒建的。
func (m *Model) urlEditor() *text.Editor {
	field := m.urlField()
	_ = field.Text()
	return field.GetEditor()
}

// syncURLEdits 同步地址框与 m.req.url，返回「这一帧地址真的变了」。
//
// 判断依据是 urlMirror（两边上次一致时的文本）：框里先变就是用户改的，
// 真源先变就是程序改的。两边都变时按用户改的算 —— 和 viva 绑字符串时的口径一致。
func (m *Model) syncURLEdits() bool {
	typed := m.urlField().Text()
	switch {
	case typed != m.urlMirror:
		before := m.urlMirror
		m.urlMirror = typed
		if typed == m.req.url {
			return false
		}
		m.req.url = typed
		// 刚敲进 `{{`：补上 `}}`，光标留在中间。
		m.closeBraces(before)
		return true
	case m.req.url != m.urlMirror:
		m.urlMirror = m.req.url
		m.setURLText(m.req.url)
	}
	return false
}

// pushURLToField 把真源写进地址框（程序侧的改动之后立刻调用）。
//
// syncURLEdits 在地址栏声明的那一刻跑；排在地址栏后面的分段（请求参数表）
// 改真源时已经错过这一帧，所以那边改完立刻推一次，界面上不会慢一帧。
func (m *Model) pushURLToField() {
	if m.urlMirror == m.req.url {
		return
	}
	m.urlMirror = m.req.url
	if m.urlField().Text() != m.req.url {
		m.setURLText(m.req.url)
	}
}

// setURLText 由程序改写地址框内容，光标留在原处（文本变短就夹到末尾）。
//
// 光标原本停在末尾的，改写后仍停在末尾：参数表把 query 拼进地址时就该接着往后写，
// 不能让光标莫名其妙跳回开头（框架绑字符串时 follow 也是这个口径）。
func (m *Model) setURLText(value string) {
	editor := m.urlEditor()
	caret := editor.Caret()
	atEnd := caret >= editor.RuneCount()
	editor.SetSelection(text.Range{Start: 0, End: editor.RuneCount()})
	editor.Insert(value)
	if atEnd {
		return
	}
	if caret > editor.RuneCount() {
		caret = editor.RuneCount()
	}
	editor.SetSelection(text.Range{Start: caret, End: caret})
}

// insertURLCandidate 把一段文本插到光标处（有选区就替换选区），光标落到插入内容之后。
//
// 「添加」按钮、候选列表与 Tab 选取都走这一条：以前是整段赋值，
// 光标后面的内容会被冲掉。
func (m *Model) insertURLCandidate(value string) {
	editor := m.urlEditor()
	target := editor.Selection()
	// 光标左边是没写完的 `{{名字`：把这一段一起换掉。候选是来替换它的，
	// 接在后面会变成 `{{ho{{host}}`。
	if target.Start == target.End {
		runes := []rune(editor.String())
		if start, ok := partialVarStart(runes, target.Start); ok {
			end := target.Start
			// U3 在敲完 `{{` 的那一刻就把 `}}` 补在光标右边了：候选替换的是整个
			// `{{变量}}`，那对自动补上的右括号要一起吞掉，否则地址末尾会多出 `}}`
			// （`https://{{ho` + 候选 → `https://{{host}}}}`）。
			if end+2 <= len(runes) && string(runes[end:end+2]) == "}}" {
				end += 2
			}
			target = text.Range{Start: start, End: end}
		}
	}
	editor.ReplaceRange(target, value)
	m.adoptURLText()
	m.syncParamsFromURL()
	m.refreshURLSuggest()
	m.urlPopoverOpen = false
	m.markEdited()
	m.invalidator.Invalidate()
}

// adoptURLText 把框里的文本收成真源（插入之后调用，免得下一帧被当成「用户又改了一次」）。
func (m *Model) adoptURLText() {
	m.req.url = m.urlEditor().String()
	m.urlMirror = m.req.url
}

// urlKey 是地址框拿到焦点后的按键：候选列表开着时 Tab / Shift+Tab 选中它。
//
// 只在列表开着时吃 Tab，其余情况原样交还（Tab 仍然走焦点切换）。
func (m *Model) urlKey(event gfx.KeyEvent) gfx.EventResult {
	if event.Release || event.Key != gfx.KeyTab || !m.urlPopoverOpen || len(m.urlMatches) == 0 {
		return gfx.EventResult{}
	}
	m.insertURLCandidate(m.urlMatches[0])
	return gfx.EventResult{Handled: true, Repaint: true}
}

// urlFieldFocused 报告地址框这一帧是否拿着键盘。
func (m *Model) urlFieldFocused(c ui.C, address ui.Box) bool {
	canvas := c.Canvas()
	if canvas == nil {
		return false
	}
	return canvas.Focused() == address.N().ID
}

// closeBraces 在用户敲进 `{{` 时补上 `}}`，光标停在两者之间。
//
// 两种情况不补：右边已经是 `}}`（用户自己写全了），以及改动之前那里就已经是 `{{`
// （用户在 `{{` 后面接着编辑别的位置，不该越补越多）。输入法或粘贴一次送来两个大括号
// 也算数——判据是「改完之后光标左边是 `{{`」，不是「这次多敲了一个字符」。
func (m *Model) closeBraces(before string) bool {
	editor := m.urlEditor()
	caret := editor.Caret()
	runes := []rune(editor.String())
	if caret < 2 || caret > len(runes) || string(runes[caret-2:caret]) != "{{" {
		return false
	}
	if caret+2 <= len(runes) && string(runes[caret:caret+2]) == "}}" {
		return false
	}
	if prev := []rune(before); caret >= 2 && caret <= len(prev) && string(prev[caret-2:caret]) == "{{" {
		return false
	}
	editor.Insert("}}")
	editor.SetSelection(text.Range{Start: caret, End: caret})
	m.adoptURLText()
	return true
}

// partialVarStart 找光标左边没写完的 `{{名字` 的起点（rune 下标）。
// 只有 `{{` 紧跟着一串变量名字符时才算；别的写法一律不动。
func partialVarStart(runes []rune, caret int) (int, bool) {
	if caret > len(runes) {
		return 0, false
	}
	for index := caret - 1; index >= 0; index-- {
		if runes[index] == '{' {
			if index > 0 && runes[index-1] == '{' {
				return index - 1, true
			}
			return 0, false
		}
		if !varNameRune(runes[index]) {
			return 0, false
		}
	}
	return 0, false
}

// varNameRune 是变量名里可能出现的字符：其余字符即视为「这个名字到头了」。
func varNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.'
}

// commitURL 在地址栏交回焦点时整理一次地址：域名如果在环境里配成了变量，
// 就换成 {{变量}}（U4）。
//
// 语义：**只在交回焦点时改写，不在打字过程中动手**。用户敲什么都看得见，
// 只是写完之后「wwwb.xxx.com」这类已经配成变量的域名会被换回 {{host}} ——
// 这样切换环境才真的会换域名，而不是永远打那台机器。地址里已经有 {{ 时不改。
func (m *Model) commitURL() {
	next, ok := m.hostAsVariable(m.req.url)
	if !ok {
		return
	}
	m.setURLText(next)
	m.req.url, m.urlMirror = next, next
	m.syncParamsFromURL()
	m.markEdited()
	m.invalidator.Invalidate()
}

// hostAsVariable 把地址里的 authority 换成对应的 `{{变量}}`：变量取值与它相同时才换。
//
// 两种写法都认：变量值是裸域名（`wwwb.xxx.com`，保留 scheme），
// 或带 scheme 的整段（`https://wwwb.xxx.com`，连 scheme 一起换）。
// 同名取值有多个变量时按名字排序取第一个，保证每次结果一致。
func (m *Model) hostAsVariable(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if text == "" || strings.Contains(text, "{{") {
		return "", false
	}
	scheme := ""
	rest := text
	if index := strings.Index(rest, "://"); index > 0 && index <= 8 {
		scheme, rest = rest[:index+3], rest[index+3:]
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	host, tail := rest[:end], rest[end:]
	if host == "" {
		return "", false
	}
	names := make([]string, 0, len(m.vars))
	for name := range m.vars {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := strings.TrimSuffix(strings.TrimSpace(m.vars[name]), "/")
		switch value {
		case "":
			continue
		case host:
			return scheme + "{{" + name + "}}" + tail, true
		case scheme + host:
			return "{{" + name + "}}" + tail, true
		}
	}
	return "", false
}

// hostVariableCandidate 是候选列表里那条「把当前域名换成 {{变量}}」的文本，没有就返回空。
func (m *Model) hostVariableCandidate() string {
	next, ok := m.hostAsVariable(m.req.url)
	if !ok {
		return ""
	}
	return next
}

// varSegment 是地址栏高亮渲染的一段：普通文本，或一个 {{变量}}。
type varSegment struct {
	text     string
	variable bool
}

// splitVarSegments 把地址拆成「普通文本 / 变量」交替的段，给只读态的行内高亮用。
//
// 认 {{名字}} 与「只写了 {{ 还没收尾」的半截（打字过程中很常见）：半截也按变量着色，
// 用户能立刻看出这里少了个右括号。名字为空（{{}}）不算变量。
func splitVarSegments(url string) []varSegment {
	if url == "" {
		return nil
	}
	out := make([]varSegment, 0, 4)
	rest := url
	for {
		at := strings.Index(rest, "{{")
		if at < 0 {
			break
		}
		if at > 0 {
			out = append(out, varSegment{text: rest[:at]})
		}
		tail := rest[at+2:]
		end := strings.Index(tail, "}}")
		if end < 0 {
			// 没闭合：剩下的整段都算变量片段（含名字），着色提醒用户。
			out = append(out, varSegment{text: rest[at:], variable: strings.TrimSpace(tail) != ""})
			return out
		}
		name := tail[:end]
		if strings.TrimSpace(name) == "" {
			out = append(out, varSegment{text: rest[at : at+2+end+2]})
		} else {
			out = append(out, varSegment{text: rest[at : at+2+end+2], variable: true})
		}
		rest = tail[end+2:]
	}
	if rest != "" {
		out = append(out, varSegment{text: rest})
	}
	return out
}

// urlVarNames 是 URL 里按出现顺序去重的变量名。
func urlVarNames(url string) []string {
	out := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, seg := range splitVarSegments(url) {
		if !seg.variable {
			continue
		}
		name := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(seg.text, "{{"), "}}"))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// ellipsisText 按字符数截断，超出部分用省略号收尾（变量 chips 里显示值用）。
func ellipsisText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
