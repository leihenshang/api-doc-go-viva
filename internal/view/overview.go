package view

import (
	"github.com/leihenshang/api-doc-go-viva/internal/syncengine"
	"strconv"
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/card"
)

// overviewPage 是固定「集合」页：四个数字卡 + 常用动作，尺寸对齐参考图。
func (m *Model) overviewPage(c ui.C) {
	theme := c.Theme()
	// 整页套滚动区：字段字典这类区块加进来后内容会超过一屏。
	ui.Scroll(c).Grow(1).FillHeight().FillWidth().MinWidth(0).Scrollbars().Children(func() {
		ui.Column(c).FillWidth().PadY(px(24)).PadLeft(px(24)).PadRight(px(24 + scrollbarGutter)).Gap(px(16)).Children(func() {
			// 长集合名要截断：不截会顶出内容区。截断后挂悬停提示看全名 ——
			// Tooltip 要求元素有 identity（ui.Text 本身没有），所以先给它一个 Hit。
			// 超长集合名目前会超出内容区（Ellipsis / MaxLines / FillWidth 都不生效，
			// 见 doc/集合详情测试.md 的观察项），先维持原样，不加 Hit / Tooltip 免得抢点击。
			ui.Text(c, m.col.Name).FontSize(fs(24)).Bold()
			ui.Row(c).FillWidth().Gap(px(12)).Children(func() {
				m.statCard(c, "目录", m.col.Dir)
				requests, docs := m.overviewCounts()
				requestValue := strconv.Itoa(requests)
				if docs > 0 {
					// 卡片写「请求」就得只数请求（HTTP + gRPC），文档另算一行说明，
					// 否则 5 个请求 + 4 篇文档 会显示成「请求 9」，看的人以为有 9 个接口。
					requestValue += " · 文档 " + strconv.Itoa(docs)
				}
				m.statCard(c, "请求", requestValue)
				m.statCard(c, "变量环境", strconv.Itoa(len(m.ui.envs)))
				m.statCard(c, "存储格式", "纯文本 YAML")
			})
			// 动作行：主操作「新建请求」固定，其余是「图标 + 文字」按钮，放不下的收进「⋯」。
			// 没有用 ui/overflowlist —— 它把每个按钮硬编码成 IconOnly，而这一页要的是图标带文字。
			ui.Row(c).FillWidth().Gap(px(8)).Children(func() {
				if ui.Button(c, "新建请求").Icon(IconPlus).Weight(gfx.WeightRegular).Clicked() {
					m.openNewRequest()
				}
				m.overviewActions(c)
			})
			ui.Row(c).FillWidth().Gap(px(8)).Children(func() {
				for _, hint := range overviewHints {
					ui.Text(c, hint).FontSize(fs(10)).Mono().Muted().
						PadX(8).PadY(px(4)).Radius(theme.Metrics.RadiusControl).
						Background(theme.Muted)
				}
			})
			ui.Text(c, "提示：左侧树里点请求会在标签中打开；未保存的临时请求可用标签栏右侧「+」新建。").
				FontSize(11).Muted().Color(theme.MutedForeground)
			m.overviewFieldMappings(c)
			m.overviewSync(c)
			ui.Spacer(c)
		})
	})
}

// overviewCounts 把集合条目分成「请求」与「文档」两类：
// HTTP 与 gRPC 都算请求，KindDoc 算文档。
func (m *Model) overviewCounts() (requests, docs int) {
	if m.col == nil {
		return 0, 0
	}
	for _, entry := range m.col.Entries {
		if entry.Kind == explorer.KindDoc {
			docs++
			continue
		}
		requests++
	}
	return requests, docs
}

// overviewAction 是概览页的一个次要动作：图标 + 文字，附带执行函数。
type overviewAction struct {
	label string
	icon  gfx.Icon
	run   func(m *Model, c ui.C)
}

// overviewActions 是「新建请求」右侧的次要动作，顺序就是显示顺序。
var overviewActions = []overviewAction{
	{"新建文档", IconFilePlus, func(m *Model, c ui.C) { c.After(m.createDoc) }},
	{"打开集合", IconFolderOpen, func(m *Model, c ui.C) { c.After(m.chooseCollection) }},
	{"公共参数", IconSliders, func(m *Model, c ui.C) { c.After(m.openDefaults) }},
	{"设置", IconGear, func(m *Model, c ui.C) { m.openSettings() }},
	{"导出 Markdown", IconImport, func(m *Model, c ui.C) { c.After(func() { m.openExport("md") }) }},
	{"导出 HTML", IconGlobe, func(m *Model, c ui.C) { c.After(func() { m.openExport("html") }) }},
	// 放末尾：行内放不下会被收进「⋯ 更多动作」，不会把前面的按钮挤出边界。
	{"运行集合", IconSend, func(m *Model, c ui.C) { c.After(m.openRunner) }},
	{"导出集合包", IconImport, func(m *Model, c ui.C) { c.After(func() { m.exportCollection("bundle") }) }},
	{"导出 OpenAPI", IconGlobe, func(m *Model, c ui.C) { c.After(func() { m.exportCollection("openapi") }) }},
}

// overviewVisibleCount 返回行内放得下几个次要动作（放不下时给「⋯」留位置）。
// 抽成纯函数是为了能单测：宽度估算依赖 canvas，显示数量不该依赖渲染。
func overviewVisibleCount(avail, gap float32, measure func(overviewAction) float32) int {
	n := len(overviewActions)
	if avail <= 0 || n == 0 {
		return 0
	}
	total := func(count int) float32 {
		var w float32
		for i := 0; i < count; i++ {
			w += measure(overviewActions[i])
		}
		if count > 1 {
			w += gap * float32(count-1)
		}
		return w
	}
	moreWidth := measure(overviewAction{label: "更多"}) + gap
	for k := n; k >= 1; k-- {
		need := total(k)
		if k < n {
			need += moreWidth
		}
		if need <= avail {
			return k
		}
	}
	return 0
}

// overviewActions 画次要动作：按当前宽度决定行内放几个，其余进「⋯」菜单。
// 宽度用 canvas 量文字 + 图标 + 内边距估算，不用 overflowlist 的「每个都当方形图标」假设。
func (m *Model) overviewActions(c ui.C) {
	canvas := c.Canvas()
	if canvas == nil || len(overviewActions) == 0 {
		return
	}
	measure := func(action overviewAction) float32 {
		// Button 的实际宽度：水平内边距 + 图标 + 图标与文字的间距 + 文字宽。
		// 这几个常量比看起来的要大一点 —— 估小了会让动作行越过内容区右边界
		// （TestMCPContentKeepsClearOfScrollbar 就是量这个的）。
		return 36 + 16 + 8 + canvas.TextWidth(action.label, fs(13))
	}
	gap := px(8)
	// 可用宽度直接算出来：概览页两边的 Pad(24) +「新建请求」占的那一段。
	// 不用 c.AtLeast —— 它读的是上一帧布局，静态页面不重绘时会一直停在初始的「放不下」。
	// 末尾再减 4：measure 是按「图标 36 + 内距 16 + 间隔 8 + 文本宽」估的，
	// 与真实绘制有 1~2px 误差，不扣这点余量时最后一颗按钮会压到右边界外。
	avail := m.paneWidth(c) - 2*px(24) - measure(overviewAction{label: "新建请求"}) - gap - px(4)
	shown := overviewVisibleCount(avail, gap, measure)
	for i := 0; i < shown; i++ {
		action := overviewActions[i]
		if ui.Button(c, action.label).Icon(action.icon).Secondary().Weight(gfx.WeightRegular).
			Tooltip(action.label).Clicked() {
			action.run(m, c)
		}
	}
	if shown >= len(overviewActions) {
		return
	}
	// 溢出菜单：剩下的一律列进「⋯」，名字完整可读。
	more := ui.Button(c, "更多动作").Icon(IconEllipsis).Secondary().Ghost().IconOnly().Tooltip("更多动作")
	if more.Clicked() {
		c.After(func() { m.overviewMoreOpen = !m.overviewMoreOpen })
	}
	if !m.overviewMoreOpen {
		return
	}
	ui.Menu(c, more, &m.overviewMoreOpen, func(menu *ui.MenuItems) {
		for i := shown; i < len(overviewActions); i++ {
			action := overviewActions[i]
			if menu.Item(action.label).Icon(action.icon).Clicked() {
				action.run(m, c)
			}
		}
	})
}

// overviewHints 是概览页的快捷键提示（包级切片，避免每帧分配）。
var overviewHints = []string{"Ctrl+K 命令面板", "Ctrl+S 保存", "Ctrl+Enter 发送"}

// statCard 是一张数字卡：标签作卡片标题、值作正文。
//
// v0.6.9 起用页面级的 `ui/card`（原来是 components.Card 的 canvas 钩子 + 手写内边距）：
// Small 是紧凑尺寸，卡片的底色、圆角、内边距与阴影都跟主题走，不用再自己对一遍。
func (m *Model) statCard(c ui.C, label, value string) {
	card.View(c, card.Spec{Title: label, Size: card.Small}, func() {
		ui.Text(c, value).FontSize(fs(13)).Ellipsis().MaxLines(1)
	}).Width(0).Grow(1)
}

// fmRow 是字段字典编辑弹窗里的一行（输入框绑在它上面）。
type fmRow struct {
	uid, field, typ, desc string
}

// overviewFieldMappings 是详情页里的字段字典区块：只读列表 + 入口。
// 长列表（几十条字段）在这块里最多显示前 6 条，完整编辑走「管理…」弹窗。
func (m *Model) overviewFieldMappings(c ui.C) {
	items, err := explorer.ListFieldMappings(m.col.Dir)
	ui.Row(c).FillWidth().Items(ui.Center).Gap(px(8)).Children(func() {
		ui.Text(c, "字段字典").FontSize(fs(13)).Bold()
		ui.Text(c, strconv.Itoa(len(items))+" 条").FontSize(fs(11)).Muted()
		ui.Spacer(c)
		if ui.Button(c, "管理…").Outline().Small().Clicked() {
			c.After(m.openFieldMappings)
		}
	})
	if err != nil {
		ui.Text(c, "读取失败："+err.Error()).FontSize(fs(11)).Color(c.Theme().Danger).Ellipsis()
		return
	}
	if len(items) == 0 {
		ui.Text(c, "还没有字段。字段字典用来给接口的返回参数写「字段路径 → 类型 + 说明」。").
			FontSize(fs(11)).Muted()
		return
	}
	shown := 0
	for _, item := range items {
		if shown >= 6 {
			ui.Text(c, "还有 "+strconv.Itoa(len(items)-shown)+" 条，点「管理…」查看全部").
				FontSize(fs(10)).Muted()
			break
		}
		shown++
		ui.Row(c).FillWidth().Gap(px(10)).Items(ui.Center).Children(func() {
			ui.Text(c, item.Field).FontSize(fs(11)).Mono().Grow(2).MinWidth(0).Ellipsis()
			ui.Text(c, item.Type).FontSize(fs(10)).Mono().Muted().Width(px(90)).Ellipsis()
			ui.Text(c, item.Description).FontSize(fs(10)).Muted().Grow(3).MinWidth(0).Ellipsis()
		})
	}
}

// openFieldMappings 打开编辑弹窗：把现有条目抄进可编辑的行。
func (m *Model) openFieldMappings() {
	items, err := explorer.ListFieldMappings(m.col.Dir)
	m.ui.fmNote = ""
	if err != nil {
		m.ui.fmNote = "读取失败：" + err.Error()
	}
	m.ui.fmRows = make([]fmRow, 0, len(items)+1)
	for _, item := range items {
		m.ui.fmRows = append(m.ui.fmRows, fmRow{uid: item.UID, field: item.Field, typ: item.Type, desc: item.Description})
	}
	m.ui.fmOpen = true
	m.invalidator.Invalidate()
}

// saveFieldMappings 把弹窗里的行写回 field_mappings.yml（空行自动丢掉）。
func (m *Model) saveFieldMappings() {
	items := make([]explorer.FieldMapping, 0, len(m.ui.fmRows))
	for _, row := range m.ui.fmRows {
		field := strings.TrimSpace(row.field)
		if field == "" {
			continue
		}
		uid := row.uid
		if uid == "" {
			uid = syncengine.NewUID()
		}
		items = append(items, explorer.FieldMapping{
			UID: uid, Field: field,
			Type: strings.TrimSpace(row.typ), Description: strings.TrimSpace(row.desc),
		})
	}
	if err := explorer.SaveFieldMappings(m.col.Dir, items); err != nil {
		m.ui.fmNote = "保存失败：" + err.Error()
		m.invalidator.Invalidate()
		return
	}
	m.ui.fmOpen = false
	m.ui.fmNote = ""
	m.syncIndexReload()
	m.invalidator.Invalidate()
}

// syncIndexReload 让同步索引跟着重扫（字段字典变了要能被推出去）。
func (m *Model) syncIndexReload() {
	dir := m.syncDir()
	if dir == "" {
		return
	}
	coll, err := syncengine.OpenCollection(dir)
	if err != nil {
		return
	}
	_ = coll.Close()
}

// fieldMappingsDialog 是字段字典的编辑弹窗。
func (m *Model) fieldMappingsDialog(c ui.C) {
	ui.Modal(c, &m.ui.fmOpen, "字段字典", ui.ModalSpec{Width: px(820), Height: px(560)}, func() {
		ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadRight(px(scrollbarGutter)).Gap(px(6)).Children(func() {
				ui.Text(c, "字段路径 → 类型 + 说明。用于生成接口的返回参数说明，随集合进版本库。").
					FontSize(fs(11)).Muted()
				ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).Children(func() {
					ui.Text(c, "字段路径").FontSize(fs(10)).Muted().Grow(2).MinWidth(0)
					ui.Text(c, "类型").FontSize(fs(10)).Muted().Width(px(120))
					ui.Text(c, "说明").FontSize(fs(10)).Muted().Grow(3).MinWidth(0)
					ui.Text(c, "").Width(px(28))
				})
				for index := range m.ui.fmRows {
					row := &m.ui.fmRows[index]
					remove := false
					ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).Children(func() {
						ui.TextField(c, &row.field, "字段路径", "data.list[].id").Grow(2).MinWidth(0)
						ui.TextField(c, &row.typ, "类型", "string").Width(px(120))
						ui.TextField(c, &row.desc, "说明", "主键").Grow(3).MinWidth(0)
						if ui.Button(c, "删").Ghost().XSmall().Tooltip("删除这一行").Clicked() {
							remove = true
						}
					})
					if remove {
						c.After(func() { m.removeFieldMappingRow(index) })
					}
				}
				if ui.Button(c, "添加一行").Icon(IconPlus).Outline().Small().Clicked() {
					c.After(func() {
						m.ui.fmRows = append(m.ui.fmRows, fmRow{})
						m.invalidator.Invalidate()
					})
				}
				if m.ui.fmNote != "" {
					ui.Text(c, m.ui.fmNote).FontSize(fs(11)).Color(c.Theme().Danger).Ellipsis()
				}
			})
		})
	}, func() {
		ui.Row(c).FillWidth().Gap(px(8)).Justify(ui.End).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				m.ui.fmOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				c.After(m.saveFieldMappings)
			}
		})
	})
}

// removeFieldMappingRow 删掉弹窗里的一行（按下标，不按下标切片外的值）。
func (m *Model) removeFieldMappingRow(index int) {
	if index < 0 || index >= len(m.ui.fmRows) {
		return
	}
	m.ui.fmRows = append(m.ui.fmRows[:index], m.ui.fmRows[index+1:]...)
	m.invalidator.Invalidate()
}

// overviewSync 是详情页里的「服务端同步」区块。
//
// 同步是**集合级**的（一个集合绑一个服务端项目），所以配置放这里而不是应用设置：
// 设置是全局的，把 per-collection 的东西放进去，切集合就会串。
func (m *Model) overviewSync(c ui.C) {
	m.loadSyncFormFor(m.col.Dir)
	bind := m.syncBindOf()
	state, stateHint := m.syncStateOf(m.col.Dir)

	ui.Row(c).FillWidth().Items(ui.Center).Gap(px(8)).Children(func() {
		ui.Text(c, "服务端同步").FontSize(fs(13)).Bold()
		ui.Icon(c, IconServer).Size(px(13), px(13)).Color(m.syncStatusColor(state))
		ui.Text(c, stateHint).FontSize(fs(10)).Muted().Ellipsis().MinWidth(0)
		ui.Spacer(c)
	})
	if m.syncDir() == "" {
		ui.Text(c, "没有打开的集合").FontSize(fs(11)).Muted()
		return
	}

	ui.Row(c).Width(formRowWidth).Gap(px(8)).Items(ui.Center).Children(func() {
		formLabel(c, "服务端")
		ui.TextField(c, &m.ui.syncURL, "服务端地址", "http://127.0.0.1:9090").Width(px(240))
		ui.Spacer(c)
	})
	ui.Row(c).Width(formRowWidth).Gap(px(8)).Items(ui.Center).Children(func() {
		formLabel(c, "令牌")
		ui.TextField(c, &m.ui.syncToken, "访问令牌", "粘贴令牌").Width(px(160))
		if ui.Button(c, "拉项目").Outline().Small().Clicked() {
			c.After(m.fetchSyncProjects)
		}
		ui.Spacer(c)
	})
	ui.Row(c).Width(formRowWidth).Gap(px(8)).Items(ui.Center).Children(func() {
		formLabel(c, "方式")
		if ui.Select(c, &m.ui.syncMode, []string{
			syncengine.ModeAuto, syncengine.ModeManual, syncengine.ModeMirror,
		}, nil).Width(px(110)).Changed() {
			m.ui.syncNote = ""
		}
		ui.Text(c, syncModeHint(m.ui.syncMode)).FontSize(fs(10)).Muted().Ellipsis().MinWidth(0)
		ui.Spacer(c)
	})
	ui.Row(c).Width(formRowWidth).Gap(px(8)).Items(ui.Center).Children(func() {
		formLabel(c, "口令")
		ui.TextField(c, &m.ui.syncPass, "加密口令", "secret 跨机器解密用（可空）").Width(px(240))
		ui.Spacer(c)
	})

	// 项目列表（拉到才显示）：条数不可控 → 滚动区 + 滚条留白。
	if len(m.ui.syncProjects) > 0 {
		ui.Scroll(c).FillWidth().Height(px(120)).Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadRight(px(scrollbarGutter)).Gap(px(2)).Children(func() {
				for _, project := range m.ui.syncProjects {
					item := project
					selected := m.ui.syncProjectID == item.ID
					row := ui.Row(c).FillWidth().PadX(px(8)).PadY(px(3)).Gap(px(8)).Items(ui.Center).
						Radius(c.Theme().Metrics.RadiusControl).
						Hover(ui.Look{}.Background(c.Theme().Hover)).
						Hit(ui.ID(c), "绑定项目 "+item.Title)
					if selected {
						row.Background(m.pal.active)
					}
					row.Children(func() {
						ui.Text(c, item.Title).FontSize(fs(11)).Grow(1).MinWidth(0).Ellipsis()
						ui.Text(c, "#"+strconv.FormatUint(item.ID, 10)).FontSize(fs(10)).Mono().Muted()
					})
					if row.Clicked() {
						c.After(func() { m.ui.syncProjectID = item.ID })
					}
				}
			})
		})
	}

	ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).Children(func() {
		if ui.Button(c, "保存绑定").Outline().Small().Clicked() {
			c.After(m.saveSyncBind)
		}
		if ui.Button(c, "立即同步").Icon(IconSend).Small().Clicked() {
			c.After(m.runSyncNow)
		}
		if bind.Linked && ui.Button(c, "解除关联").Ghost().Small().Clicked() {
			c.After(m.unbindSync)
		}
		ui.Spacer(c)
	})
	if m.ui.syncNote != "" {
		ui.Text(c, m.ui.syncNote).FontSize(fs(11)).Muted().Ellipsis()
	}
	if m.ui.syncReport != nil {
		m.syncReportCard(c, m.ui.syncReport)
	}
	m.overviewSyncLog(c)
}

// overviewSyncLog 显示最近的同步日志（最新的在前，最多 5 条）。
func (m *Model) overviewSyncLog(c ui.C) {
	dir := m.syncDir()
	if dir == "" {
		return
	}
	coll, err := syncengine.OpenCollection(dir)
	if err != nil {
		return
	}
	lines := coll.SyncLogTail(5)
	_ = coll.Close()
	if len(lines) == 0 {
		return
	}
	ui.Text(c, "同步日志").FontSize(fs(11)).Muted()
	for _, line := range lines {
		ui.Text(c, line).FontSize(fs(10)).Mono().Muted().Ellipsis()
	}
}
