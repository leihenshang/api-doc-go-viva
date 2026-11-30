package view

import (
	"strings"
	"testing"
)

// 着色不能改变文本：每行 span 拼回去必须和原行一致，否则选择与复制就错位了。
func TestTokenizeXMLLineKeepsText(t *testing.T) {
	lines := []string{
		`<user id="1" name='张三'>文本</user>`,
		`<empty/>`,
		`  <nested><inner>hi</inner></nested>`,
		`<!-- 注释里有 > 和 < -->`,
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<中文字段 属性="值">内容</中文字段>`,
		`没有标签的纯文本`,
		`<a>`,
		`</a>`,
	}
	for _, line := range lines {
		if got := jsonLineText(tokenizeXMLLine(line)); got != line {
			t.Fatalf("拼回原文不一致：\n  输入 %q\n  输出 %q", line, got)
		}
	}
}

// 各类元素落到预期的类别：标签名绿、属性名琥珀、属性值橙、注释灰、文本正文色。
func TestTokenizeXMLLineKinds(t *testing.T) {
	line := `<user id="7">张三</user>`
	spans := tokenizeXMLLine(line)
	found := map[string]jsonKind{}
	for _, span := range spans {
		found[span.text] = span.kind
	}
	cases := map[string]jsonKind{
		"user": jsonKey,
		"id":   jsonLiteral,
		`"7"`:  jsonString,
		"张三":   jsonPlain,
	}
	for text, want := range cases {
		if got, ok := found[text]; !ok {
			t.Fatalf("没切出 %q：%+v", text, spans)
		} else if got != want {
			t.Fatalf("%q 的类别 = %v，期望 %v", text, got, want)
		}
	}

	comment := tokenizeXMLLine(`<!-- 说明 -->`)
	for _, span := range comment {
		if span.kind != jsonPunct {
			t.Fatalf("注释应整段灰色（jsonPunct），实际 %q → %v", span.text, span.kind)
		}
	}
}

// 一行挤满标签的 XML 要按 >< 断开；注释与 CDATA 内部不许断。
func TestReflowXML(t *testing.T) {
	got := reflowXML(`<a><b>1</b><c/></a>`)
	want := "<a>\n<b>1</b>\n<c/>\n</a>"
	if got != want {
		t.Fatalf("reflow = %q，期望 %q", got, want)
	}

	// 标签与标签之间允许断行，但注释与 CDATA 内部必须原样保留。
	keep := `<!-- a >< b --><x><![CDATA[ p >< q ]]></x>`
	out := reflowXML(keep)
	if !strings.Contains(out, "<!-- a >< b -->") {
		t.Fatalf("注释内部被断开：%q", out)
	}
	if !strings.Contains(out, "<![CDATA[ p >< q ]]>") {
		t.Fatalf("CDATA 内部被断开：%q", out)
	}
	if !strings.Contains(out, "\n") {
		t.Fatalf("标签之间应该补了换行：%q", out)
	}
}

// 不像 XML 的正文返回 nil，不要抢走 JSON 或纯文本的处理。
func TestParseXMLSkipsNonXML(t *testing.T) {
	for _, body := range []string{`{"a":1}`, `hello`, ``} {
		if lines, _ := parseXML(body); lines != nil {
			t.Fatalf("%q 不该被当成 XML：%+v", body, lines)
		}
	}
	if lines, _ := parseXML("<?xml version=\"1.0\"?><root><a>1</a></root>"); len(lines) == 0 {
		t.Fatal("XML 正文应切出多行")
	}
}

// 完整的 XML 响应：多行、有缩进时保持原样，且每行都能拼回原文。
func TestParseXMLKeepsIndent(t *testing.T) {
	body := "<?xml version=\"1.0\"?>\n<root>\n  <item id=\"1\">一</item>\n</root>\n"
	lines, folds := parseXML(body)
	if len(lines) != 4 {
		t.Fatalf("应有 4 行，实际 %d：%+v", len(lines), lines)
	}
	if folds != nil {
		t.Fatalf("XML 不做折叠，folds 应为 nil，实际 %v", folds)
	}
	want := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
	for i, line := range lines {
		if got := jsonLineText(line); got != want[i] {
			t.Fatalf("第 %d 行拼回不一致：%q vs %q", i, got, want[i])
		}
	}
}
