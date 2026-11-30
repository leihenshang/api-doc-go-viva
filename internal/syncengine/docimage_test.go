package syncengine

import "testing"

// 两种写法都要抓：Markdown 的 ![]() 与 HTML 的 <img src>。
// 漏掉 HTML 的话，那类图片既不会被离线镜像，也不会在同步时本地化。
func TestDocImageURLs(t *testing.T) {
	content := "开头\n" +
		"![架构图](/doc-assets/ab12)\n" +
		"![](https://example.com/a.png \"标题\")\n" +
		"<img src=\"/uploads/cd34\" width=\"100\">\n" +
		"<img alt='x' src='https://example.com/b.jpg'/>\n" +
		"没有图片的一行\n"
	got := DocImageURLs(content)
	want := []string{"/doc-assets/ab12", "https://example.com/a.png", "/uploads/cd34", "https://example.com/b.jpg"}
	if len(got) != len(want) {
		t.Fatalf("抓到 %d 个，期望 %d：%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个 = %q，期望 %q（全部：%v）", i, got[i], want[i], got)
		}
	}
}

// 尖括号包裹与 title 都要剥掉，否则后续按 URL 匹配会失败。
func TestDocImageURLsStripsWrapperAndTitle(t *testing.T) {
	got := DocImageURLs(`![a](<https://example.com/a b.png> "t")`)
	if len(got) != 1 {
		t.Fatalf("应抓到 1 个：%v", got)
	}
	if got[0] != "https://example.com/a" {
		t.Fatalf("应剥掉尖括号与空格后的部分，实际 %q", got[0])
	}
}

func TestDocImageURLsEmpty(t *testing.T) {
	if got := DocImageURLs(""); len(got) != 0 {
		t.Fatalf("空内容不该有结果：%v", got)
	}
	if got := DocImageURLs("纯文字，没有图"); len(got) != 0 {
		t.Fatalf("没有图不该有结果：%v", got)
	}
}
