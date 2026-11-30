package view

// 服务端同步的界面侧操作：绑定 / 拉项目列表 / 执行一轮同步 / 解绑。
//
// 引擎（internal/syncengine）负责协议与文件落盘，这里只管：
// 把表单值写进绑定文件、在后台跑 RunOne、把结果放回界面状态。
//
// 线程模型沿用项目里其它后台任务：go func 里跑 IO，结果写回模型后调
// m.invalidator.Invalidate() 让界面重绘（与 run.go / grpcrun.go 一致）。

import (
	"fmt"
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/remotesync"
	"github.com/leihenshang/api-doc-go-viva/internal/syncengine"
)

// syncBindOf 读当前集合的绑定；没打开集合或没绑定时返回零值。
func (m *Model) syncBindOf() syncengine.BindInfo {
	dir := m.syncDir()
	if dir == "" {
		return syncengine.BindInfo{}
	}
	bind, err := syncengine.LoadBind(dir)
	if err != nil {
		return syncengine.BindInfo{Mode: syncengine.ModeAuto}
	}
	if bind.Mode == "" {
		bind.Mode = syncengine.ModeOf("")
	}
	return bind
}

// syncDir 是当前集合的目录（同步状态与 .sync.json 都在这里）。
func (m *Model) syncDir() string {
	if m.col == nil {
		return ""
	}
	return m.col.Dir
}

// openSyncSection 进「同步」分区时把已存的绑定与口令抄进表单。
//
// 令牌只从绑定文件里解出来的那份回填；解不开（换机器 / 口令变了）就留空并提示重填。
func (m *Model) openSyncSection() {
	bind := m.syncBindOf()
	m.ui.syncURL = bind.ServerURL
	m.ui.syncProjectID = bind.ProjectID
	m.ui.syncMode = syncengine.ModeOf(bind.Mode)
	m.ui.syncToken = bind.Token
	m.ui.syncPass = syncengine.SyncPassphrase()
	m.ui.syncNote = ""
	if bind.TokenLocked {
		m.ui.syncNote = "本机解不开已保存的令牌（换过机器或改过口令），请重新填写。"
	}
	m.ui.syncReport = nil
	m.ui.syncProjects = nil
}

// saveSyncBind 把表单值写成绑定。地址或项目缺失时只提示、不落盘。
func (m *Model) saveSyncBind() {
	dir := m.syncDir()
	if dir == "" {
		m.ui.syncNote = "没有打开的集合"
		return
	}
	url := strings.TrimRight(strings.TrimSpace(m.ui.syncURL), "/")
	if url == "" {
		m.ui.syncNote = "请填写服务端地址"
		return
	}
	if m.ui.syncProjectID == 0 {
		m.ui.syncNote = "请先选一个服务端项目"
		return
	}
	bind := m.syncBindOf()
	bind.Linked = true
	bind.ServerURL = url
	bind.ProjectID = m.ui.syncProjectID
	bind.Mode = syncengine.ModeOf(m.ui.syncMode)
	bind.Token = strings.TrimSpace(m.ui.syncToken)
	if bind.Token == "" && !bind.TokenLocked {
		m.ui.syncNote = "请填写访问令牌"
		return
	}
	if err := syncengine.SaveBind(dir, bind); err != nil {
		m.ui.syncNote = "保存绑定失败：" + err.Error()
		return
	}
	// 口令单独存（空串 = 清除）。它只用于 secret 变量加密，绑定本身不依赖它。
	if err := syncengine.SetSyncPassphrase(strings.TrimSpace(m.ui.syncPass)); err != nil {
		m.ui.syncNote = "保存口令失败：" + err.Error()
		return
	}
	m.ui.syncNote = "已保存绑定"
	m.invalidator.Invalidate()
}

// unbindSync 解绑当前集合。
func (m *Model) unbindSync() {
	dir := m.syncDir()
	if dir == "" {
		return
	}
	// 保留 cursor 之外的东西都清掉：下次重新绑定会重新走快照。
	if err := syncengine.SaveBind(dir, syncengine.BindInfo{}); err != nil {
		m.ui.syncNote = "解绑失败：" + err.Error()
		m.invalidator.Invalidate()
		return
	}
	m.ui.syncNote = "已解除关联"
	m.ui.syncReport = nil
	m.invalidator.Invalidate()
}

// fetchSyncProjects 拉服务端项目列表（后台）。地址与令牌取自表单，不要求已绑定。
func (m *Model) fetchSyncProjects() {
	url := strings.TrimRight(strings.TrimSpace(m.ui.syncURL), "/")
	token := strings.TrimSpace(m.ui.syncToken)
	if url == "" || token == "" {
		m.ui.syncNote = "先填服务端地址与访问令牌"
		m.invalidator.Invalidate()
		return
	}
	m.ui.syncNote = "正在拉项目列表…"
	m.invalidator.Invalidate()
	go func() {
		client := remotesync.New(url, token, "")
		projects, err := client.Projects()
		if err != nil {
			m.ui.syncNote = "拉项目列表失败：" + err.Error()
			m.invalidator.Invalidate()
			return
		}
		m.ui.syncProjects = projects
		if len(projects) == 0 {
			m.ui.syncNote = "服务端还没有项目（先在 Web 端建一个）"
		} else {
			m.ui.syncNote = fmt.Sprintf("拉到 %d 个项目", len(projects))
		}
		m.invalidator.Invalidate()
	}()
}

// syncLabel 是底栏入口的文案与提示。
func (m *Model) syncLabel() (label, hint string) {
	dir := m.syncDir()
	if dir == "" {
		return "未关联", "没有打开的集合"
	}
	bind := m.syncBindOf()
	if !bind.Linked || bind.ProjectID == 0 {
		return "未关联", "这个集合还没关联服务端项目（设置 → 同步）"
	}
	if m.ui.syncBusy {
		return "同步中…", "正在与服务端同步"
	}
	if m.ui.syncReport != nil {
		rep := m.ui.syncReport
		return "已同步", fmt.Sprintf("上次同步：拉取 %d · 推送 %d · 冲突 %d",
			rep.Pulled, rep.Pushed, rep.Conflicts)
	}
	return "已关联", fmt.Sprintf("关联到 %s 的项目 #%d", bind.ServerURL, bind.ProjectID)
}

// runSyncNow 跑一轮同步。后台执行，结果写回 m.ui.syncReport。
func (m *Model) runSyncNow() {
	dir := m.syncDir()
	if dir == "" {
		m.ui.syncNote = "没有打开的集合"
		m.invalidator.Invalidate()
		return
	}
	if m.ui.syncBusy {
		return
	}
	bind := m.syncBindOf()
	if !bind.Linked || bind.ProjectID == 0 {
		m.ui.syncNote = "先绑定服务端项目"
		m.invalidator.Invalidate()
		return
	}
	m.ui.syncBusy = true
	m.ui.syncNote = "同步中…"
	m.invalidator.Invalidate()

	token := strings.TrimSpace(m.ui.syncToken)
	go func() {
		defer func() {
			m.ui.syncBusy = false
			m.invalidator.Invalidate()
		}()
		coll, err := syncengine.OpenCollection(dir)
		if err != nil {
			m.ui.syncNote = "打开集合失败：" + err.Error()
			return
		}
		defer func() { _ = coll.Close() }()

		engine, err := syncengine.NewEngine(coll, bind, token)
		if err != nil {
			m.ui.syncNote = "同步失败：" + err.Error()
			return
		}
		rep, err := engine.RunOne()
		if err != nil {
			m.ui.syncReport = rep
			m.ui.syncNote = "同步失败：" + err.Error()
			return
		}
		m.ui.syncReport = rep
		note := fmt.Sprintf("完成：拉取 %d · 推送 %d · 冲突 %d · 跳过 %d",
			rep.Pulled, rep.Pushed, rep.Conflicts, rep.Skipped)
		if rep.Rejected > 0 {
			note += fmt.Sprintf(" · 被拒 %d", rep.Rejected)
		}
		m.ui.syncNote = note
		// 同步可能改了磁盘：让树重扫，界面不会显示过期内容。
		m.reloadCollection()
	}()
}

// autoSyncIfNeeded 在集合打开后，按同步方式决定要不要自动跑一轮。
//
// 只对 auto 生效：manual 等用户点「立即同步」，mirror 由用户自己决定何时拉 ——
// 自动拉一个只读镜像会把用户正在看的内容突然换掉。
func (m *Model) autoSyncIfNeeded() {
	if !m.shouldAutoSync() {
		return
	}
	bind := m.syncBindOf()
	// 令牌从绑定文件里取（表单里可能还是空的，尤其启动时）。
	if strings.TrimSpace(m.ui.syncToken) == "" {
		m.ui.syncToken = bind.Token
	}
	if strings.TrimSpace(m.ui.syncToken) == "" {
		m.ui.syncNote = "集合已关联但本机取不到令牌，自动同步跳过"
		return
	}
	m.runSyncNow()
}

// shouldAutoSync 是「打开集合后要不要自动跑一轮」的纯判断（无副作用，便于单测）。
// 只有 auto 成立：manual 等用户点，mirror 由用户自己决定何时拉 —— 自动拉一个只读镜像
// 会把用户正在看的内容突然换掉。
func (m *Model) shouldAutoSync() bool {
	if m.syncDir() == "" {
		return false
	}
	bind := m.syncBindOf()
	if !bind.Linked || bind.ProjectID == 0 {
		return false
	}
	return syncengine.ModeOf(bind.Mode) == syncengine.ModeAuto
}
