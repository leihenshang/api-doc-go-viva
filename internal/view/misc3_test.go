package view

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// 本文件守着「杂项问题 3」那一批修复（doc/问题记录/20261201/杂项问题3.md）：
//
//	M1 文档编辑态左右分栏可拖        TestDocEditorSplitDrags
//	M2 文档编辑态左右两栏等高        TestDocEditorPanesAlign
//	M3 文档预览可选字并复制          TestDocPreviewTextSelectable
//	R1 请求 / 响应上下分栏可拖        TestRequestSplitDrags
//	R2 「文档」分段占满 tab           TestRequestDocsFillPane
//	R3 概述失焦回文本态              TestSummaryBlurReturnsToText
//	U1/U2 候选插入到光标处           TestURLSuggestionInsertsAtCaret
//	U3 输入 {{ 自动补 }}              TestURLAutoClosesBraces
//	U4 域名按变量解析                TestURLHostUsesVariable

// dragBy 在某个命中区上按下、横 / 纵向拖一段距离再松开，像用户真拖一次分隔条。
func dragBy(t *testing.T, driver *app.Driver, label string, dx, dy float32) {
	t.Helper()
	box := hitBoundsOf(t, driver, label)
	x, y := box.X+box.Width/2, box.Y+box.Height/2
	if err := driver.Press(x, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatalf("按下 %q: %v", label, err)
	}
	pump(t, driver)
	// 分几小步移动：拖拽要越过起拖阈值，也贴近真实指针轨迹。
	for step := 1; step <= 4; step++ {
		if err := driver.Move(x+dx*float32(step)/4, y+dy*float32(step)/4); err != nil {
			t.Fatalf("拖动 %q: %v", label, err)
		}
		pump(t, driver)
	}
	if err := driver.Release(x+dx, y+dy, gfx.PointerButtonPrimary); err != nil {
		t.Fatalf("松开 %q: %v", label, err)
	}
	pump(t, driver)
}

// TestRequestSplitDrags 上下分栏的分隔条拖动要真的改高度（R1）。
func TestRequestSplitDrags(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)

	before := model.rsplit.Pos
	dragBy(t, driver, "拖动调整请求与响应的高度", 0, 80)
	if got := model.rsplit.Pos; got <= before+20 {
		t.Fatalf("往下拖 80px，请求栏高度应变成 %v 左右，实际 %v", before+80, got)
	}

	// 反向拖回来同样要生效：钳制不能把它按在某一头上。
	grown := model.rsplit.Pos
	dragBy(t, driver, "拖动调整请求与响应的高度", 0, -50)
	if got := model.rsplit.Pos; got >= grown-10 {
		t.Fatalf("往上拖 50px，高度应回落，实际 %v（拖前 %v）", got, grown)
	}
}

// splitWidths 量出左右两栏**真实渲染**的宽度（像素），而不是读 model.hsplit.Pos。
//
// 分隔条的命中矩形以分栏线为中心，所以「左宽 - 右宽」由两侧对称的内边距抵掉，
// 只剩分隔线的位置：差 = 2×线x − 侧栏宽 − 分隔条 − 窗口宽。再配上框架回写的
// 容器实宽 Span 就能解出两侧各自的宽度。只读 Pos 会得到假绿：Pos 由框架在布局里
// 回写，首栏若被内容的自然宽撑缩（未发送时响应栏那句长提示语），模型说 436、
// 屏幕上可能只剩 322，两种量法差一百多像素。
func splitWidths(t *testing.T, driver *app.Driver, model *Model) (left, right float32) {
	t.Helper()
	label := "拖动调整请求与响应的宽度"
	snap := driver.Snapshot()
	for _, hit := range snap.Hits {
		if hit.Label != label || hit.IsLabel {
			continue
		}
		line := hit.Bounds.X + hit.Bounds.Width/2
		diff := 2*line - model.split.Pos - splitterThickness - float32(snap.Width)
		total := model.hsplit.Span - splitterThickness
		return (total + diff) / 2, (total - diff) / 2
	}
	t.Fatalf("没有名为 %q 的分隔条：%v", label, painted(driver))
	return 0, 0
}

// TestRequestSplitDragsSideBySide 左右分栏的分隔条同样可拖；默认两栏各占一半，
// 窗口缩放后仍对半，缩到最小窗口时首栏也要守住 Mins(320)。
func TestRequestSplitDragsSideBySide(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	model.settings.SplitSideBySide = true
	click(t, driver, "GET 健康检查")
	pump(t, driver)

	// 此刻是「未发送」状态：响应栏里那句长提示语的自然宽最容易把请求栏撑瘦，
	// 所以这一帧正是量对半最有意义的一帧。
	if left, right := splitWidths(t, driver, model); left-right < -4 || left-right > 4 {
		t.Fatalf("默认应左右各占一半：请求栏 %.1f / 响应栏 %.1f（差 %.1f）", left, right, left-right)
	}

	// 放大窗口仍按比例对半；缩小到最小宽度时首栏收在 Mins(320)，不能更瘦。
	if err := driver.Resize(1400, 760); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	pump(t, driver)
	if left, right := splitWidths(t, driver, model); left-right < -4 || left-right > 4 {
		t.Fatalf("放大窗口后应仍对半：请求栏 %.1f / 响应栏 %.1f（差 %.1f）", left, right, left-right)
	}
	if err := driver.Resize(900, 640); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	pump(t, driver)
	// 最小窗口下首栏收在 Mins(320)：这时两栏不等宽是应该的，但不许被响应内容撑瘦
	// （曾被撑到 178，连下限都没守住）。
	if left, right := splitWidths(t, driver, model); left < px(320)-1 {
		t.Fatalf("最小窗口下请求栏不该被内容撑瘦：请求栏 %.1f / 响应栏 %.1f（下限 %v）",
			left, right, px(320))
	}
	if err := driver.Resize(1180, 760); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	pump(t, driver)

	before := model.hsplit.Pos
	dragBy(t, driver, "拖动调整请求与响应的宽度", 70, 0)
	if got := model.hsplit.Pos; got <= before+20 {
		t.Fatalf("往右拖 70px，请求栏宽度应变成 %v 左右，实际 %v", before+70, got)
	}
}

// TestDocEditorSplitDrags 文档编辑态左右分栏可拖（M1）。
func TestDocEditorSplitDrags(t *testing.T) {
	col, err := explorer.Load(filepath.Join("..", "explorer", "testdata", "docs"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	doc := firstDoc(t, col)
	model := New(col, "", nil)
	driver := openWindow(t, model)
	t.Cleanup(func() { model.setDocSplit(false) })
	model.openEntry(doc)
	model.setDocSplit(true)
	model.invalidator.Invalidate()
	pump(t, driver)

	if !hasControl(driver, "拖动调整文档与预览的宽度") {
		t.Fatalf("双屏编辑态应有可拖的分隔条：%v", painted(driver))
	}
	before := model.mdSplit.Pos
	if before <= 0 {
		t.Fatalf("分隔条位置应由首帧的可用宽度定出来，实际 %v", before)
	}
	dragBy(t, driver, "拖动调整文档与预览的宽度", 60, 0)
	if got := model.mdSplit.Pos; got <= before+20 {
		t.Fatalf("往右拖 60px，源码栏宽度应变成 %v 左右，实际 %v", before+60, got)
	}
}

// TestDocEditorPanesAlign 双屏编辑态两栏等高（M2）：工具栏不该只压左栏，
// 两边正文的起点要在同一条水平线上。
func TestDocEditorPanesAlign(t *testing.T) {
	col, err := explorer.Load(filepath.Join("..", "explorer", "testdata", "docs"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	doc := firstDoc(t, col)
	model := New(col, "", nil)
	driver := openWindow(t, model)
	t.Cleanup(func() { model.setDocSplit(false) })
	model.openEntry(doc)
	model.setDocSplit(true)
	model.invalidator.Invalidate()
	pump(t, driver)

	source := hitBoundsOf(t, driver, "文档内容")
	preview := hitBoundsOf(t, driver, "文档预览")
	if diff := preview.Y - source.Y; diff > 2 || diff < -2 {
		t.Fatalf("源码区与预览区应从同一高度开始：源码 y=%.1f 预览 y=%.1f", source.Y, preview.Y)
	}
	// 轮廓也要等高：两栏现在是同款卡片（同内边距、同页脚线），比两侧页脚文字的底边。
	// 不能比「源码控件底 vs 预览页脚底」——页脚在源码控件下面，那样比会把
	// 页脚与分隔线的高度算成误差。
	footerBottom := func(prefix string) float32 {
		for _, label := range driver.Snapshot().Labels {
			if strings.HasPrefix(label.Value, prefix) {
				return label.Bounds.Y + label.Bounds.Height
			}
		}
		return 0
	}
	left, right := footerBottom("Markdown 源码"), footerBottom("共 ")
	if left == 0 || right == 0 {
		t.Fatalf("找不到两栏的页脚：%v", painted(driver))
	}
	if diff := right - left; diff > 2 || diff < -2 {
		t.Fatalf("两栏轮廓应等高：左页脚底=%.1f 右页脚底=%.1f", left, right)
	}
}

// TestDocPreviewTextSelectable 预览区的文字要能选中并复制（M3）。
func TestDocPreviewTextSelectable(t *testing.T) {
	col, err := explorer.Load(filepath.Join("..", "explorer", "testdata", "docs"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	doc := firstDoc(t, col)
	model := New(col, "", nil)
	driver := openWindow(t, model)
	t.Cleanup(func() { model.setDocSplit(false) })
	model.openEntry(doc)
	model.setDocSplit(true)
	model.invalidator.Invalidate()
	pump(t, driver)

	// 在预览第一行上从右往左拖：那一行的文字要被选中。
	area := hitBoundsOf(t, driver, "文档预览")
	y := area.Y + 8
	if err := driver.Press(area.X+area.Width/2, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatalf("Press: %v", err)
	}
	pump(t, driver)
	for step := 1; step <= 4; step++ {
		x := area.X + area.Width/2 - (area.Width/2-4)*float32(step)/4
		if err := driver.Move(x, y); err != nil {
			t.Fatalf("Move: %v", err)
		}
		pump(t, driver)
	}
	if err := driver.Release(area.X+4, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatalf("Release: %v", err)
	}
	pump(t, driver)

	picked := model.previewSelection()
	if strings.TrimSpace(picked) == "" {
		t.Fatalf("预览区的文字拖选后应选中一段，实际 %q", picked)
	}
	driver.SetClipboard("")
	if _, err := driver.ShortcutChord(gfx.ModifierControl, 'c'); err != nil {
		t.Fatalf("Ctrl+C: %v", err)
	}
	pump(t, driver)
	if got := driver.Clipboard(); got != picked {
		t.Fatalf("选中后 Ctrl+C 应把选中的文字放进剪贴板：剪贴板=%q 选中=%q", got, picked)
	}
}

// TestDocPreviewSelectionClearsOnBlur 预览里选中文字后点到别处（失焦），选中态要清掉。
func TestDocPreviewSelectionClearsOnBlur(t *testing.T) {
	col, err := explorer.Load(filepath.Join("..", "explorer", "testdata", "docs"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	doc := firstDoc(t, col)
	model := New(col, "", nil)
	driver := openWindow(t, model)
	t.Cleanup(func() { model.setDocSplit(false) })
	model.openEntry(doc)
	model.setDocSplit(true)
	model.invalidator.Invalidate()
	pump(t, driver)

	area := hitBoundsOf(t, driver, "文档预览")
	y := area.Y + 8
	if err := driver.Press(area.X+area.Width/2, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatalf("Press: %v", err)
	}
	pump(t, driver)
	for step := 1; step <= 4; step++ {
		x := area.X + area.Width/2 - (area.Width/2-4)*float32(step)/4
		if err := driver.Move(x, y); err != nil {
			t.Fatalf("Move: %v", err)
		}
		pump(t, driver)
	}
	if err := driver.Release(area.X+4, y, gfx.PointerButtonPrimary); err != nil {
		t.Fatalf("Release: %v", err)
	}
	pump(t, driver)
	if strings.TrimSpace(model.previewSelection()) == "" {
		t.Fatalf("拖选后应产生选区：%v", painted(driver))
	}

	// 点源码编辑器：焦点离开预览，选区应该作废。
	click(t, driver, "文档内容")
	pump(t, driver)
	pump(t, driver)
	if got := model.previewSelection(); got != "" {
		t.Fatalf("失焦后预览选区应清空，实际还选中 %q", got)
	}
}

// TestRequestDocsFillPane 「文档」分段的编辑框与预览框要占满当前 tab（R2）。
func TestRequestDocsFillPane(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	// 把请求栏拉高，量「占满当前 tab」才有意义。
	model.rsplit.Pos = px(560)
	click(t, driver, "GET 健康检查")
	pump(t, driver)
	click(t, driver, "文档")
	pump(t, driver)
	click(t, driver, "编辑")
	pump(t, driver)

	editor := hitBoundsOf(t, driver, "详细说明")
	divider := hitBoundsOf(t, driver, "拖动调整请求与响应的高度")
	if gap := divider.Y - (editor.Y + editor.Height); gap > 40 {
		t.Fatalf("编辑框应占满当前 tab：编辑框底=%.0f 请求栏底=%.0f（差 %.0f）",
			editor.Y+editor.Height, divider.Y, gap)
	}
	if editor.Height < 380 {
		t.Fatalf("编辑框应占满当前 tab，实际只有 %.0f 高", editor.Height)
	}
	// 预览框与编辑框顶部对齐（两栏头部等高），并且也一路排到栏底。
	previewShape := hitBoundsOf(t, driver, "文档预览")
	if diff := previewShape.Y - editor.Y; diff > 2 || diff < -2 {
		t.Fatalf("编辑框与预览框顶部应对齐：编辑 y=%.0f 预览 y=%.0f", editor.Y, previewShape.Y)
	}
	pane := hitBoundsOf(t, driver, "文档编辑预览")
	// 相差的 20 多像素是请求卡片自己的内边距（panePadding），不算没占满。
	if gap := divider.Y - (pane.Y + pane.Height); gap > 30 {
		t.Fatalf("预览栏应占满当前 tab：预览栏底=%.0f 请求栏底=%.0f（差 %.0f）",
			pane.Y+pane.Height, divider.Y, gap)
	}
}

// TestSummaryBlurReturnsToText 概述失焦（点到没有焦点的空白处）要回到文本态（R3）。
func TestSummaryBlurReturnsToText(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)

	click(t, driver, "编辑接口概述")
	pump(t, driver)
	pump(t, driver)
	if !model.ui.summaryEditing {
		t.Fatalf("点概述应进编辑态：%v", painted(driver))
	}
	// 点到响应区里的空白处：那里没有能拿键盘的控件，焦点只是走掉。
	blank := gfx.Rect{}
	for _, label := range driver.Snapshot().Labels {
		if strings.HasPrefix(label.Value, "尚未发送") {
			blank = label.Bounds
		}
	}
	if blank.Width <= 0 {
		t.Fatalf("找不到响应区的空白：%v", painted(driver))
	}
	if err := driver.Click(blank.X+blank.Width/2, blank.Y+blank.Height/2); err != nil {
		t.Fatalf("Click: %v", err)
	}
	pump(t, driver)
	pump(t, driver)
	if model.ui.summaryEditing {
		t.Fatalf("焦点走掉后应回到文本态：%v", painted(driver))
	}
	if hasControl(driver, "概述") {
		t.Fatalf("回到文本态就不该再留着输入框：%v", painted(driver))
	}
}

// TestURLSuggestionInsertsAtCaret 候选点一下 / 按 Tab 都是插到光标处，不覆盖别的字符（U1、U2）。
func TestURLSuggestionInsertsAtCaret(t *testing.T) {
	dir := writeVarCollection(t, "https://example.invalid/api/list", "")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	model.vars = map[string]string{"host": "wwwb.xxx.com"}
	click(t, driver, "GET 变量请求")
	pump(t, driver)

	// 光标停在没写完的 `{{` 后面：候选应当替换掉这半截，后面的 `/api/list` 一个字符都不能丢。
	model.req.url = "https://{{/api/list"
	model.urlField().SetText(model.req.url)
	model.urlField().Select(len("https://{{"), len("https://{{"))
	model.refreshURLSuggest()
	model.invalidator.Invalidate()
	pump(t, driver)

	click(t, driver, "补全 {{host}}")
	pump(t, driver)
	if want := "https://{{host}}/api/list"; model.req.url != want {
		t.Fatalf("点候选后地址应是 %q（替换到光标处），实际 %q", want, model.req.url)
	}
	if got := model.urlField().Text(); got != model.req.url {
		t.Fatalf("地址栏文本框应与真源一致：框里 %q 真源 %q", got, model.req.url)
	}

	// Tab 走同一条插入路径：得先让地址栏拿着键盘（真实场景是用户正在打字）。
	model.req.url = "https://{{/next"
	model.urlField().SetText(model.req.url)
	click(t, driver, "地址")
	pump(t, driver)
	model.urlField().Select(len("https://{{"), len("https://{{"))
	model.refreshURLSuggest()
	model.invalidator.Invalidate()
	pump(t, driver)
	if err := driver.Key(gfx.KeyTab, 0); err != nil {
		t.Fatalf("Tab: %v", err)
	}
	pump(t, driver)
	if want := "https://{{host}}/next"; model.req.url != want {
		t.Fatalf("Tab 选候选后地址应是 %q，实际 %q", want, model.req.url)
	}
}

// TestURLAutoClosesBraces 输入 `{{` 自动补上 `}}`，光标留在中间（U3）。
func TestURLAutoClosesBraces(t *testing.T) {
	dir := writeVarCollection(t, "", "")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 变量请求")
	pump(t, driver)

	model.req.url = "https://host"
	model.urlField().SetText(model.req.url)
	model.urlField().Select(len("https://host"), len("https://host"))
	pump(t, driver)
	click(t, driver, "地址")
	pump(t, driver)
	if err := driver.Type("{{"); err != nil {
		t.Fatalf("Type: %v", err)
	}
	for range 3 {
		pump(t, driver)
	}
	if want := "https://host{{}}"; model.req.url != want {
		t.Fatalf("输入 {{ 后地址应是 %q，实际 %q", want, model.req.url)
	}
	caret := model.urlField().GetEditor().Caret()
	if want := len("https://host{{"); caret != want {
		t.Fatalf("补全后光标应停在 {{ 与 }} 之间（第 %d 个字符），实际 %d", want, caret)
	}
}

// TestURLHostUsesVariable 地址里的域名与环境变量取值相同时按 {{变量}} 走（U4）。
func TestURLHostUsesVariable(t *testing.T) {
	dir := writeVarCollection(t, "", "")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	model.vars = map[string]string{"host": "wwwb.xxx.com"}
	click(t, driver, "GET 变量请求")
	pump(t, driver)

	model.req.url = "wwwb.xxx.com/api/list"
	model.urlField().SetText(model.req.url)
	model.urlField().Select(len(model.req.url), len(model.req.url))
	model.refreshURLSuggest()
	model.invalidator.Invalidate()
	pump(t, driver)
	// 打字时就有一条「换成 {{host}}」，认得出这个域名已经配成了变量。
	if !hasControl(driver, "换成 {{host}}/api/list") {
		t.Fatalf("地址栏应提示「换成 {{host}}/api/list」：%v", painted(driver))
	}
	// 地址栏交出焦点（用户改完地址去做别的事）时才改写，不打断打字。
	model.commitURL()
	if want := "{{host}}/api/list"; model.req.url != want {
		t.Fatalf("域名在环境里配成了变量，地址应用 %q，实际 %q", want, model.req.url)
	}
	if got := model.urlField().Text(); got != model.req.url {
		t.Fatalf("改写后文本框要跟着变：框里 %q 真源 %q", got, model.req.url)
	}
}

// firstDoc 取集合里第一篇文档。
func firstDoc(t *testing.T, col *explorer.Collection) *explorer.Entry {
	t.Helper()
	for _, entry := range col.Entries {
		if entry.IsDoc() {
			return entry
		}
	}
	t.Fatal("夹子里没有文档")
	return nil
}

// TestExampleLabelFitsItsControl 守住「示例下拉里模型给的文字与画面上画出来的文字必然一致」。
//
// 这条不变量靠**按显示宽度**截断来保证：一旦退回按字数截，宽度就随数字字形变化，
// 宽一点的组合（下面这些样本）会被渲染层再截一个字，模型 label 与画面就对不上——
// 而那个下拉是按画面文字点选的（TestResponseExamplesSaveSwitchDelete）。
func TestExampleLabelFitsItsControl(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// 时间戳里全是宽数字、带状态码后缀：最容易把 130px 的触发器撑破的组合。
	names := []string{
		"99-99 99:99:99 · 999",
		"00-00 00:00:00 · 200",
		"11-11 11:11:11 · 111",
		"08-08 08:08:08 · 808",
		"12-02 00:03:01 · 200",
	}
	for _, name := range names {
		if _, err := explorer.SaveExample(col.Dir, "健康检查.yml", explorer.Example{
			Name: name, Method: "GET", URL: "http://example.invalid/healthz", Status: 200, Body: `{"n":1}`,
		}); err != nil {
			t.Fatalf("SaveExample(%q): %v", name, err)
		}
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 健康检查")
	pump(t, driver)
	if len(model.exRows) != len(names) {
		t.Fatalf("示例数量不对：%+v", model.exRows)
	}

	style := gfx.TextStyle{Size: model.theme.Metrics.FontSizeM, Weight: gfx.WeightRegular}
	limit := model.exampleLabelWidth()
	if model.canvas == nil {
		t.Fatal("窗口画过一帧之后模型该知道本帧绘制面")
	}
	for _, item := range model.exRows {
		label := model.exampleLabel(item.File)
		if width := model.canvas.TextWidthStyle(label, style); width > limit {
			t.Fatalf("标签 %q 宽 %.1f 超过触发器可用宽度 %.1f", label, width, limit)
		}
		// 画面上必须找得到同一串字（触发器按它画，渲染层没有二次截断）。
		model.exSel = item.File
		model.invalidator.Invalidate()
		pump(t, driver)
		if !shows(driver, label) {
			t.Fatalf("画面上的标签与模型不一致：想要 %q，实际 %v", label, painted(driver))
		}
	}
}

// TestURLCandidateSwallowsAutoBraces 敲 `{{` 让 U3 补了 `}}` 之后，直接点候选 / 按 Tab
// 必须把那对自动补上的 `}}` 一起换掉：地址末尾不能多出 `}`，光标后面的内容也不能丢。
//
// 这是 U1/U3 的交叉路径：TestURLSuggestionInsertsAtCaret 用 SetText 摆位置，
// 绕过了 closeBraces，所以这条缺口原先没被覆盖（QA 回归时发现）。
func TestURLCandidateSwallowsAutoBraces(t *testing.T) {
	dir := writeVarCollection(t, "", "")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	model.vars = map[string]string{"host": "wwwb.xxx.com"}
	click(t, driver, "GET 变量请求")
	pump(t, driver)

	// setup 把地址摆成 url、光标停在 caret 处，并让地址栏拿着键盘。
	setup := func(url string, caret int) {
		model.req.url = url
		model.urlField().SetText(model.req.url)
		click(t, driver, "地址")
		pump(t, driver)
		model.urlField().Select(caret, caret)
		model.invalidator.Invalidate()
		pump(t, driver)
	}
	// bracesOf 数一遍 `{{` / `}}`：交叉路径最容易多出一对闭合。
	bracesOf := func(text string) (int, int) {
		return strings.Count(text, "{{"), strings.Count(text, "}}")
	}
	// typeChars 逐字敲键：真实打字一个字一个事件，`{{` 的自动补全只有这样才触发。
	typeChars := func(chars string) {
		for _, key := range chars {
			if err := driver.Type(string(key)); err != nil {
				t.Fatalf("Type %q: %v", key, err)
			}
			for range 2 {
				pump(t, driver)
			}
		}
	}

	// ① 光标停在地址中间（后面还有 /api/list）：敲 `{{` → 自动补成 `{{}}` → 点候选。
	// 尾巴一个字符不能丢，大括号也必须正好一对。
	setup("https:///api/list", len("https://"))
	typeChars("{{")
	if got := model.req.url; got != "https://{{}}/api/list" {
		t.Fatalf("输入 {{ 应自动补成 https://{{}}/api/list，实际 %q", got)
	}
	click(t, driver, "补全 {{host}}")
	pump(t, driver)
	if want := "https://{{host}}/api/list"; model.req.url != want {
		t.Fatalf("点候选后应是 %q（插在光标处、吞掉自动补的 }}），实际 %q", want, model.req.url)
	}
	if open, closed := bracesOf(model.req.url); open != 1 || closed != 1 {
		t.Fatalf("大括号应正好一对，实际 {{ x%d、}} x%d：%q", open, closed, model.req.url)
	}

	// ② 逐字敲 `{{` + 变量名（光标停在自动补的 `}}` 之前）→ 点候选不留尾巴。
	setup("https://", len("https://"))
	typeChars("{{host")
	if got := model.req.url; got != "https://{{host}}" {
		t.Fatalf("敲完变量名应是 https://{{host}}，实际 %q", got)
	}
	click(t, driver, "补全 {{host}}")
	pump(t, driver)
	if want := "https://{{host}}"; model.req.url != want {
		t.Fatalf("点候选后不该多出 }}：期望 %q，实际 %q", want, model.req.url)
	}

	// ③ Tab 走同一条插入路径。
	setup("https://", len("https://"))
	typeChars("{{")
	if err := driver.Key(gfx.KeyTab, 0); err != nil {
		t.Fatalf("Tab: %v", err)
	}
	pump(t, driver)
	if want := "https://{{host}}"; model.req.url != want {
		t.Fatalf("Tab 选候选后不该多出 }}：期望 %q，实际 %q", want, model.req.url)
	}
	if open, closed := bracesOf(model.req.url); open != 1 || closed != 1 {
		t.Fatalf("Tab 之后大括号应正好一对，实际 {{ x%d、}} x%d：%q", open, closed, model.req.url)
	}
}

// TestURLHostCommitsOnBlurToBlank 域名回写（U4）要真的挂在「失焦」上：
// 点在没有控件的空白处（响应区的说明文字）也得触发，不能只认点控件那种失焦。
//
// 走 c.After 时这一帧是非事件绘制，框架会**丢弃**回调（AfterPaint 只在点击 /
// 指针事件的绘制里生效），所以这条路径必须像 R3 一样直接改状态。
func TestURLHostCommitsOnBlurToBlank(t *testing.T) {
	dir := writeVarCollection(t, "", "")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	model.vars = map[string]string{"host": "wwwb.xxx.com"}
	click(t, driver, "GET 变量请求")
	pump(t, driver)

	model.req.url = "wwwb.xxx.com/v1/items"
	model.urlField().SetText(model.req.url)
	click(t, driver, "地址")
	pump(t, driver)
	model.urlField().Select(len(model.req.url), len(model.req.url))
	model.invalidator.Invalidate()
	pump(t, driver)

	// 点响应区里那句说明文字：那一带没有能拿键盘的控件，焦点只是走掉。
	blank := gfx.Rect{}
	for _, label := range driver.Snapshot().Labels {
		if strings.HasPrefix(label.Value, "尚未发送") {
			blank = label.Bounds
		}
	}
	if blank.Width <= 0 {
		t.Fatalf("找不到响应区的空白：%v", painted(driver))
	}
	if err := driver.Click(blank.X+blank.Width/2, blank.Y+blank.Height/2); err != nil {
		t.Fatalf("Click: %v", err)
	}
	pump(t, driver)
	pump(t, driver)
	if want := "{{host}}/v1/items"; model.req.url != want {
		t.Fatalf("失焦到空白处也要做域名回写：期望 %q，实际 %q", want, model.req.url)
	}
	if got := model.urlField().Text(); got != model.req.url {
		t.Fatalf("回写后文本框要跟着变：框里 %q 真源 %q", got, model.req.url)
	}
}

// TestResponseViewSwitchMeasuresResponseWidth 「格式化 / 原始」两段画在**响应卡片**里，
// 该并排还是收成图标要看响应栏宽度。旧实现量的是请求栏（paneWidth）：大窗口下请求列
// 拖宽后它仍是 1300+，两段就会并排画出卡片、甚至窗口外（1920 + Ratio 0.85 时
// 「原始」落在 1930..1997，窗口只有 1920）。
func TestResponseViewSwitchMeasuresResponseWidth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"ok":true,"n":1}`)
	}))
	defer srv.Close()

	col, err := explorer.Load(writeCollection(t, srv.URL))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindowSized(t, model, 1920)
	t.Cleanup(func() { model.setSplitLayout(false) })
	click(t, driver, "GET 健康检查")
	pump(t, driver)
	click(t, driver, "发送")
	waitFor(t, driver, "200")
	model.setSplitLayout(true)
	pump(t, driver)

	countModes := func() (int, float32) {
		count, rightmost := 0, float32(0)
		for _, hit := range driver.Snapshot().Hits {
			if hit.IsLabel || (hit.Label != "格式化" && hit.Label != "原始") {
				continue
			}
			count++
			if edge := hit.Bounds.X + hit.Bounds.Width; edge > rightmost {
				rightmost = edge
			}
		}
		return count, rightmost
	}

	// 把请求栏拖到 0.85：响应内宽只剩两百多，两段必须收成一个图标按钮。
	model.hsplit.Ratio = 0.85
	for frame := 0; frame < 3; frame++ {
		model.invalidator.Invalidate()
		pump(t, driver)
	}
	modes, rightmost := countModes()
	if modes != 1 {
		t.Fatalf("响应栏被拖到很窄时应收成 1 个图标按钮，实际 %d 个切换控件（旧实现会并排画出卡片）", modes)
	}
	// 卡片右缘 = 窗口宽 - 详情区内边距；控件右缘越过窗口就说明又画到外面了。
	if limit := float32(driver.Snapshot().Width) - 16; rightmost > limit {
		t.Fatalf("切换控件右缘 %.0f 越出卡片（上限 %.0f）", rightmost, limit)
	}

	// 反向：窗口同样 1920、但请求栏没拖（各占一半），响应内宽约 780，
	// 应该恢复成两段并排 —— 窄栏只是一条分支，不是永远收图标。
	model.hsplit.Ratio = 0.5
	for frame := 0; frame < 3; frame++ {
		model.invalidator.Invalidate()
		pump(t, driver)
	}
	if modes, _ = countModes(); modes != 2 {
		t.Fatalf("对半时响应内宽约 780，两段应并排，实际 %d 个", modes)
	}
}
