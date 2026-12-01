package view

// UILint 把 doc/规范/UI规范.md 里「能机械判定」的三条底线变成门禁：
//
//  1. Modal 里有条数不可控的循环，却没有滚动区 → 内容会撑破弹窗
//  2. 滚动区外面套了手写 Height(px(N)) → 高度算错就把按钮压住（mockDialog 踩过）
//  3. 显示用户路径/名称的 Text 没有 Ellipsis → 横向撑破同行
//
// 这里用 go/parser 而不是字符串扫描：链式调用的顺序、循环嵌套的范围，
// 只有 AST 能准确回答。规则之外的东西（配色、间距）不在这里管。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// uiViolation 是一条 lint 违规：位置 + 说明。
type uiViolation struct {
	Pos  token.Position
	Rule string
	Func string // 所在函数名：基线按这个配对，改代码行号漂移不会失效
	Msg  string
}

// Key 是基线文件里的一行：文件 + 规则 + 函数。
func (v uiViolation) Key() string {
	return filepath.Base(v.Pos.Filename) + " " + v.Rule + " " + v.Func
}

// uiLintAllowMarker 是白名单标记，写在函数声明上一行注释里。
const uiLintAllowMarker = "uilint:allow"

// scanUIRules 扫一个目录下所有非测试 Go 文件，返回违规列表。
func scanUIRules(t *testing.T, dir string) []uiViolation {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录 %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	var out []uiViolation
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(dir, name)
		file, parseErr := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if parseErr != nil {
			t.Fatalf("解析 %s: %v", path, parseErr)
		}
		out = append(out, lintFile(fset, file)...)
	}
	return out
}

// lintFile 检查一个文件的 Modal 结构与文字省略。
func lintFile(fset *token.FileSet, file *ast.File) []uiViolation {
	var out []uiViolation
	funcAt := map[int]string{} // 行号 → 所在函数名，供基线配对
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start := fset.Position(fn.Pos()).Line
		end := fset.Position(fn.End()).Line
		for line := start; line <= end; line++ {
			funcAt[line] = fn.Name.Name
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if isUISelector(call, "Modal") {
			for _, v := range lintModal(fset, file, call) {
				v.Func = funcAt[v.Pos.Line]
				out = append(out, v)
			}
			return true
		}
		// 文字检查必须从「最外层链」看：ui.Text(c, x).FontSize(..).Ellipsis() 的
		// Ellipsis 在外层，不在 ui.Text 的参数里。处理完这个链就不要再往里走，
		// 否则每个内层调用都会被当成一次独立的 Text 再报一遍。
		names, base := chainOf(call)
		if base != nil && isUISelector(base, "Text") {
			for _, v := range lintText(fset, call, base, names) {
				v.Func = funcAt[v.Pos.Line]
				out = append(out, v)
			}
			return false
		}
		return true
	})
	return out
}

// chainOf 把 a.B(x).C(y).D() 拆成链上的方法名与最内层的调用（base）。
func chainOf(call *ast.CallExpr) ([]string, *ast.CallExpr) {
	var names []string
	cur := call
	for {
		sel, ok := cur.Fun.(*ast.SelectorExpr)
		if !ok {
			return names, nil
		}
		if _, isIdent := sel.X.(*ast.Ident); isIdent {
			return names, cur // 到了 ui.Text 这一层
		}
		names = append(names, sel.Sel.Name)
		inner, ok := sel.X.(*ast.CallExpr)
		if !ok {
			return names, nil
		}
		cur = inner
	}
}

// lintModal 检查一个 ui.Modal 调用的 body：
// 有循环却没有滚动区 → 违规；有滚动区却套着手写高度 → 违规。
func lintModal(fset *token.FileSet, file *ast.File, call *ast.CallExpr) []uiViolation {
	if len(call.Args) < 6 {
		return nil // 结构不对（ui.Modal 现在是 c/open/title/spec/body/footer 六参），交给编译报错
	}
	body, ok := call.Args[4].(*ast.FuncLit)
	if !ok {
		return nil
	}
	if allowShortModal(fset, file, fset.Position(call.Pos()).Line) {
		return nil
	}
	pos := fset.Position(call.Pos())
	var hasScroll, hasLoop, hasFixedHeight bool
	var loopPos token.Position
	ast.Inspect(body.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			hasLoop = true
			if loopPos.Line == 0 {
				loopPos = fset.Position(node.Pos())
			}
		case *ast.CallExpr:
			if isUISelector(n, "Scroll") {
				hasScroll = true
				return true
			}
			// .Height(px(N)) 写在滚动区外面：滚动区高度被手算，算小了就把 footer 压住
			if sel, isSel := n.Fun.(*ast.SelectorExpr); isSel && sel.Sel.Name == "Height" {
				hasFixedHeight = true
			}
		}
		return true
	})
	var out []uiViolation
	if hasLoop && !hasScroll {
		out = append(out, uiViolation{
			Pos:  loopPos,
			Rule: "modal-scroll",
			Msg: "Modal 内容里有循环列表，但没有 ui.Scroll(...).Scrollbars()：条数一多会撑破弹窗。" +
				"照 doc/规范/UI规范.md 1.2 套滚动区；确实只有固定几行就加 // uilint:allow 并写原因",
		})
	}
	if hasScroll && hasFixedHeight {
		out = append(out, uiViolation{
			Pos:  pos,
			Rule: "modal-height",
			Msg: "Modal 里用了手写 Height(px(N))：高度算不准时滚动区会算到 footer 底下，" +
				"内容压住底部按钮（doc/规范/UI规范.md 1.3）。改用 Grow(1) / Fill()",
		})
	}
	return out
}

// lintText 检查显示用户数据的 Text 有没有省略号。
// 只认「路径/地址」性质的字段访问（x.Dir / x.File / x.Path / x.URL / x.Message / x.Err）：
// 固定文案与数字不在此列 —— 误报太多的话这条规则就没人看了。
func lintText(fset *token.FileSet, outer, base *ast.CallExpr, chain []string) []uiViolation {
	for _, name := range chain {
		if name == "Ellipsis" || name == "LabelFor" || name == "Tooltip" {
			return nil // 有省略号也有看全文的入口，合规
		}
	}
	if len(base.Args) < 2 {
		return nil
	}
	sel, ok := base.Args[1].(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	switch sel.Sel.Name {
	case "Dir", "Path", "URL", "File", "Message", "Err":
	default:
		return nil
	}
	return []uiViolation{{
		Pos:  fset.Position(outer.Pos()),
		Rule: "text-ellipsis",
		Msg: "Text 显示的是 " + sel.Sel.Name + "（用户数据），链上既没有 Ellipsis 也没有 Tooltip/LabelFor：" +
			"长值会撑破同行（doc/规范/UI规范.md 2.2）",
	}}
}

// isUISelector 判断调用是不是 ui.Xxx(...)。
func isUISelector(call *ast.CallExpr, name string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "ui"
}

// allowShortModal 看 Modal 所在函数的声明上一行有没有白名单标记。
func allowShortModal(fset *token.FileSet, file *ast.File, line int) bool {
	for _, comment := range file.Comments {
		for _, c := range comment.List {
			if !strings.Contains(c.Text, uiLintAllowMarker) {
				continue
			}
			// 标记贴在函数声明前一行（允许中间隔空行）
			cLine := fset.Position(c.Pos()).Line
			if cLine < line && line-cLine <= 5 {
				return true
			}
		}
	}
	return false
}

// uilintBaselinePath 是存量违规清单：修掉一条删一行，新代码不得新增。
const uilintBaselinePath = "uilint_baseline.txt"

// loadUILintBaseline 读基线；文件不存在时按空基线（首次落地时用 -update 生成）。
func loadUILintBaseline(t *testing.T) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(uilintBaselinePath)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]bool{}
		}
		t.Fatalf("读基线: %v", err)
	}
	out := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out[line] = true
	}
	return out
}

// TestUIRules 是 UI 规范的门禁。规则说明见 doc/规范/UI规范.md。
//
// 存量的违规登记在 uilint_baseline.txt 里（只提示、不失败）；**基线之外的新增违规直接失败** ——
// 这样规则一落地就有约束力，又不必先花一周把老界面全改一遍。
// 修掉一处就从基线里删掉对应行（删完这行就变成硬约束）。
func TestUIRules(t *testing.T) {
	violations := scanUIRules(t, ".")
	// UILINT_UPDATE=1 go test ./internal/view -run TestUIRules 重新生成基线。
	// 只在「确认这批存量要暂时放行」时用；正常开发不要跑它。
	if os.Getenv("UILINT_UPDATE") == "1" {
		var b strings.Builder
		b.WriteString("# 存量 UI 规范违规（基线棘轮）：修掉一条删一行，新代码不得新增。\n")
		b.WriteString("# 格式：文件名 规则 函数名 —— 按函数名配对，改代码导致行号漂移不会失效。\n")
		b.WriteString("# 规则说明见 doc/规范/UI规范.md；重新生成：UILINT_UPDATE=1 go test ./internal/view -run TestUIRules\n")
		for _, v := range violations {
			b.WriteString(v.Key() + "\n")
		}
		if err := os.WriteFile(uilintBaselinePath, []byte(b.String()), 0o644); err != nil {
			t.Fatalf("写基线: %v", err)
		}
		t.Logf("基线已更新：%d 条", len(violations))
		return
	}
	baseline := loadUILintBaseline(t)
	var fresh, known []uiViolation
	for _, v := range violations {
		v.Pos.Filename = filepath.Base(v.Pos.Filename)
		if baseline[v.Key()] {
			known = append(known, v)
			continue
		}
		fresh = append(fresh, v)
	}
	if len(known) > 0 {
		t.Logf("基线内的存量违规 %d 处（不阻塞；修掉后从 %s 删行）", len(known), uilintBaselinePath)
		for _, v := range known {
			t.Logf("  [存量] %s [%s] %s", v.Pos, v.Rule, v.Func)
		}
	}
	if len(fresh) == 0 {
		return
	}
	var lines []string
	for _, v := range fresh {
		lines = append(lines, v.Pos.String()+" ["+v.Rule+"] "+v.Msg)
	}
	t.Fatalf("UI 规范检查未通过：新增 %d 处违规（基线内 %d 处已放行）\n%s\n\n规范见 doc/规范/UI规范.md；"+
		"确属固定几行的弹窗，在函数上一行加 // uilint:allow 并写原因",
		len(fresh), len(known), strings.Join(lines, "\n"))
}
