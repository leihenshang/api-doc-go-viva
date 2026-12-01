package view

import (
	"testing"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
)

// settingsTipCase 描述一条「行标题 + ⓘ 说明」的对应关系。
// tip 写死字面量而不是复用被测常量：文案或位置写错时用例也必须失败。
type settingsTipCase struct {
	title  string
	tip    string
	maxGap float32 // ⓘ 左缘与标题右缘允许的最大间距（「权限选项」一行挂两个 ⓘ）
}

// titleRect 找行标题文字的矩形。同名文字可能同时是开关的可访问名，
// 取最靠左的那个（标签列在控件列之前）。
func titleRect(driver *app.Driver, title string) (gfx.Rect, bool) {
	var best gfx.Rect
	found := false
	for _, label := range driver.Snapshot().Labels {
		if label.Value != title {
			continue
		}
		if !found || label.Bounds.X < best.X {
			best = label.Bounds
			found = true
		}
	}
	return best, found
}

// hintIconRect 找 ⓘ 的命中区。hintTip 把提示文案直接作为 Hit 的标签，
// 与现有 MCP「可写」说明用例的断言方式一致（不与 vartip_test.go 的 tipRect 混淆）。
func hintIconRect(driver *app.Driver, tip string) (gfx.Rect, bool) {
	for _, hit := range driver.Snapshot().Hits {
		if hit.Label == tip && !hit.IsLabel {
			return hit.Bounds, true
		}
	}
	return gfx.Rect{}, false
}

// assertTipsFollowTitle 断言每个 ⓘ 与标题在同一行、且紧贴标题右侧。
//
// 验证边界：app.Driver 的 Snapshot 给出真实 Label.Bounds / Hit.Bounds，
// 所以这里用的是真实坐标，不是占位断言 —— 旧实现把 ⓘ 推到控件行尾，
// 与标题右缘相隔数百像素，会被 maxGap 挡下。但无头坐标不证明悬停气泡
// 真的弹出，也不覆盖真实 GPU 渲染与高 DPI；那部分留给真窗口验证。
func assertTipsFollowTitle(t *testing.T, driver *app.Driver, cases []settingsTipCase) {
	t.Helper()
	for _, tc := range cases {
		title, ok := titleRect(driver, tc.title)
		if !ok || title.Width == 0 {
			t.Errorf("找不到行标题 %q：%v", tc.title, painted(driver))
			continue
		}
		icon, ok := hintIconRect(driver, tc.tip)
		if !ok || icon.Width == 0 {
			t.Errorf("找不到 %q 的 ⓘ：%v", tc.title, painted(driver))
			continue
		}
		// 同一行：ⓘ 与标题的垂直中心应当对齐（行用 Items(ui.Center)）。
		titleCY, iconCY := title.Y+title.Height/2, icon.Y+icon.Height/2
		if d := titleCY - iconCY; d < -12 || d > 12 {
			t.Errorf("%q 的 ⓘ 不在标题同一行：标题中心 %.1f，图标中心 %.1f",
				tc.title, titleCY, iconCY)
		}
		// 紧跟标题右侧：间距很小；行尾实现会拉开两三百像素。
		gap := icon.X - (title.X + title.Width)
		if gap < -4 || gap > tc.maxGap {
			t.Errorf("%q 的 ⓘ 没跟在标题后：间距 %.1f（允许 ≤ %.1f），标题右缘 %.1f 图标左缘 %.1f：%v",
				tc.title, gap, tc.maxGap, title.X+title.Width, icon.X, painted(driver))
		}
	}
}

// TestAppearanceTipsFollowRowTitle 设置 → 外观：7 个 ⓘ 都在行标题后，不再落在控件行尾。
func TestAppearanceTipsFollowRowTitle(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "设置")
	pump(t, driver)

	assertTipsFollowTitle(t, driver, []settingsTipCase{
		{"主题", "切换后立即生效，并写入本地偏好；Markdown 预览的配色一起切换。", 14},
		{"界面缩放", "按比例放大或缩小整个界面：文字、控件、行高、侧栏与弹窗一起变，立即生效并写入偏好。", 14},
		{"请求 / 响应分栏", "「左右」适合宽屏对照；拖动中间的分隔条可调整大小，切换后立即生效。", 14},
		{"文档打开", "默认只显示预览（全宽）；选「编辑」就是左边写 Markdown、右边看效果。文档页右上角的按钮可以随时临时切换。", 14},
		{"自动保存", "开着：最后一次编辑停这么久就写回集合（与 Ctrl+S 等价）。关掉：改动只存成草稿，重开还能捡回来，但集合文件不动。", 14},
		{"启动窗口", "开着：下次启动直接铺满整个工作区（最大化，标题栏与窗口按钮都还在，不是无边框全屏）；关掉：按上次的浮动尺寸打开。", 14},
		{"关闭窗口", "开着时点关闭只把窗口收到托盘，进程继续跑；托盘不可用的桌面会自动退回「关窗即退出」。", 14},
	})
}

// TestNetworkTipsFollowRowTitle 设置 → 网络与安全：7 个 ⓘ 都在行标题后。
func TestNetworkTipsFollowRowTitle(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)
	click(t, driver, "设置")
	pump(t, driver)
	click(t, driver, "设置分区 网络与安全")
	pump(t, driver)

	assertTipsFollowTitle(t, driver, []settingsTipCase{
		{"默认超时（秒）", "请求文件里的 settings.timeout 显式设置时优先于这里。", 14},
		{"跟随重定向", "请求文件里的 settings.followRedirects 显式设置时优先于这里。", 14},
		{"忽略证书校验", "只用于自签 / 内网证书调试；请求文件里的 settings.insecureSsl 显式设置时优先于这里。", 14},
		{"加密敏感值", "敏感值（环境里的 secret 变量）落盘时用 AES-256-GCM 加密，密钥在配置目录（0600），与集合分开：集合进 git 也只留密文。关掉后新保存的值变回明文，已有的密文仍可读。", 14},
		{"保存 Cookie", "开着时响应的 Cookie 会存本机，下次发同一域名的请求自动带上；不写进集合。", 14},
		{"代理地址", "留空即直连；支持 http / https / socks5。", 14},
		{"客户端私钥", "证书与私钥都填才启用双向 TLS。", 14},
	})
}

// TestMCPTipsFollowRowLabel MCP 面板：4 个 ⓘ 都跟在 mcpRowLabel 文字之后。
// 「权限选项」一行挂两个 ⓘ，第二个的间距多出一个图标 + 一个 gap。
func TestMCPTipsFollowRowLabel(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	col, err := explorer.Load(writeCollection(t, "http://example.invalid"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	model := New(col, "", nil)
	driver := openWindow(t, model)

	model.OpenMCPSettings()
	pump(t, driver)

	assertTipsFollowTitle(t, driver, []settingsTipCase{
		{"监听地址", "地址留空或只写端口时按回环 127.0.0.1 监听。", 14},
		{"浏览器来源", "浏览器里的 MCP 客户端发请求会带 Origin 头：这里列出允许的来源（逗号分隔），留空则一律拒绝。命令行客户端不带 Origin，不受影响。", 14},
		{"权限选项", "只读：不暴露请求与写磁盘的工具", 14},
		{"权限选项", "勾选后写工具直接落盘，不再弹确认", 34},
	})
}
