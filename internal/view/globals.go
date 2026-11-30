package view

// 全局变量（服务端 scope=3，跨项目共享）的界面侧：底栏入口 + 编辑弹窗。
//
// 它跟「变量环境」不是一回事：环境是按集合的多套变量，全局变量是服务端管理员维护的一份、
// 客户端只读镜像，解析 {{变量}} 时优先级最低（请求 > 集合环境 > 全局）。
// 所以入口放在底栏，不放进环境下拉。

import (
	"strconv"
	"strings"

	collection "github.com/leihenshang/api-doc-go-share/collection"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/vivaui/viva/ui"
)

// gvRow 是弹窗里的一行变量。
type gvRow struct {
	name, value string
	enabled     bool
	secret      bool
}

// openGlobals 打开全局变量弹窗：把 globals.yml 抄进可编辑的行。
func (m *Model) openGlobals() {
	if m.syncDir() == "" {
		return
	}
	file, err := explorer.LoadGlobalsFile(m.syncDir())
	m.ui.gvNote = ""
	if err != nil {
		m.ui.gvNote = "读取失败：" + err.Error()
	}
	m.ui.gvRows = make([]gvRow, 0, len(file.Vars)+1)
	for _, v := range file.Vars {
		m.ui.gvRows = append(m.ui.gvRows, gvRow{
			name: v.Name, value: v.Value, enabled: v.Enabled, secret: v.Secret,
		})
	}
	m.ui.gvOpen = true
	m.invalidator.Invalidate()
}

// saveGlobals 把弹窗里的行写回 globals.yml（空名字的行丢掉），并刷新变量缓存。
func (m *Model) saveGlobals() {
	dir := m.syncDir()
	if dir == "" {
		return
	}
	file, err := explorer.LoadGlobalsFile(dir)
	if err != nil {
		m.ui.gvNote = "读取失败：" + err.Error()
		m.invalidator.Invalidate()
		return
	}
	vars := make([]collection.EnvVar, 0, len(m.ui.gvRows))
	for _, row := range m.ui.gvRows {
		name := strings.TrimSpace(row.name)
		if name == "" {
			continue
		}
		vars = append(vars, collection.EnvVar{
			Name: name, Value: row.value, Enabled: row.enabled, Secret: row.secret,
		})
	}
	file.Vars = vars
	if err := explorer.SaveGlobalsFile(dir, file); err != nil {
		m.ui.gvNote = "保存失败：" + err.Error()
		m.invalidator.Invalidate()
		return
	}
	m.ui.gvOpen = false
	m.ui.gvNote = ""
	// 变量缓存要重建：全局层变了，当前解析用的 m.vars 还是旧的。
	m.applyEnv(m.envName)
	m.invalidator.Invalidate()
}

// removeGlobalsRow 删掉弹窗里的一行。
func (m *Model) removeGlobalsRow(index int) {
	if index < 0 || index >= len(m.ui.gvRows) {
		return
	}
	m.ui.gvRows = append(m.ui.gvRows[:index], m.ui.gvRows[index+1:]...)
	m.invalidator.Invalidate()
}

// globalsDialog 是全局变量的编辑弹窗。
func (m *Model) globalsDialog(c ui.C) {
	ui.Modal(c, &m.ui.gvOpen, "全局变量", ui.ModalSpec{Width: px(760), Height: px(560)}, func() {
		ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
			ui.Column(c).FillWidth().PadRight(px(scrollbarGutter)).Gap(px(6)).Children(func() {
				ui.Text(c, "服务端下发的全局变量（跨项目共享），本地是只读镜像；"+
					"解析 {{变量}} 时优先级最低：请求 > 集合环境 > 全局。").FontSize(fs(11)).Muted()
				ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).Children(func() {
					ui.Text(c, "名称").FontSize(fs(10)).Muted().Width(px(160))
					ui.Text(c, "值").FontSize(fs(10)).Muted().Grow(1).MinWidth(0)
					ui.Text(c, "启用").FontSize(fs(10)).Muted().Width(px(44))
					ui.Text(c, "敏感").FontSize(fs(10)).Muted().Width(px(44))
					ui.Text(c, "").Width(px(28))
				})
				for index := range m.ui.gvRows {
					row := &m.ui.gvRows[index]
					remove := false
					ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).Children(func() {
						ui.TextField(c, &row.name, "名称", "host").Width(px(160))
						ui.TextField(c, &row.value, "值", "https://example.com").Grow(1).MinWidth(0)
						ui.Switch(c, &row.enabled, "启用 "+row.name).Width(px(44))
						ui.Switch(c, &row.secret, "敏感 "+row.name).Width(px(44))
						if ui.Button(c, "删").Ghost().XSmall().Tooltip("删除这一行").Clicked() {
							remove = true
						}
					})
					if remove {
						c.After(func() { m.removeGlobalsRow(index) })
					}
				}
				if ui.Button(c, "添加一行").Icon(IconPlus).Outline().Small().Clicked() {
					c.After(func() {
						m.ui.gvRows = append(m.ui.gvRows, gvRow{enabled: true})
						m.invalidator.Invalidate()
					})
				}
				if m.ui.gvNote != "" {
					ui.Text(c, m.ui.gvNote).FontSize(fs(11)).Color(c.Theme().Danger).Ellipsis()
				}
			})
		})
	}, func() {
		ui.Row(c).FillWidth().Gap(px(8)).Items(ui.Center).Children(func() {
			ui.Text(c, strconv.Itoa(len(m.ui.gvRows))+" 条").FontSize(fs(10)).Muted()
			ui.Spacer(c)
			if ui.Button(c, "取消").Clicked() {
				m.ui.gvOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				c.After(m.saveGlobals)
			}
		})
	})
}
