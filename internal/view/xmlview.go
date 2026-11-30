package view

// XML 响应的着色：复用 JSON 那套 span 管线（jsonLine / jsonSpan / jsonTint）。
//
// 为什么不引入第三方高亮库（chroma 等）：JSON 已经有一套自研 tokenizer，产出 jsonSpan
// 直接喂给 jsonselect 的绘制循环；再引一个库要为它单独做「字符区间 → span → 颜色」的映射，
// 体积和复杂度都换不回什么。XML 语法比 JSON 还简单，一个状态机足够。
//
// 不做 XML 折叠（jsonFoldRanges 只认 {}[]，fold 语义不同）：没有折叠表时
// isFoldable 全假，界面不画箭头，其余（着色 / 选择 / 复制 / 查找）照常工作。

import "strings"

// looksLikeXML 判断正文是否是 XML 形状：跳过 BOM 与空白后以 < 开头，
// 且不是 JSON（JSON 也可能以 < 开头？不会，但 HTML 会走到这里，按 XML 着色也没问题）。
func looksLikeXML(body string) bool {
	trimmed := strings.TrimSpace(body)
	trimmed = strings.TrimPrefix(trimmed, "\ufeff")
	return strings.HasPrefix(trimmed, "<")
}

// parseXML 把 XML 正文切成带类别的行；不像 XML 时返回 nil。
// 只按标签边界断行，不重排缩进 —— 用户文件里的换行与缩进是原样保留的。
func parseXML(body string) ([]jsonLine, map[int]int) {
	if !looksLikeXML(body) {
		return nil, nil
	}
	text := strings.ReplaceAll(body, "\r\n", "\n")
	text = strings.TrimRight(text, "\n")
	text = reflowXML(text)
	lines := strings.Split(text, "\n")
	out := make([]jsonLine, 0, len(lines))
	for _, line := range lines {
		out = append(out, tokenizeXMLLine(line))
	}
	// 折叠表留空：见文件头注释。
	return out, nil
}

// reflowXML 在一个整行挤满标签的 XML 里补换行：`><` 之间断开。
// 注释、CDATA、处理指令整段跳过 —— 它们内部也可能出现 ><（换状态机判容易错，
// 直接按闭合串找区间最稳）。
func reflowXML(text string) string {
	if !strings.Contains(text, "><") {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + len(text)/8)
	for i := 0; i < len(text); {
		if end, ok := skipXMLSpecial(text, i); ok {
			b.WriteString(text[i:end])
			i = end
			continue
		}
		if strings.HasPrefix(text[i:], "><") {
			b.WriteString(">\n")
			i++ // 只前进到下一个 <，留给 skipXMLSpecial 判断
			continue
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

// skipXMLSpecial 处理从 i 开始的注释 / CDATA / 处理指令，返回它们的结束下标。
// 没有闭合串时吃到文本末尾（容忍残缺的 XML）。
func skipXMLSpecial(text string, i int) (int, bool) {
	for _, pair := range [][2]string{
		{"<!--", "-->"},
		{"<![CDATA[", "]]>"},
		{"<?", "?>"},
	} {
		if !strings.HasPrefix(text[i:], pair[0]) {
			continue
		}
		rest := text[i:]
		if k := strings.Index(rest[len(pair[0]):], pair[1]); k >= 0 {
			return i + len(pair[0]) + k + len(pair[1]), true
		}
		return len(text), true
	}
	return 0, false
}

// tokenizeXMLLine 把一行 XML 切成 span：
//
//	标签名 → jsonKey（绿，和 JSON 的键同一个色）
//	属性名 → jsonLiteral（琥珀）
//	属性值 → jsonString（橙）
//	注释 / 声明 / 标点 → jsonPunct（灰）
//	标签外的文本 → jsonPlain（正文色）
func tokenizeXMLLine(line string) jsonLine {
	if strings.TrimSpace(line) == "" {
		return jsonLine{{text: line, kind: jsonPlain}}
	}
	spans := make(jsonLine, 0, 8)
	var text strings.Builder
	flushText := func() {
		if text.Len() > 0 {
			spans = append(spans, jsonSpan{text: text.String(), kind: jsonPlain})
			text.Reset()
		}
	}
	runes := []rune(line)
	for i := 0; i < len(runes); {
		// 标签外的文本，直到下一个 <
		if runes[i] != '<' {
			start := i
			for i < len(runes) && runes[i] != '<' {
				text.WriteRune(runes[i])
				i++
			}
			_ = start
			flushText()
			continue
		}
		// 注释 / 声明 / CDATA：整段灰
		if rest := string(runes[i:]); strings.HasPrefix(rest, "<!--") ||
			strings.HasPrefix(rest, "<?") || strings.HasPrefix(rest, "<![CDATA[") {
			end := len(runes)
			// strings.Index 返回字节偏移，runes 用下标，中文注释必须换算。
			runeOffset := func(bytePos, tail int) int {
				return i + len([]rune(rest[:bytePos])) + tail
			}
			switch {
			case strings.HasPrefix(rest, "<!--"):
				if k := strings.Index(rest, "-->"); k >= 0 {
					end = runeOffset(k, 3)
				}
			case strings.HasPrefix(rest, "<![CDATA["):
				if k := strings.Index(rest, "]]>"); k >= 0 {
					end = runeOffset(k, 3)
				}
			default:
				if k := strings.Index(rest, "?>"); k >= 0 {
					end = runeOffset(k, 2)
				}
			}
			spans = append(spans, jsonSpan{text: string(runes[i:end]), kind: jsonPunct})
			i = end
			continue
		}
		// 普通标签：< / </ / 标签名 / 属性 / >
		start := i
		i++ // 吃掉 <
		if i < len(runes) && runes[i] == '/' {
			i++
		}
		// 标签名
		nameStart := i
		for i < len(runes) && isXMLNameRune(runes[i]) {
			i++
		}
		if nameStart > 0 {
			spans = append(spans, jsonSpan{text: "<" + string(runes[start+1:nameStart]), kind: jsonPunct})
			if i > nameStart {
				spans = append(spans, jsonSpan{text: string(runes[nameStart:i]), kind: jsonKey})
			}
		}
		// 属性与收尾
		for i < len(runes) && runes[i] != '>' {
			switch {
			case runes[i] == '"' || runes[i] == '\'':
				quote := runes[i]
				valStart := i
				i++
				for i < len(runes) && runes[i] != quote {
					i++
				}
				if i < len(runes) {
					i++
				}
				spans = append(spans, jsonSpan{text: string(runes[valStart:i]), kind: jsonString})
			case runes[i] == '=':
				spans = append(spans, jsonSpan{text: "=", kind: jsonPunct})
				i++
			case runes[i] == ' ' || runes[i] == '\t':
				sp := i
				for i < len(runes) && (runes[i] == ' ' || runes[i] == '\t') {
					i++
				}
				spans = append(spans, jsonSpan{text: string(runes[sp:i]), kind: jsonPlain})
			case runes[i] == '/':
				spans = append(spans, jsonSpan{text: "/", kind: jsonPunct})
				i++
			case isXMLNameRune(runes[i]):
				sp := i
				for i < len(runes) && isXMLNameRune(runes[i]) {
					i++
				}
				spans = append(spans, jsonSpan{text: string(runes[sp:i]), kind: jsonLiteral})
			default:
				i++
			}
		}
		if i < len(runes) && runes[i] == '>' {
			i++
		}
		if len(spans) == 0 || spans[len(spans)-1].kind != jsonPunct {
			spans = append(spans, jsonSpan{kind: jsonPunct})
		}
		spans[len(spans)-1].text += ">"
	}
	flushText()
	if len(spans) == 0 {
		return jsonLine{{text: line, kind: jsonPlain}}
	}
	return spans
}

// isXMLNameRune 是 XML 名称里允许的字符（宽松：字母数字与常用标点）。
func isXMLNameRune(ch rune) bool {
	switch {
	case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
		return true
	case ch == '_' || ch == '-' || ch == '.' || ch == ':':
		return true
	}
	return ch > 0x7f // 非 ASCII 一律当名称字符：中文标签名也能着色
}
