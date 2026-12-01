package view

import "testing"

// 编辑区的多行文本拆成要发的几条：跳过空行、兼容 CRLF。
func TestSplitOnOpenLines(t *testing.T) {
	got := splitOnOpenLines("{\"a\":1}\n\n{\"b\":2}\r\n  \n{\"c\":3}")
	if len(got) != 3 {
		t.Fatalf("应跳空行留下 3 条，实际 %d：%q", len(got), got)
	}
	if got[2] != `{"c":3}` {
		t.Fatalf("CRLF 没处理干净：%q", got[2])
	}
	if lines := splitOnOpenLines("   \n\n"); len(lines) != 0 {
		t.Fatalf("全空白应返回空，实际 %q", lines)
	}
}
