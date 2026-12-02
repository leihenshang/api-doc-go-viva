package view

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"

	appmcp "github.com/leihenshang/api-doc-go-viva/internal/mcp"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// mcpHost 是内嵌 MCP 服务的进程内状态：
//   - dirs：允许 AI 访问的集合根（界面线程写、MCP goroutine 读，用原子快照避免锁）
//   - errs：服务异常退出时把原因送回界面线程（界面线程只在 Page 里收，不跨线程写 Model）
//   - changed：写工具成功后的重扫信号（缓冲 1，多次写合并成一次刷新）
type mcpHost struct {
	dirs    atomic.Value // []string
	cancel  context.CancelFunc
	errs    chan string
	changed chan struct{}
}

// mcpRoots 返回允许访问的集合目录（可能被 MCP goroutine 并发调用，故只读原子快照）。
func (m *Model) mcpRoots() []string {
	if dirs, ok := m.mcpHost.dirs.Load().([]string); ok {
		return dirs
	}
	return nil
}

// refreshMCPRoots 把「当前打开 + 已授权」的集合根抄一份给 MCP 服务。
// 根增删、白名单勾选变化后各调用一次。
func (m *Model) refreshMCPRoots() {
	dirs := make([]string, 0, len(m.roots))
	for _, root := range m.roots {
		if root.col == nil || root.col.Dir == "" {
			continue
		}
		if !m.mcpAllowed(root.col.Dir) {
			continue
		}
		dirs = append(dirs, root.col.Dir)
	}
	m.mcpHost.dirs.Store(dirs)
}

// mcpAllowed 报告某个集合根是否在 AI 可访问白名单里。
func (m *Model) mcpAllowed(dir string) bool {
	clean := filepath.Clean(dir)
	for _, entry := range m.settings.MCPAllow {
		if filepath.Clean(entry.Dir) == clean {
			return true
		}
	}
	return false
}

// mcpAfterWrite 返回写工具成功后的回调，供 NewServer 的 AfterWrite 注册。
// 回调跑在 MCP goroutine：只往缓冲通道塞一个信号，绝不触碰 Model 数据；
// 唤醒器在返回闭包前从界面线程取好（回调里不能再读 Model）。
func (m *Model) mcpAfterWrite() func(string, any) {
	waker := &m.invalidator
	return func(_ string, _ any) {
		select {
		case m.mcpHost.changed <- struct{}{}:
		default:
		}
		waker.Invalidate()
	}
}

// startMCP 按当前偏好启动（或重启）内嵌服务；未启用时只清掉运行状态。
func (m *Model) startMCP() {
	m.stopMCP()
	m.refreshMCPRoots()
	if !m.settings.MCPEnabled {
		m.mcp = mcpRuntime{}
		return
	}
	if strings.TrimSpace(m.settings.MCPToken) == "" {
		m.settings.MCPToken = newMCPToken()
		_ = settings.Save(m.settings)
	}
	// 审计落在偏好目录：AI 连续调用时能翻「它到底改了什么」。
	auditPath := ""
	if dir, err := settings.Dir(); err == nil {
		auditPath = filepath.Join(dir, "mcp-audit.jsonl")
	}
	m.mcp.audit = appmcp.NewAudit(auditPath)
	server, err := appmcp.NewServer(appmcp.Config{
		Service:  &appmcp.Service{Roots: m.mcpRoots},
		ReadOnly: m.settings.MCPReadOnly,
		Groups:   m.settings.MCPGroups,
		// 空 = 拒绝一切带 Origin 的请求（浏览器类客户端因此连不上，要显式授权）。
		AllowOrigins: m.settings.MCPAllowOrigins,
		Confirm:      m.confirmMCPWrite,
		Audit:        m.mcp.audit,
		AfterWrite:   m.mcpAfterWrite(),
	})
	if err != nil {
		m.mcp = mcpRuntime{err: err.Error()}
		return
	}
	// 令牌 / 地址先取出来：goroutine 里不能再读 Model（界面线程会改）。
	addr, token := m.settings.MCPAddr, m.settings.MCPToken
	ctx, cancel := context.WithCancel(context.Background())
	m.mcpHost.cancel = cancel
	go func() {
		opts := appmcp.HTTPOptions{Addr: addr, Token: token}
		if err := appmcp.ServeHTTP(ctx, server, opts); err != nil {
			select {
			case m.mcpHost.errs <- err.Error():
			default:
			}
		}
	}()
	m.mcp = mcpRuntime{running: true, addr: mcpURL(addr)}
}

// stopMCP 关掉内嵌服务（没启动过也安全）。
func (m *Model) stopMCP() {
	if m.mcpHost.cancel != nil {
		m.mcpHost.cancel()
		m.mcpHost.cancel = nil
	}
	m.mcp = mcpRuntime{}
}

// restartMCP 在设置变化后重开服务（开关 / 地址改了都走这里）。
func (m *Model) restartMCP() {
	m.startMCP()
	m.invalidator.Invalidate()
}

// drainMCP 把后台送回的启动失败原因落到状态里（只在界面线程调用）。
func (m *Model) drainMCP() {
	select {
	case err := <-m.mcpHost.errs:
		m.mcp = mcpRuntime{err: err}
		m.invalidator.Invalidate()
	default:
	}
}

// drainMCPChanged 在界面线程把「AI 写了磁盘」的信号转成集合树重扫。
// 多个写操作合并为一次刷新（通道缓冲 1）；没信号时是空操作。
func (m *Model) drainMCPChanged() {
	select {
	case <-m.mcpHost.changed:
	default:
		return
	}
	for i := range m.roots {
		m.reloadRoot(i)
	}
	// AI 改的可能正是当前打开的这一条：没有本地未保存改动时直接把磁盘版本装回来，
	// 详情页立刻跟着变（这是 MCP 与手动编辑的区别 —— 它不需要用户再点保存）。
	// 本地有改动时不覆盖，留给用户自己决定（保存会走冲突提示）。
	if tab := m.activeTab(); tab != nil && tab.file != "" && !m.tabDirty(m.curTab) {
		m.reloadActive()
		m.req.note = "已同步 AI 的修改"
	}
	m.invalidator.Invalidate()
}

// mcpURL 是给用户/客户端看的连接地址。
func mcpURL(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = settings.DefaultMCPAddr
	}
	return "http://" + addr + "/mcp"
}

// newMCPToken 生成一次性访问令牌（16 字节随机数的十六进制）。
func newMCPToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}

// mcpAllowRow 是 MCP 弹窗里的一行工作区授权。
type mcpAllowRow struct {
	Dir      string
	Name     string
	Allowed  bool // 勾选 = 授权 AI 访问
	Writable bool // 允许写：写类工具把改动落在这个集合里
}

// refreshMCPAllowRows 按「当前打开的集合根」重建授权列表：
// 面板里的可选项必须与集合树一一对应——树上有几个集合就列几行（默认未勾选），
// 树上关掉的集合不再出现，它留在白名单里的那条授权也顺手清掉。
func (m *Model) refreshMCPAllowRows() {
	m.pruneMCPAllow()
	rows := make([]mcpAllowRow, 0, len(m.roots))
	seen := make(map[string]bool, len(m.roots))
	for index, root := range m.roots {
		if root.col == nil || root.col.Dir == "" {
			continue
		}
		dir := filepath.Clean(root.col.Dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		row := mcpAllowRow{Dir: dir, Name: m.collectionLabel(index)}
		for _, entry := range m.settings.MCPAllow {
			if filepath.Clean(entry.Dir) == dir {
				row.Allowed, row.Writable = true, entry.Writable
			}
		}
		rows = append(rows, row)
	}
	m.ui.mcpAllow = rows
}

// pruneMCPAllow 把白名单收紧到「当前打开的集合根」并落盘。
//
// 集合树上关掉的集合不该在偏好里留残影：它已经不在面板里，用户既看不见也取消不了，
// 只会一直占着一条授权；下次再打开这个集合时还会莫名其妙地自动获权。
// 返回是否真的删掉了条目（供测试与调试观察）。
func (m *Model) pruneMCPAllow() bool {
	if len(m.settings.MCPAllow) == 0 {
		return false
	}
	open := make(map[string]bool, len(m.roots))
	for _, root := range m.roots {
		if root.col == nil || root.col.Dir == "" {
			continue
		}
		open[filepath.Clean(root.col.Dir)] = true
	}
	kept := make([]settings.MCPAllowEntry, 0, len(m.settings.MCPAllow))
	for _, entry := range m.settings.MCPAllow {
		if open[filepath.Clean(entry.Dir)] {
			kept = append(kept, entry)
		}
	}
	if len(kept) == len(m.settings.MCPAllow) {
		return false
	}
	m.settings.MCPAllow = kept
	_ = settings.Save(m.settings)
	return true
}

// mcpConfigJSON 是给 MCP 客户端粘贴的配置片段（含监听地址与令牌）。
func (m *Model) mcpConfigJSON() string {
	return fmt.Sprintf(`{
  "mcpServers": {
    "api-doc-go": {
      "type": "http",
      "url": %q,
      "headers": {
        "Authorization": "Bearer %s"
      }
    }
  }
}`, mcpURL(m.ui.mcpAddr), m.ui.mcpToken)
}

// mcpGroupLabels 是工具组的中文名（设置面板里用）。
var mcpGroupLabels = map[string]string{
	appmcp.GroupCollection: "集合与请求",
	appmcp.GroupDocs:       "文档",
	appmcp.GroupEnv:        "环境变量",
	appmcp.GroupExample:    "响应示例",
	appmcp.GroupNetwork:    "发送请求",
	appmcp.GroupWrite:      "写操作",
}

// syncMCPGroups 把落盘的组勾选装进表单（没配过 = 全选）。
func (m *Model) syncMCPGroups() {
	m.ui.mcpGroupOn = make([]bool, len(appmcp.Groups))
	if len(m.settings.MCPGroups) == 0 {
		for i := range m.ui.mcpGroupOn {
			m.ui.mcpGroupOn[i] = true
		}
		return
	}
	for index, name := range appmcp.Groups {
		for _, picked := range m.settings.MCPGroups {
			if picked == name {
				m.ui.mcpGroupOn[index] = true
			}
		}
	}
}

// pickedMCPGroups 把勾选还原成分组名；全选时返回 nil（= 全部）。
func (m *Model) pickedMCPGroups() []string {
	out := make([]string, 0, len(appmcp.Groups))
	for index, name := range appmcp.Groups {
		if index < len(m.ui.mcpGroupOn) && m.ui.mcpGroupOn[index] {
			out = append(out, name)
		}
	}
	if len(out) == len(appmcp.Groups) {
		return nil
	}
	return out
}

// parseMCPOrigins 把「逗号分隔的来源」拆成数组：去空格、丢空项、去重且保序。
// 除空列表（拒绝一切带 Origin 的请求）之外不加额外限制，匹配规则交给服务端。
func parseMCPOrigins(text string) []string {
	out := make([]string, 0, 4)
	seen := map[string]bool{}
	for _, part := range strings.Split(text, ",") {
		item := strings.TrimSpace(part)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// mcpAuditPath 是审计文件的位置（偏好目录）；取不到目录时为空。
func mcpAuditPath() string {
	if dir, err := settings.Dir(); err == nil {
		return filepath.Join(dir, "mcp-audit.jsonl")
	}
	return ""
}

// loadMCPAudit 读最近 20 条调用：服务在跑就用内存里的，否则读文件。
func (m *Model) loadMCPAudit() []appmcp.AuditEntry {
	audit := m.mcp.audit
	if audit == nil {
		audit = appmcp.NewAudit(mcpAuditPath())
	}
	rows := audit.Load()
	if len(rows) > 20 {
		rows = rows[len(rows)-20:]
	}
	return rows
}

// clearMCPAudit 清空审计并刷新面板。
func (m *Model) clearMCPAudit() {
	audit := m.mcp.audit
	if audit == nil {
		audit = appmcp.NewAudit(mcpAuditPath())
	}
	_ = audit.Clear()
	m.ui.mcpAuditRows = m.loadMCPAudit()
	m.copyNote = "已清空调用审计"
	m.invalidator.Invalidate()
}

// exportMCPAudit 把审计导出到偏好目录下的固定文件，并在面板上写出路径。
func (m *Model) exportMCPAudit() {
	dir, err := settings.Dir()
	if err != nil {
		m.copyNote = "导出失败：" + err.Error()
		m.invalidator.Invalidate()
		return
	}
	target := filepath.Join(dir, "mcp-audit-export.jsonl")
	audit := m.mcp.audit
	if audit == nil {
		audit = appmcp.NewAudit(mcpAuditPath())
	}
	count, err := audit.Export(target)
	if err != nil {
		m.copyNote = "导出失败：" + err.Error()
	} else {
		m.copyNote = fmt.Sprintf("已导出 %d 条到 %s", count, target)
	}
	m.invalidator.Invalidate()
}
