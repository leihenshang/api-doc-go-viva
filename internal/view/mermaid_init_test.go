package view

import "testing"

// %%{init: ...}%% 里只认 flowchart 段的 curve / nodeSpacing / rankSpacing。
// 这里盯住两件容易错的事：切 JSON 时不能把 %%{ 的 { 算进去；坏配置整段按没有处理。
func TestParseInitConfig(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		curve   string
		nodeSep float32
		rankSep float32
	}{
		{
			name:    "完整配置",
			line:    `%%{init: {"flowchart": {"curve": "linear", "nodeSpacing": 16, "rankSpacing": 26}}}%%`,
			curve:   "linear",
			nodeSep: 16,
			rankSep: 26,
		},
		{
			name:  "只有 curve",
			line:  `%%{init: {"flowchart": {"curve": "stepBefore"}}}%%`,
			curve: "stepbefore",
		},
		{
			name: "没有 init 行",
			line: `flowchart LR`,
		},
		{
			name: "JSON 坏掉",
			line: `%%{init: {"flowchart": {"curve": }}%%`,
		},
		{
			name:  "其它键不影响",
			line:  `%%{init: {"theme": "dark", "flowchart": {"curve": "linear"}}}%%`,
			curve: "linear",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			curve, nodeSep, rankSep := parseInitConfig(tc.line)
			if curve != tc.curve || nodeSep != tc.nodeSep || rankSep != tc.rankSep {
				t.Fatalf("得到 curve=%q nodeSep=%v rankSep=%v，期望 %q/%v/%v",
					curve, nodeSep, rankSep, tc.curve, tc.nodeSep, tc.rankSep)
			}
		})
	}
}

// 配置要真的读到图结构上，绘制时才用得到。
func TestParseMermaidReadsInitConfig(t *testing.T) {
	src := "%%{init: {\"flowchart\": {\"curve\": \"linear\", \"nodeSpacing\": 16, \"rankSpacing\": 26}}}%%\n" +
		"flowchart LR\n    A[一] --> B[二]\n    B -->|是| C[三]\n"
	d := parseMermaid(src)
	if d.edgeCurve != "linear" || d.nodeSep != 16 || d.rankSep != 26 {
		t.Fatalf("图结构没吃进配置：curve=%q nodeSep=%v rankSep=%v", d.edgeCurve, d.nodeSep, d.rankSep)
	}
	if !isSteppedCurve(d.edgeCurve) {
		t.Fatal("linear 应被判为直角折线")
	}
	if isSteppedCurve("basis") {
		t.Fatal("basis 不该被判为直角折线")
	}
}
