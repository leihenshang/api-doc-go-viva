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

// mockCollection 是 Mock 弹窗里的一行：一台可用集合与它的开关状态。
type mockCollection struct {
	Dir     string
	Name    string
	Open    bool // 当前是否已作为集合根打开
	Enabled bool // 是否启用了桩服务
	Routes  int  // 已注册的桩路由条数
}

// mockCollections 列出所有可用集合：当前打开的根在前，其次是最近打开过的。
// 去重按目录绝对路径；已经不存在的目录不出现在列表里。
func (m *Model) mockCollections() []mockCollection {
	seen := make(map[string]bool, len(m.roots)+len(m.settings.RecentCollections))
	out := make([]mockCollection, 0, len(m.roots)+len(m.settings.RecentCollections))
	add := func(dir string, open bool) {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			return
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return
		}
		seen[dir] = true
		out = append(out, mockCollection{
			Dir:  dir,
			Name: filepath.Base(dir),
			Open: open,
		})
	}
	for _, root := range m.roots {
		if root.col != nil {
			add(root.col.Dir, true)
		}
	}
	for _, dir := range m.settings.RecentCollections {
		add(dir, false)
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

// mockOn 报告某台集合是否启用了桩服务。
func (m *Model) mockOn(dir string) bool {
	for _, enabled := range m.settings.MockDirs {
		if enabled == dir {
			return true
		}
	}
	return false
}

// toggleMockCollection 只切换某一台集合的开关，并立即重建路由。
// 开任意一台就等于开服务；关掉最后一台服务才停。
func (m *Model) toggleMockCollection(dir string, on bool) {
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

// openMock 打开 Mock 弹窗：每次打开都把当前偏好抄进表单。
func (m *Model) openMock() {
	m.ui.mockOpen = true
	m.ui.mockAddrText = m.settings.MockAddr
	m.invalidator.Invalidate()
}
