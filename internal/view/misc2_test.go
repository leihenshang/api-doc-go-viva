package view

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leihenshang/api-doc-go-share/collection"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/send"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"gopkg.in/yaml.v3"
)

// 本文件覆盖 doc/问题记录/20261201/杂项问题2-完成.md 的四个问题：
//
//	E1 没有环境清单时打不开「环境管理」
//	E2 环境下拉在没有环境列表时顶上多两条横线
//	R1 概述放到接口标题下方、淡色显示、点击原地编辑
//	R2 URL 与「请求参数」双向实时同步（且同名参数只发一次）

// TestEnvSettingsOpensWithoutAnyEnv 一个环境都没有时也要能进环境管理：
// 弹窗进空态，按「保存」被拦下并提示「先新建一个环境」，不落盘空名环境。
func TestEnvSettingsOpensWithoutAnyEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := makeCollection(t, "没环境的集合", "接口")
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if names, listErr := explorer.ListEnvs(dir); listErr != nil || len(names) != 0 {
		t.Fatalf("前置条件：集合里不该有环境，实际 %v %v", names, listErr)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	if len(model.ui.envs) != 0 || model.envName != "" {
		t.Fatalf("前置条件：应无环境，实际 envs=%v envName=%q", model.ui.envs, model.envName)
	}

	// 走真实入口：点环境下拉按钮 → 点「环境设置…」。
	click(t, driver, "无环境")
	pump(t, driver)
	if !hasControl(driver, "环境设置…") {
		t.Fatalf("没有环境时「环境设置…」也该可点：%v", painted(driver))
	}
	click(t, driver, "环境设置…")
	pump(t, driver)
	pump(t, driver) // 菜单关闭 + 弹窗打开各占一帧

	if !model.ui.envOpen {
		t.Fatalf("没有环境时也应打开环境管理：envErr=%q %v", model.ui.envErr, painted(driver))
	}
	if model.ui.envErr != "" {
		t.Fatalf("空态不该报错：%q", model.ui.envErr)
	}
	if len(model.ui.envRows) != 0 || model.ui.envSel != "" || model.ui.envNameEdit != "" {
		t.Fatalf("空态应是空表、不选中任何环境：rows=%d sel=%q name=%q",
			len(model.ui.envRows), model.ui.envSel, model.ui.envNameEdit)
	}
	// 空态左侧的「新建环境」还在，用户能从这里继续。
	if !hasControl(driver, "新建环境") {
		t.Fatalf("空态应留有「新建环境」入口：%v", painted(driver))
	}

	// 空态不填名字直接按「保存」：拦住并说明要填名字，不落盘空名环境。
	click(t, driver, "保存")
	pump(t, driver)
	if model.ui.envErr != "填一个环境名再保存" {
		t.Fatalf("空名保存应提示「填一个环境名再保存」，实际 %q", model.ui.envErr)
	}
	if !model.ui.envOpen {
		t.Fatal("被拦下时弹窗不该关掉")
	}
	if names, listErr := explorer.ListEnvs(dir); listErr != nil || len(names) != 0 {
		t.Fatalf("空名保存不该写出环境：%v %v", names, listErr)
	}

	// 填了名字 + 变量后直接保存：空态保存就是新建，不该再要求先点「新建环境」。
	model.ui.envNameEdit = "dev"
	model.ui.envRows = []*kvRow{{name: "host", value: "https://example.invalid", enabled: true}}
	click(t, driver, "保存")
	pump(t, driver)
	if model.ui.envErr != "" {
		t.Fatalf("空态填了名字保存不该报错：%q", model.ui.envErr)
	}
	if model.ui.envOpen {
		t.Fatal("保存成功后弹窗应关闭")
	}
	names, err := explorer.ListEnvs(dir)
	if err != nil {
		t.Fatalf("ListEnvs: %v", err)
	}
	if len(names) != 1 || names[0] != "dev" {
		t.Fatalf("空态保存应新建 dev 环境：%v", names)
	}
	if vars, loadErr := explorer.LoadEnv(dir, "dev"); loadErr != nil || vars["host"] != "https://example.invalid" {
		t.Fatalf("变量没写进环境：%v %v", vars, loadErr)
	}
	if model.envName != "dev" {
		t.Fatalf("新建后应切到该环境：%q", model.envName)
	}
}

// TestEnvMenuHasNoExtraSeparatorsWithoutEnvs 环境下拉在没有环境列表时不再顶横线。
//
// 分隔条不是可交互元素、也不进无障碍快照（Snapshot 只有 Hits / Labels），
// 所以这里断言的是**绘制期真正用的那份项序列**（envMenuItems，绘制期只做机械翻译）：
// 没有环境时序列里一个分隔条都没有、总共只有「环境设置…」；有环境时正好一条，
// 位置在环境列表与「环境设置…」之间。这样「把守卫去掉、无条件画分隔条」这类
// 回归会被直接抓住，而不是只锁住某个布尔函数的返回值。
func TestEnvMenuHasNoExtraSeparatorsWithoutEnvs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	empty := makeCollection(t, "没环境的集合", "接口")
	col, err := explorer.Load(empty)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	if seps := countMenuKind(model.envMenuItems(), envItemSeparator); seps != 0 {
		t.Fatalf("没有环境列表时不该有分隔条，实际 %d 条：%+v", seps, model.envMenuItems())
	}
	if items := model.envMenuItems(); len(items) != 1 || items[0].kind != envItemSettings {
		t.Fatalf("没有环境时菜单只该有「环境设置…」，实际 %+v", items)
	}

	click(t, driver, "无环境")
	pump(t, driver)
	// 菜单里只有「环境设置…」一项：没有环境名可列，横线上面什么都没有。
	if !hasControl(driver, "环境设置…") {
		t.Fatalf("菜单缺少「环境设置…」：%v", painted(driver))
	}
	if hasControl(driver, "环境 无环境") || hasControl(driver, "dev") {
		t.Fatalf("没有环境时菜单不该列出环境项：%v", painted(driver))
	}
	click(t, driver, "环境设置…")
	pump(t, driver)
	model.ui.envOpen = false
	model.invalidator.Invalidate()

	// 有环境：一条分隔条，夹在环境列表与「环境设置…」之间。
	if err := explorer.CreateEnv(empty, "dev"); err != nil {
		t.Fatalf("CreateEnv: %v", err)
	}
	model.refreshEnvs()
	if len(model.ui.envs) != 1 {
		t.Fatalf("应有 1 个环境，实际 %v", model.ui.envs)
	}
	items := model.envMenuItems()
	if seps := countMenuKind(items, envItemSeparator); seps != 1 {
		t.Fatalf("有环境列表时应有 1 条分隔条，实际 %d 条：%+v", seps, items)
	}
	if len(items) != 3 || items[0].kind != envItemEnv || items[0].name != "dev" ||
		items[1].kind != envItemSeparator || items[2].kind != envItemSettings {
		t.Fatalf("项序列不对：%+v", items)
	}

	// 绘制期只允许有一个 menu.Separator() 调用（就在 case envItemSeparator 里）：
	// 有人再塞一条无条件横线时这里立刻红，不必等到肉眼看界面。
	if got := countMenuSeparatorCalls(t, "page.go", "envPicker"); got != 1 {
		t.Fatalf("envPicker 里 menu.Separator() 应只有 1 处（由项序列决定画不画），实际 %d 处", got)
	}
}

// countMenuSeparatorCalls 数某个函数里有几处 menu.Separator() 调用。
// 分隔条画不出来到无障碍快照，只能在源码层面钉住「几处调用」。
func countMenuSeparatorCalls(t *testing.T, file, funcName string) int {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s: %v", file, err)
	}
	count := 0
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if ok && selector.Sel.Name == "Separator" {
				count++
			}
			return true
		})
	}
	return count
}

// countMenuKind 数菜单项里某个种类出现了几次。
func countMenuKind(items []envMenuItem, kind envMenuItemKind) int {
	count := 0
	for _, item := range items {
		if item.kind == kind {
			count++
		}
	}
	return count
}

// TestSummaryLineClickToEdit 接口概述排在标题下方、淡色显示，点一下原地变输入框；
// 回车或失焦回到文本态，值写回 m.req.summary 并标脏。
func TestSummaryLineClickToEdit(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)

	// ① 有概述：标题下方显示原文，点它进编辑态。
	click(t, driver, "GET 健康检查")
	pump(t, driver)
	if !shows(driver, "服务探活") {
		t.Fatalf("标题下方应显示概述：%v", painted(driver))
	}
	if !hasControl(driver, "编辑接口概述") {
		t.Fatalf("概述行末应有编辑图标：%v", painted(driver))
	}
	if hasControl(driver, "接口概述") {
		t.Fatal("概述文本本身不该再是点击目标（改由行末图标编辑）")
	}
	if hasControl(driver, "概述") {
		t.Fatal("文本态不该出现概述输入框")
	}
	click(t, driver, "编辑接口概述")
	pump(t, driver)
	pump(t, driver)
	if !model.ui.summaryEditing {
		t.Fatalf("点概述应进编辑态：%v", painted(driver))
	}
	if !hasControl(driver, "概述") {
		t.Fatalf("编辑态应出现概述输入框：%v", painted(driver))
	}
	// 进编辑态就自动拿键盘（AutoFocus），用户不用再点一下。
	if !focusedControl(driver, "概述") {
		t.Fatalf("概述输入框应自动获得焦点：%v", painted(driver))
	}

	// 退出编辑态：这里用状态复位，真实失焦已由 TestSummaryBlurReturnsToText 覆盖
	// （那条点响应区空白，不依赖菜单开合）。
	click(t, driver, "概述")
	pump(t, driver)
	model.endSummaryEdit()
	model.invalidator.Invalidate()
	pump(t, driver)
	if model.ui.summaryEditing {
		t.Fatalf("退出后应回到文本态：%v", painted(driver))
	}

	// ② 概述为空：显示可点的占位提示，点进去打字 + 回车落地。
	click(t, driver, "DELETE 删除")
	pump(t, driver)
	if !hasControl(driver, "编辑接口概述") {
		t.Fatalf("概述为空时行末也该有编辑图标：%v", painted(driver))
	}
	if !shows(driver, "添加概述") {
		t.Fatalf("概述为空时应显示「添加概述」：%v", painted(driver))
	}
	click(t, driver, "编辑接口概述")
	pump(t, driver)
	pump(t, driver)
	if !model.ui.summaryEditing {
		t.Fatal("点编辑图标也应进编辑态")
	}
	click(t, driver, "概述")
	pump(t, driver)
	if err := driver.Type("删除一个资源"); err != nil {
		t.Fatalf("Type: %v", err)
	}
	pump(t, driver)
	if err := driver.Key(gfx.KeyEnter, 0); err != nil {
		t.Fatalf("Enter: %v", err)
	}
	pump(t, driver)
	pump(t, driver)
	if model.req.summary != "删除一个资源" {
		t.Fatalf("概述没写回草稿：%q", model.req.summary)
	}
	if !model.req.dirty {
		t.Fatal("改概述应标脏")
	}
	if model.ui.summaryEditing {
		t.Fatal("回车后应回到文本态")
	}
	if !shows(driver, "删除一个资源") {
		t.Fatalf("文本态应显示新概述：%v", painted(driver))
	}

	// 保存链路不变：概述写进请求文件。
	model.saveRequest()
	raw, readErr := os.ReadFile(filepath.Join(col.Dir, "删除.yml"))
	if readErr != nil {
		t.Fatalf("读回文件: %v", readErr)
	}
	if !strings.Contains(string(raw), "summary: 删除一个资源") {
		t.Fatalf("概述没保存到文件：\n%s", raw)
	}
}

// TestURLAndParamsSyncBothWays URL 与「请求参数」双向实时同步，
// 且保存时地址只留 base —— 否则发送会把同名参数拼两遍。
func TestURLAndParamsSyncBothWays(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: 同步集合\n")
	// 地址写成 {{host}}/q：短，地址栏画得全（长地址会被栏宽裁掉，看不见 query），
	// 顺带验证变量原样保留、不被转义。
	writeFile(t, filepath.Join(dir, "查询.yml"), `info:
  name: 查询
  type: http
  seq: 1
meta:
  uid: viva-sync
http:
  method: GET
  url: '{{host}}/q'
  params: []
  headers: []
  body:
    type: none
`)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", map[string]string{"host": "http://example.invalid", "v": "tok"})
	driver := openWindow(t, model)
	click(t, driver, "GET 查询")
	pump(t, driver)

	// ① 参数表 → 地址：加一行 a=1，地址栏立刻出现 ?a=1。
	click(t, driver, "请求参数")
	pump(t, driver)
	click(t, driver, "添加参数")
	pump(t, driver)
	clickText(t, driver, "name")
	pump(t, driver)
	if err := driver.Type("a"); err != nil {
		t.Fatalf("Type name: %v", err)
	}
	pump(t, driver)
	clickText(t, driver, "value")
	pump(t, driver)
	if err := driver.Type("1"); err != nil {
		t.Fatalf("Type value: %v", err)
	}
	pump(t, driver)
	if model.req.url != "{{host}}/q?a=1" {
		t.Fatalf("参数表应实时拼进地址：%q", model.req.url)
	}
	if !shows(driver, "{{host}}/q?a=1") {
		t.Fatalf("地址栏应显示 {{host}}/q?a=1：%v", painted(driver))
	}

	// 值里的 {{变量}} 原样写进地址，不做 URL 转义（转义会把它改成 %7B%7B…）。
	click(t, driver, "添加参数")
	pump(t, driver)
	clickText(t, driver, "name")
	pump(t, driver)
	if err := driver.Type("token"); err != nil {
		t.Fatalf("Type name: %v", err)
	}
	pump(t, driver)
	clickText(t, driver, "value")
	pump(t, driver)
	if err := driver.Type("{{v}}"); err != nil {
		t.Fatalf("Type value: %v", err)
	}
	pump(t, driver)
	if model.req.url != "{{host}}/q?a=1&token={{v}}" {
		t.Fatalf("{{变量}} 应原样保留、不转义：%q", model.req.url)
	}

	// ② 地址 → 参数表：在地址末尾补 &b=2，参数表出现 b=2。
	clickAtEndOf(t, driver, "地址")
	pump(t, driver)
	if err := driver.Type("&b=2"); err != nil {
		t.Fatalf("Type url: %v", err)
	}
	pump(t, driver)
	if model.req.url != "{{host}}/q?a=1&token={{v}}&b=2" {
		t.Fatalf("地址应保留用户输入：%q", model.req.url)
	}
	params := map[string]string{}
	for _, row := range model.req.params {
		params[row.name] = row.value
	}
	if len(model.req.params) != 3 || params["a"] != "1" || params["token"] != "{{v}}" || params["b"] != "2" {
		t.Fatalf("地址里的 query 应解析进参数表：%+v", model.req.params)
	}
	// 参数表在同一帧里就跟着变（地址栏画在它前面，重建的行当帧可见）。
	if !shows(driver, "b") || !shows(driver, "2") {
		t.Fatalf("参数表应显示新解析出来的 b=2：%v", painted(driver))
	}

	// ③ 保存：地址只留 base，query 全在 params 段。
	// 保存动作本身由 Ctrl+S 与「更多操作 → 保存请求」共用的 saveRequest 承担，
	// 这里直接调它（无头驱动里点弹层菜单不稳），验的是落盘内容。
	model.saveRequest()
	pump(t, driver)
	raw, readErr := os.ReadFile(filepath.Join(dir, "查询.yml"))
	if readErr != nil {
		t.Fatalf("读回文件: %v", readErr)
	}
	if !strings.Contains(string(raw), "url: '{{host}}/q'") {
		t.Fatalf("落盘的地址应只留 base：\n%s", raw)
	}
	for _, want := range []string{"name: a", "name: token", "name: b", `value: "1"`, `value: '{{v}}'`, `value: "2"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("参数段缺少 %q：\n%s", want, raw)
		}
	}
	if strings.Contains(string(raw), "url: '{{host}}/q?") || strings.Contains(string(raw), "url: {{host}}/q?") {
		t.Fatalf("落盘的地址不该带 query：\n%s", raw)
	}
}

// TestURLParamsAreSentOnce 保存后再发送，同名参数只出现一次。
//
// 这是「保存时地址只写 base」的直接后果：send.build 会先把地址自己的 query
// 解析出来、再把启用的参数行 Add 进去，地址和参数段都写着同一个名字就会发两遍。
func TestURLParamsAreSentOnce(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: 去重集合\n")
	// 老写法：地址带 query，参数段里也写着同名参数（重复发送的来源）。
	writeFile(t, filepath.Join(dir, "去重.yml"), fmt.Sprintf(`info:
  name: 去重
  type: http
  seq: 1
meta:
  uid: viva-once
http:
  method: GET
  url: %q
  params:
    - name: a
      value: "1"
      enabled: true
  headers: []
  body:
    type: none
`, srv.URL+"/q?a=1"))
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 去重")
	pump(t, driver)

	model.saveRequest()
	pump(t, driver)
	click(t, driver, "发送")
	waitFor(t, driver, "200")

	if len(queries) != 1 {
		t.Fatalf("应只发 1 次请求，实际 %d 次：%v", len(queries), queries)
	}
	if got := queries[0]; got != "a=1" {
		t.Fatalf("发出去的 query = %q，期望 a=1（同名参数只发一次）", got)
	}
}

// TestURLQueryPercentEncodingRoundTrip 地址里已百分号编码的 query 值，载入后要还原成原文，
// 编码只由出站那一侧（send.build 的 url.Values.Encode）做一次 —— 否则 `%` 会被二次编码成
// `%25`、`+` 被编成 `%2B`。
//
// 两条真实用户路径：① 老文件地址里带 %XX，AutoSave 默认开、静默就落盘，保存前后发出去的
// query 必须一模一样；② 临时请求把浏览器地址整段粘进地址栏后直接发送。
func TestURLQueryPercentEncodingRoundTrip(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()

	// 中文 + 空格（+）：两种最容易被二次编码的写法。
	const rawQuery = "name=%E4%B8%AD%E6%96%87&sp=a+b"
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: 编码集合\n")
	writeFile(t, filepath.Join(dir, "编码.yml"), fmt.Sprintf(`info:
  name: 编码
  type: http
  seq: 1
meta:
  uid: viva-encoded
http:
  method: GET
  url: %q
  params: []
  headers: []
  body:
    type: none
`, srv.URL+"/q?"+rawQuery))
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 编码")
	pump(t, driver)

	// ① 保存前先发一次（发送用的是文件里的地址，带 query）。
	click(t, driver, "发送")
	waitForSends(t, driver, &queries, 1)
	before := queries[0]

	// 保存（与 AutoSave 同一条 applyDraftToFile）后再发一次。
	model.saveRequest()
	pump(t, driver)
	click(t, driver, "发送")
	waitForSends(t, driver, &queries, 2)
	after := queries[1]

	if before != rawQuery {
		t.Fatalf("保存前发出去的 query = %q，期望原样 %q", before, rawQuery)
	}
	if after != before {
		t.Fatalf("保存前后发出去的 query 不一致：保存前 %q，保存后 %q（百分号被二次编码）", before, after)
	}

	// 载入即解码：参数表存原文；地址栏显示编码形式（地址栏是 `名字=值&…` 的文本格式，
	// 显示层不编码就会破坏分隔语义，所以显示一定是编码的）。
	rows := map[string]string{}
	for _, row := range model.req.params {
		rows[row.name] = row.value
	}
	if len(model.req.params) != 2 || rows["name"] != "中文" || rows["sp"] != "a b" {
		t.Fatalf("地址里的编码值应还原成原文：%v（url=%q）", rows, model.req.url)
	}
	if want := srv.URL + "/q?" + rawQuery; model.req.url != want {
		t.Fatalf("显示用的地址应是编码形式：%q，期望 %q", model.req.url, want)
	}

	// ② 临时请求：把浏览器地址整段粘进地址栏（走地址栏 Changed 的同一条路），直接发送。
	model.openScratch()
	pump(t, driver)
	model.req.url = srv.URL + "/q?" + rawQuery
	model.syncParamsFromURL()
	model.invalidator.Invalidate()
	pump(t, driver)
	file := model.scratchFile()
	if want := "http://"; !strings.HasPrefix(file.HTTP.URL, want) || strings.Contains(file.HTTP.URL, "?") {
		t.Fatalf("临时请求落盘用的地址应只留 base：%q", file.HTTP.URL)
	}
	sendScratch(t, model)
	if len(queries) != 3 {
		t.Fatalf("临时请求应发出 1 次，实际总共 %d 次：%v", len(queries), queries)
	}
	if got := queries[2]; got != rawQuery {
		t.Fatalf("临时请求发出去的 query = %q，期望 %q", got, rawQuery)
	}

	// 编码边界（地址栏与出站片段那一侧，只做一次）：原文里的 % 要变 %25、空格变 +，
	// `{{变量}}` 片段本身原样，前后文的普通字符照编（否则混写里的空格又撑破地址）；
	// 没有收口花括号的 `{{` 不算变量，按普通文本编码。
	for _, tc := range []struct{ raw, encoded string }{
		{"100%", "100%25"},
		{"中文", "%E4%B8%AD%E6%96%87"},
		{"a b", "a+b"},
		{"{{v}}", "{{v}}"},
		{"{{v}}/x", "{{v}}%2Fx"},
		{"{{v}} 中文", "{{v}}+%E4%B8%AD%E6%96%87"},
		{"a b{{v}}", "a+b{{v}}"},
		{"{{a}}{{b}}", "{{a}}{{b}}"},
		{"a{{b", "a%7B%7Bb"},
	} {
		if got := escapeQueryPart(tc.raw); got != tc.encoded {
			t.Fatalf("escapeQueryPart(%q) = %q，期望 %q", tc.raw, got, tc.encoded)
		}
		if got := unescapeQueryPart(tc.encoded); got != tc.raw {
			t.Fatalf("unescapeQueryPart(%q) = %q，期望 %q", tc.encoded, got, tc.raw)
		}
	}
	// 解不开的坏转义（裸 %）原样保留：宁可显示用户自己写的字，也不能丢行或报错。
	for _, bad := range []string{"%zz", "100%"} {
		if got := unescapeQueryPart(bad); got != bad {
			t.Fatalf("坏转义 %q 应原样保留，实际 %q", bad, got)
		}
	}

	// ② 二次往返不漂移：把保存后的文件重新加载一次，地址与参数表仍是原值。
	col2, loadErr := explorer.Load(dir)
	if loadErr != nil {
		t.Fatalf("重新 Load: %v", loadErr)
	}
	model2 := New(col2, "", nil)
	driver2 := openWindow(t, model2)
	click(t, driver2, "GET 编码")
	pump(t, driver2)
	pump(t, driver2)
	if want := srv.URL + "/q?" + rawQuery; model2.req.url != want {
		t.Fatalf("二次加载后地址漂移了：%q，期望 %q", model2.req.url, want)
	}
	rows2 := map[string]string{}
	for _, row := range model2.req.params {
		rows2[row.name] = row.value
	}
	if len(model2.req.params) != 2 || rows2["name"] != "中文" || rows2["sp"] != "a b" {
		t.Fatalf("二次加载后参数表漂移了：%v", rows2)
	}
}

// TestParamValueWithReservedCharsSurvivesRoundTrip 值里带保留字符（`&` `=` 空格 `%` `#`）
// 或「变量 + 普通字符」混写时，也不能把地址栏的 `名字=值&名字=值` 结构撑破：
//
//	① 参数表 → 地址：普通字符必须是编码形式（否则 `a&b` 会被当成两行、`#` 会截断），
//	   `{{变量}}` 片段本身保持原样；
//	② 地址 → 参数表：解析回来仍是同一个值、仍是一行；
//	③ 落盘 → 真实发送：服务端 `Query().Get("q")` 拿到展开后的值。
func TestParamValueWithReservedCharsSurvivesRoundTrip(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Query().Get("q"))
		_, _ = fmt.Fprint(w, `{"ok":true}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: 保留字符集合\n")
	writeFile(t, filepath.Join(dir, "保留字符.yml"), `info:
  name: 保留字符
  type: http
  seq: 1
meta:
  uid: viva-reserved
http:
  method: GET
  url: '{{host}}/q'
  params: []
  headers: []
  body:
    type: none
`)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", map[string]string{"host": srv.URL, "v": "x"})
	driver := openWindow(t, model)
	click(t, driver, "GET 保留字符")
	pump(t, driver)

	// sent 是真正发到服务端时期望的值：普通情形就是原值，带变量的情形是展开后的值。
	cases := []struct{ value, encoded, sent string }{
		{"a&b", "a%26b", "a&b"},
		{"a=b", "a%3Db", "a=b"},
		{"a b", "a+b", "a b"},
		{"100%", "100%25", "100%"},
		{"a#b", "a%23b", "a#b"},
		// 混写：变量片段原样，前后文的空格 / 中文照编 —— 否则地址里又出现裸空格。
		{"{{v}} 中文", "{{v}}+%E4%B8%AD%E6%96%87", "x 中文"},
		{"a b{{v}}", "a+b{{v}}", "a bx"},
	}
	for _, tc := range cases {
		model.req.params = []*kvRow{{enabled: true, name: "q", value: tc.value}}
		model.syncURLFromParams()
		if want := "{{host}}/q?q=" + tc.encoded; model.req.url != want {
			t.Fatalf("值 %q 的地址应是编码形式：%q，期望 %q", tc.value, model.req.url, want)
		}

		model.syncParamsFromURL()
		if len(model.req.params) != 1 || model.req.params[0].value != tc.value {
			t.Fatalf("值 %q 解析回来变了（%d 行）：%+v", tc.value, len(model.req.params), model.req.params)
		}

		model.saveRequest()
		pump(t, driver)
		// 落盘的参数是原文，地址只留 base。
		saved, readErr := os.ReadFile(filepath.Join(dir, "保留字符.yml"))
		if readErr != nil {
			t.Fatalf("读回文件: %v", readErr)
		}
		if strings.Contains(string(saved), "url: '{{host}}/q?") || strings.Contains(string(saved), "url: {{host}}/q?") {
			t.Fatalf("落盘的地址不该带 query：\n%s", saved)
		}
		file, loadErr := loadRequestFile(t, dir, "保留字符.yml")
		if loadErr != nil {
			t.Fatalf("读回请求文件（值 %q）: %v", tc.value, loadErr)
		}
		if len(file.HTTP.Params) != 1 || file.HTTP.Params[0].Value != tc.value {
			t.Fatalf("落盘的参数应是原文 %q：%+v", tc.value, file.HTTP.Params)
		}

		// 真发一次：服务端拿到的是展开变量后的值。
		out := send.Do(context.Background(), model.planFor(file))
		if out.Err != "" {
			t.Fatalf("值 %q 发送失败：%s", tc.value, out.Err)
		}
		if out.Status != http.StatusOK {
			t.Fatalf("值 %q 状态码 = %d", tc.value, out.Status)
		}
		if len(got) != 1 || got[0] != tc.sent {
			t.Fatalf("值 %q 发出去后服务端收到 q=%q，期望 %q", tc.value, got, tc.sent)
		}
		got = got[:0]
	}
}

// loadRequestFile 从磁盘把一条请求文件读回来（不经过界面缓存）。
func loadRequestFile(t *testing.T, dir, file string) (*collection.RequestFile, error) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		return nil, err
	}
	var request collection.RequestFile
	if err := yaml.Unmarshal(data, &request); err != nil {
		return nil, err
	}
	return &request, nil
}

// TestURLQueryWithFragment fragment 保留在地址末尾，query 拼在 '#' 之前
// （`base?a=1#section`），不能变成 `#section?a=1`。
func TestURLQueryWithFragment(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: 锚点集合\n")
	writeFile(t, filepath.Join(dir, "锚点.yml"), `info:
  name: 锚点
  type: http
  seq: 1
meta:
  uid: viva-fragment
http:
  method: GET
  url: '{{host}}/api/users#section'
  params: []
  headers: []
  body:
    type: none
`)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", map[string]string{"host": "http://example.invalid"})
	driver := openWindow(t, model)
	click(t, driver, "GET 锚点")
	pump(t, driver)
	if model.req.url != "{{host}}/api/users#section" {
		t.Fatalf("载入后地址不该被改写：%q", model.req.url)
	}

	// 加一行参数 a=1：query 要插在 fragment 前面。
	click(t, driver, "请求参数")
	pump(t, driver)
	click(t, driver, "添加参数")
	pump(t, driver)
	clickText(t, driver, "name")
	pump(t, driver)
	if err := driver.Type("a"); err != nil {
		t.Fatalf("Type name: %v", err)
	}
	pump(t, driver)
	clickText(t, driver, "value")
	pump(t, driver)
	if err := driver.Type("1"); err != nil {
		t.Fatalf("Type value: %v", err)
	}
	pump(t, driver)
	if want := "{{host}}/api/users?a=1#section"; model.req.url != want {
		t.Fatalf("query 应拼在 '#' 之前：%q，期望 %q", model.req.url, want)
	}

	// 落盘只留 base，fragment 属于地址本身，要留着。
	model.saveRequest()
	pump(t, driver)
	raw, readErr := os.ReadFile(filepath.Join(dir, "锚点.yml"))
	if readErr != nil {
		t.Fatalf("读回文件: %v", readErr)
	}
	if !strings.Contains(string(raw), "url: '{{host}}/api/users#section'") {
		t.Fatalf("落盘的地址应只留 base + fragment：\n%s", raw)
	}
	if !strings.Contains(string(raw), "name: a") {
		t.Fatalf("参数没落盘：\n%s", raw)
	}
}

// TestEnvEditorFallsBackToFirstEnvWhenNoneSelected 集合里有环境、只是当前没选中时，
// 「环境设置…」应打开第一个环境的变量表，而不是空态 + 误导性的「先新建一个环境」。
func TestEnvEditorFallsBackToFirstEnvWhenNoneSelected(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := makeCollection(t, "有环境的集合", "接口")
	if err := explorer.CreateEnv(dir, "dev"); err != nil {
		t.Fatalf("CreateEnv: %v", err)
	}
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	// 打开集合时已自动选中第一个环境：按钮显示它，而不是「环境 无环境」。
	if !shows(driver, "环境 dev") {
		t.Fatalf("有环境时按钮应显示选中的环境：%v", painted(driver))
	}
	// 回落到第一个环境是安全网：即使某条路径把当前环境清空（切集合中途、删掉当前环境后），
	// 「环境设置…」也不能进空态、更不能提示「先新建一个环境」。
	model.ui.envs, model.envName, model.ui.envPick = []string{"dev"}, "", ""
	model.openEnvEditorFor("")
	model.invalidator.Invalidate()
	pump(t, driver)
	pump(t, driver)

	if !model.ui.envOpen {
		t.Fatalf("环境管理应打开：%v", painted(driver))
	}
	if model.ui.envSel != "dev" || model.ui.envNameEdit != "dev" {
		t.Fatalf("应回落到第一个环境 dev，实际 sel=%q name=%q", model.ui.envSel, model.ui.envNameEdit)
	}
	if model.ui.envErr != "" {
		t.Fatalf("不该有错误提示：%q", model.ui.envErr)
	}
	// 保存能正常走通（不是被空名校验拦下的那条路）。
	click(t, driver, "保存")
	pump(t, driver)
	if model.ui.envErr != "" {
		t.Fatalf("保存不该失败：%q", model.ui.envErr)
	}
	if names, listErr := explorer.ListEnvs(dir); listErr != nil || len(names) != 1 || names[0] != "dev" {
		t.Fatalf("环境列表应仍是 dev：%v %v", names, listErr)
	}
}

// waitForSends 轮询重绘直到服务端收到 want 次请求。
func waitForSends(t *testing.T, driver *app.Driver, queries *[]string, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := driver.Pump(); err != nil {
			t.Fatalf("Pump: %v", err)
		}
		if len(*queries) >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等不到第 %d 次请求：%v", want, *queries)
}

// sendScratch 把当前临时请求发一次（与「发送」按钮走同一条 start → planFor 路径）。
func sendScratch(t *testing.T, model *Model) {
	t.Helper()
	file := model.scratchFile()
	out := send.Do(context.Background(), model.planFor(file))
	if out.Err != "" {
		t.Fatalf("临时请求发送失败：%s", out.Err)
	}
	if out.Status != http.StatusOK {
		t.Fatalf("临时请求状态码 = %d", out.Status)
	}
}

// focusedControl 判断某个可交互元素此刻是否拿着键盘焦点。
func focusedControl(driver *app.Driver, label string) bool {
	snapshot := driver.Snapshot()
	for _, hit := range snapshot.Hits {
		if hit.Label == label && !hit.IsLabel && hit.ID == snapshot.Focused {
			return true
		}
	}
	return false
}

// clickAtEndOf 在控件右端附近点一下：文本框按点击位置放光标，
// 点在最右就把光标放到末尾，等同于用户「点到行尾再接着输入」。
func clickAtEndOf(t *testing.T, driver *app.Driver, label string) {
	t.Helper()
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label != label || hit.IsLabel {
			continue
		}
		b := hit.Bounds
		if err := driver.Click(b.X+b.Width-6, b.Y+b.Height/2); err != nil {
			t.Fatalf("点击 %q 行尾: %v", label, err)
		}
		return
	}
	t.Fatalf("没有名为 %q 的可点控件：%v", label, painted(driver))
}

// TestLoadedURLQueryMergesIntoParams 打开请求时，地址里带的 query 立刻进参数表，
// 界面上的地址按参数表重建 —— 一进来就一致，保存后也不会重复发送。
func TestLoadedURLQueryMergesIntoParams(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "opencollection.yml"), "opencollection: 1.0.0\ninfo:\n  name: 老文件\n")
	// 老写法：地址里带 query，参数表里也写着同名参数 —— 正是重复发送的来源。
	writeFile(t, filepath.Join(dir, "老写法.yml"), `info:
  name: 老写法
  type: http
  seq: 1
meta:
  uid: viva-old
http:
  method: GET
  url: 'http://example.invalid/a?x=1'
  params:
    - name: x
      value: "1"
      enabled: true
      description: 老参数
  headers: []
  body:
    type: none
`)
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "GET 老写法")
	pump(t, driver)
	pump(t, driver)

	if model.req.url != "http://example.invalid/a?x=1" {
		t.Fatalf("界面上的地址应是 base + 参数表渲染：%q", model.req.url)
	}
	if len(model.req.params) != 1 {
		t.Fatalf("同名同值的参数不该重复补行：%+v", model.req.params)
	}
	if model.req.params[0].desc != "老参数" {
		t.Fatalf("补行应保留原 Description：%+v", model.req.params[0])
	}
	if model.req.dirty {
		t.Fatal("打开请求不该被标脏")
	}
	model.saveRequest()
	raw, readErr := os.ReadFile(filepath.Join(dir, "老写法.yml"))
	if readErr != nil {
		t.Fatalf("读回文件: %v", readErr)
	}
	if !strings.Contains(string(raw), "url: http://example.invalid/a\n") {
		t.Fatalf("保存后地址只留 base：\n%s", raw)
	}

	// 地址里编码、参数表里已解码的老文件：解码后同名同值也要认出来，不能再补一行。
	writeFile(t, filepath.Join(dir, "编码老写法.yml"), `info:
  name: 编码老写法
  type: http
  seq: 2
meta:
  uid: viva-old-encoded
http:
  method: GET
  url: 'http://example.invalid/b?name=%E4%B8%AD%E6%96%87'
  params:
    - name: name
      value: 中文
      enabled: true
  headers: []
  body:
    type: none
`)
	if !model.reloadCollection() {
		t.Fatal("重扫集合失败")
	}
	pump(t, driver)
	click(t, driver, "GET 编码老写法")
	pump(t, driver)
	pump(t, driver)
	if len(model.req.params) != 1 {
		t.Fatalf("编码 url + 已解码 params 是同一条，不该重复补行：%+v", model.req.params)
	}
	if model.req.params[0].value != "中文" {
		t.Fatalf("参数值应是原文：%+v", model.req.params[0])
	}
}

// TestExistingCollectionAutoSelectsFirstEnv 集合有环境、偏好里却没记住时，打开就该选中第一个：
// 否则按钮显示「环境 无环境」，{{host}} 也解析不出来，可环境管理里明明能看到环境。
func TestExistingCollectionAutoSelectsFirstEnv(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := makeCollection(t, "有环境的新机器", "接口")
	if err := explorer.CreateEnv(dir, "dev"); err != nil {
		t.Fatalf("CreateEnv: %v", err)
	}
	col, err := explorer.Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	if model.envName != "dev" || model.ui.envPick != "dev" {
		t.Fatalf("有环境时应自动选中第一个：envName=%q envPick=%q", model.envName, model.ui.envPick)
	}
	driver := openWindow(t, model)
	if !shows(driver, "环境 dev") {
		t.Fatalf("按钮应显示选中的环境：%v", painted(driver))
	}
}
