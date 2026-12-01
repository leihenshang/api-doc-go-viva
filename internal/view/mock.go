package view

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	appmock "github.com/leihenshang/api-doc-go-viva/internal/mock"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// mockRuntime 是桩服务的界面状态（界面线程只读，不参与每帧计算）。
type mockRuntime struct {
	running bool
	addr    string
	err     string
	routes  []appmock.Route
}

// mockDirs 是启用了桩服务的集合根：只取 settings.MockDirs 里仍然存在的目录。
// 服务本身与路由都只认这一份清单 —— 开关某台集合就只影响它自己。
func (m *Model) mockDirs() []string {
	dirs := make([]string, 0, len(m.settings.MockDirs))
	for _, dir := range m.settings.MockDirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue // 目录被删/改名了：跳过，不因为一条坏记录让服务起不来
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

// mockCollection 是 Mock 弹窗里的一行：一台已打开的集合与它的开关状态。
type mockCollection struct {
	Dir     string
	Name    string
	Enabled bool // 是否启用了桩服务
	Routes  int  // 已注册的桩路由条数
}

// mockCollections 列出当前打开的集合根（与集合树一一对应）。
// 目录已经被删掉的不列出；未打开的集合（哪怕以前开过桩）也不列出——
// 集合树上关掉一个集合，这里对应的行与它的桩路由都要一起消失。
func (m *Model) mockCollections() []mockCollection {
	out := make([]mockCollection, 0, len(m.roots))
	seen := make(map[string]bool, len(m.roots))
	for index, root := range m.roots {
		if root.col == nil {
			continue
		}
		dir := strings.TrimSpace(root.col.Dir)
		if dir == "" || seen[dir] {
			continue
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		seen[dir] = true
		out = append(out, mockCollection{Dir: dir, Name: m.collectionLabel(index)})
	}
	// 路由条数按集合分组统计：开关切换后界面能立刻看出这台集合贡献了几条。
	counts := make(map[string]int, len(out))
	for _, route := range m.mock.routes {
		counts[route.Dir]++
	}
	for i := range out {
		out[i].Enabled = m.mockOn(out[i].Dir)
		out[i].Routes = counts[out[i].Dir]
	}
	return out
}

// pruneMockDirs 把「启用了桩服务的集合」收紧到当前打开的集合根并落盘。
// 集合树上关掉的集合不该继续被桩服务应答：它已经不在面板里，用户看不见也关不掉。
// 返回是否真的删掉了条目（调用方据此收缩路由）。
func (m *Model) pruneMockDirs() bool {
	if len(m.settings.MockDirs) == 0 {
		return false
	}
	open := make(map[string]bool, len(m.roots))
	for _, root := range m.roots {
		if root.col == nil || root.col.Dir == "" {
			continue
		}
		open[filepath.Clean(root.col.Dir)] = true
	}
	kept := make([]string, 0, len(m.settings.MockDirs))
	for _, dir := range m.settings.MockDirs {
		if open[filepath.Clean(dir)] {
			kept = append(kept, dir)
		}
	}
	if len(kept) == len(m.settings.MockDirs) {
		return false
	}
	m.settings.MockDirs = kept
	m.settings.MockEnabled = len(kept) > 0
	_ = settings.Save(m.settings)
	return true
}

// mockOn 报告某台集合是否启用了桩服务。
func (m *Model) mockOn(dir string) bool {
	for _, enabled := range m.settings.MockDirs {
		if enabled == dir {
			return true
		}
	}
	return false
}

// rootOpen 报告某个目录是否是当前打开的集合根（Mock 的开关只对打开的集合有效）。
func (m *Model) rootOpen(dir string) bool {
	clean := filepath.Clean(dir)
	for _, root := range m.roots {
		if root.col != nil && root.col.Dir != "" && filepath.Clean(root.col.Dir) == clean {
			return true
		}
	}
	return false
}

// toggleMockCollection 只切换某一台集合的开关，并立即重建路由。
// 开任意一台就等于开服务；关掉最后一台服务才停。
func (m *Model) toggleMockCollection(dir string, on bool) {
	// 只给当前打开的集合起桩：集合树上没有的目录直接忽略，
	// 免得开关写进偏好后又被下一次 prune 清掉（开关看起来点了却没生效）。
	if !m.rootOpen(dir) {
		return
	}
	next := make([]string, 0, len(m.settings.MockDirs)+1)
	for _, enabled := range m.settings.MockDirs {
		if enabled == dir {
			continue
		}
		next = append(next, enabled)
	}
	if on {
		next = append(next, dir)
	}
	sort.Strings(next)
	m.settings.MockDirs = next
	m.settings.MockEnabled = len(next) > 0
	_ = settings.Save(m.settings)
	m.restartMock()
}

// startMock 按当前偏好启动（或重启）桩服务；未启用时只清掉运行状态。
func (m *Model) startMock() {
	m.migrateMockDirs()
	// 上次会话里打开过、这次没恢复成根的集合：开关留着也不能给它起桩，
	// 否则 AI / 前端还能打到已经关掉的集合。
	m.pruneMockDirs()
	m.stopMock()
	dirs := m.mockDirs()
	if !m.settings.MockEnabled || len(dirs) == 0 {
		return
	}
	server, err := appmock.Start(m.settings.MockAddr, dirs, nil)
	if err != nil {
		m.mock = mockRuntime{err: err.Error()}
		return
	}
	m.mockServer = server
	m.mock = mockRuntime{running: true, addr: server.Addr(), routes: server.Routes()}
}

// migrateMockDirs 处理老配置：早期只有全局 MockEnabled、没有按集合的 MockDirs。
// 升级后不能因为缺了清单就让桩服务静默不跑 —— 按当时打开的集合全开一次并落盘。
func (m *Model) migrateMockDirs() {
	if !m.settings.MockEnabled || len(m.settings.MockDirs) > 0 {
		return
	}
	dirs := make([]string, 0, len(m.roots))
	for _, root := range m.roots {
		if root.col != nil && root.col.Dir != "" {
			dirs = append(dirs, root.col.Dir)
		}
	}
	if len(dirs) == 0 {
		return
	}
	sort.Strings(dirs)
	m.settings.MockDirs = dirs
	_ = settings.Save(m.settings)
}

// stopMock 关掉桩服务（没启动过也安全）。
func (m *Model) stopMock() {
	if m.mockServer != nil {
		_ = m.mockServer.Close()
		m.mockServer = nil
	}
	m.mock = mockRuntime{}
}

// restartMock 在设置变化后重开服务（开关 / 地址改了都走这里）。
func (m *Model) restartMock() {
	m.startMock()
	m.invalidator.Invalidate()
}

// refreshMock 在集合变化后重建路由表；没启动就是空操作。
func (m *Model) refreshMock() {
	if m.mockServer == nil {
		return
	}
	m.mockServer.Reload(m.mockDirs())
	m.mock.routes = m.mockServer.Routes()
}

// syncMockToRoots 让桩服务的集合清单跟上集合树：树上关掉的集合既从
// settings.MockDirs 里删掉，也从运行中的路由里撤掉（关掉最后一台就停服务）。
// 根增删后各调用一次；没有残留时是空操作。
func (m *Model) syncMockToRoots() {
	if !m.pruneMockDirs() {
		return
	}
	if len(m.settings.MockDirs) == 0 {
		m.stopMock()
		return
	}
	m.refreshMock()
}

// applyMockEdits 把弹窗里的开关与地址落到偏好，需要时重启服务。
func (m *Model) applyMockEdits() {
	addr := strings.TrimSpace(m.ui.mockAddrText)
	if addr == "" {
		addr = appmock.DefaultAddr
	}
	changed := false
	if addr != m.settings.MockAddr {
		m.settings.MockAddr = addr
		changed = true
	}
	if changed {
		_ = settings.Save(m.settings)
	}
	m.restartMock()
}

// mockLabel 是底栏入口的状态文案与提示。
func (m *Model) mockLabel() (label, hint string) {
	switch {
	case m.mock.running:
		return "Mock 运行中", "桩服务运行中：http://" + m.mock.addr + "/__mock/routes 看全部路由"
	case m.mock.err != "":
		return "Mock 出错", "桩服务启动失败：" + m.mock.err
	default:
		return "Mock 未启用", "本地桩服务未启用（在 Mock 弹窗里给集合打开开关）"
	}
}

// openMockRule 打开某条请求的桩规则弹窗：状态码 / 延迟 / 覆盖响应体。
func (m *Model) openMockRule(file string) {
	entry := m.entryByFile(file)
	if entry == nil || entry.Payload == nil {
		return
	}
	rule := appmock.RuleOf(entry.Payload)
	m.ui.mockRuleOpen = true
	m.ui.mockRuleFile = file
	m.ui.mockRuleName = entry.Name
	m.ui.mockRuleNote = ""
	m.ui.mockRuleStatus = ""
	if rule.Status > 0 {
		m.ui.mockRuleStatus = strconv.Itoa(rule.Status)
	}
	m.ui.mockRuleDelay = ""
	if rule.DelayMS > 0 {
		m.ui.mockRuleDelay = strconv.Itoa(rule.DelayMS)
	}
	m.ui.mockRuleBody = rule.Body
	m.invalidator.Invalidate()
}

// saveMockRule 把规则写回请求文件的 mock: 键，并让正在跑的桩服务重建路由。
func (m *Model) saveMockRule() {
	entry := m.entryByFile(m.ui.mockRuleFile)
	if entry == nil || entry.Payload == nil {
		m.ui.mockRuleNote = "这条请求已经不在集合里了"
		m.invalidator.Invalidate()
		return
	}
	status, _ := strconv.Atoi(strings.TrimSpace(m.ui.mockRuleStatus))
	delay, _ := strconv.Atoi(strings.TrimSpace(m.ui.mockRuleDelay))
	if status != 0 && (status < 100 || status > 599) {
		m.ui.mockRuleNote = "状态码要在 100–599 之间"
		m.invalidator.Invalidate()
		return
	}
	if delay < 0 {
		delay = 0
	}
	rule := appmock.Rule{Status: status, DelayMS: delay, Body: m.ui.mockRuleBody}
	appmock.ApplyRule(entry.Payload, rule)
	if err := explorer.SaveRequest(m.col.Dir, entry.File, entry.Payload); err != nil {
		m.ui.mockRuleNote = "保存失败：" + err.Error()
		m.invalidator.Invalidate()
		return
	}
	m.reloadCollection()
	m.refreshMock()
	m.ui.mockRuleNote = "已保存到 " + entry.File
	m.invalidator.Invalidate()
}

// openMock 打开 Mock 弹窗：每次打开都把当前偏好抄进表单，
// 并顺手把「已关闭集合」的残留开关清掉（面板只该显示集合树上有的集合）。
func (m *Model) openMock() {
	m.syncMockToRoots()
	m.ui.mockOpen = true
	m.ui.mockAddrText = m.settings.MockAddr
	m.invalidator.Invalidate()
}
