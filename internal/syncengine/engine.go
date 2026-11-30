package syncengine

// Engine 是同步的编排：一轮 = 能力协商 → 拉取（增量或快照）→ 应用 → 推送本地变更。
//
// 与 Wails 版的关系：语义照搬，结构重写。那边 1828 行里相当比例在处理
// 「内存树 + 六个富字段领域模型」（Node.Children、CollectionInfo.Tree），
// 而 viva 是「文件真相源 + SQLite 派生索引」——照抄结构不如照抄语义。
//
// 首版覆盖范围（先跑通主干）：
//   ✅ 分组、请求（新建/更新/删除）
//   ✅ 删除事件（tombstone）
//   ⬜ 文档正文、环境变量、响应示例、文档图片资源 —— 门面已就绪，等主干跑通后接回
//
// 每一类被跳过的条目都会记进 Report.Errors，不会静默丢弃。

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	syncapi "github.com/leihenshang/api-doc-go-share/syncapi"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/index"
	"github.com/leihenshang/api-doc-go-viva/internal/remotesync"
	"github.com/leihenshang/api-doc-go-viva/internal/syncsecrets"
)

// Report 是一轮同步的结果。
type Report struct {
	Pulled    int `json:"pulled"`
	Pushed    int `json:"pushed"`
	Conflicts int `json:"conflicts"`
	Rejected  int `json:"rejected"`
	// Skipped 是本轮「viva 首版不支持、因此跳过」的条目数（文档/变量/示例/资源）。
	Skipped int `json:"skipped,omitempty"`
	// Assets 是本轮新下载/上传的文档图片张数（内容寻址，已存在的旧图不计）。
	Assets int      `json:"assets,omitempty"`
	Errors []string `json:"errors,omitempty"`
	Cursor int64    `json:"cursor"`
	Gap    bool     `json:"gap"`
}

// Engine 一次同步的执行者。每次同步新建一个，不跨轮复用。
type Engine struct {
	Coll   *Collection
	Bind   BindInfo
	CLI    *remotesync.Client
	Cipher *syncsecrets.Cipher
}

// NewEngine 造一个引擎。token 为空时用绑定文件里解出来的那个。
func NewEngine(coll *Collection, bind BindInfo, token string) (*Engine, error) {
	if coll == nil {
		return nil, fmt.Errorf("集合未打开")
	}
	if bind.ProjectID == 0 || strings.TrimSpace(bind.ServerURL) == "" {
		return nil, fmt.Errorf("集合未关联服务端项目")
	}
	if token == "" {
		token = bind.Token
	}
	if token == "" {
		return nil, fmt.Errorf("缺少访问令牌")
	}
	cipher := syncsecrets.NewCipher(SyncPassphrase())
	return &Engine{
		Coll:   coll,
		Bind:   bind,
		CLI:    remotesync.New(bind.ServerURL, token, DeviceID()),
		Cipher: cipher,
	}, nil
}

// RunOne 跑一轮：协商 → 拉取 → 推送。
func (e *Engine) RunOne() (*Report, error) {
	rep := &Report{}
	if err := e.negotiate(); err != nil {
		return rep, err
	}
	stop, err := e.pull(rep)
	if err != nil {
		return rep, err
	}
	if stop {
		// 拉取触发分页上限：本轮只拉，不推（避免基于半同步状态造冲突）。
		return rep, nil
	}
	// 镜像模式只拉不推：本地改动留在本地（界面上会提示「只读镜像」）。
	if e.Bind.Mode == ModeMirror {
		return rep, nil
	}
	if err := e.pushDirty(rep); err != nil {
		return rep, err
	}
	rep.Cursor = e.Bind.Cursor
	return rep, nil
}

// negotiate 校验服务端协议版本与能力。
func (e *Engine) negotiate() error {
	meta, err := e.CLI.Meta()
	if err != nil {
		return fmt.Errorf("连不上服务端: %w", err)
	}
	if meta.SyncProto != syncapi.Proto {
		return fmt.Errorf("服务端同步协议 v%d，客户端只支持 v%d，请升级其中一端",
			meta.SyncProto, syncapi.Proto)
	}
	return nil
}

// ---- 拉取 ----

// pull 按游标决定走增量还是快照。返回 stop=true 表示本轮到此为止。
func (e *Engine) pull(rep *Report) (bool, error) {
	state, err := e.CLI.State(e.Bind.ProjectID)
	if err != nil {
		return false, fmt.Errorf("读取同步状态: %w", err)
	}
	// 游标没动且已经同步过一次：没必要拉。
	if e.Bind.Cursor > 0 && state.Cursor <= e.Bind.Cursor {
		rep.Cursor = e.Bind.Cursor
		return false, nil
	}
	// 从没同步过，或本地游标早于服务端流水保留窗口：必须走全量快照。
	if e.Bind.Cursor == 0 || e.Bind.Cursor < state.OldestAvailable {
		return false, e.pullSnapshot(rep)
	}
	return e.pullIncremental(rep)
}

// pullSnapshot 分页拉全量。
func (e *Engine) pullSnapshot(rep *Report) error {
	const pageSize = 200
	offset := 0
	for {
		snap, err := e.CLI.Snapshot(e.Bind.ProjectID, offset, pageSize)
		if err != nil {
			return fmt.Errorf("拉取快照: %w", err)
		}
		if err := e.applyItems(snap.Items, rep); err != nil {
			return err
		}
		if err := e.saveCursor(snap.Cursor); err != nil {
			return err
		}
		if !snap.HasMore || len(snap.Items) == 0 {
			return nil
		}
		offset += len(snap.Items)
	}
}

// pullIncremental 按游标拉增量；服务端报 gap 时改走快照。
func (e *Engine) pullIncremental(rep *Report) (bool, error) {
	changes, err := e.CLI.Changes(e.Bind.ProjectID, e.Bind.Cursor, 200)
	if err != nil {
		return false, fmt.Errorf("拉取增量: %w", err)
	}
	if changes.Gap {
		// 游标掉出保留窗口：本地状态不可信，重建。
		rep.Gap = true
		if err := e.pullSnapshot(rep); err != nil {
			return false, err
		}
		return false, nil
	}
	if err := e.applyItems(changes.Items, rep); err != nil {
		return false, err
	}
	if err := e.saveCursor(changes.Cursor); err != nil {
		return false, err
	}
	return false, nil
}

// saveCursor 记住已应用的游标。
func (e *Engine) saveCursor(cursor int64) error {
	if cursor <= e.Bind.Cursor {
		return nil
	}
	e.Bind.Cursor = cursor
	return SaveBind(e.Coll.Dir, e.Bind)
}

// applyItems 按「父先子后」应用条目：分组必须在它下面的请求之前落地。
func (e *Engine) applyItems(items []Item, rep *Report) error {
	ordered := make([]Item, len(items))
	copy(ordered, items)
	sort.SliceStable(ordered, func(i, j int) bool {
		return typeRank(ordered[i].Type) < typeRank(ordered[j].Type)
	})
	for _, item := range ordered {
		if err := e.applyUpsert(item, rep); err != nil {
			// 单条失败不该中断整轮：记下来继续，下一轮会重试（幂等）。
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s %s: %v", item.Type, item.UID, err))
		}
	}
	return nil
}

// typeRank 决定应用顺序：分组 → 请求 → 其他。
func typeRank(kind string) int {
	switch kind {
	case syncapi.TypeGroup:
		return 0
	case syncapi.TypeAPI:
		return 1
	default:
		return 2
	}
}

// applyUpsert 应用一条远端变更。
func (e *Engine) applyUpsert(it Item, rep *Report) error {
	if it.Deleted || it.Op == syncapi.OpDelete {
		return e.applyDelete(it, rep)
	}
	switch it.Type {
	case syncapi.TypeGroup:
		return e.applyGroup(it, rep)
	case syncapi.TypeAPI:
		return e.applyAPI(it, rep)
	case syncapi.TypeDoc:
		return e.applyDoc(it, rep)
	case syncapi.TypeExample:
		return e.applyExample(it, rep)
	case syncapi.TypeVarEnv:
		return e.applyVarEnv(it, rep)
	case syncapi.TypeVariable:
		return e.applyVariable(it, rep)
	case syncapi.TypeFieldMapping:
		return e.applyFieldMapping(it, rep)
	default:
		// 文档 / 变量 / 示例 / 字段映射：首版不支持，明确记数（不静默丢）。
		rep.Skipped++
		return nil
	}
}

// applyGroup 落地一个分组：已有就改名与挪位置，没有就新建。
func (e *Engine) applyGroup(it Item, rep *Report) error {
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("解析分组: %w", err)
	}
	parentDir, err := e.parentDirOf(p.PID)
	if err != nil {
		return err
	}
	title := strings.TrimSpace(p.Title)
	if title == "" {
		title = "未命名分组"
	}

	if node, err := e.Coll.nodeOf(it.UID); err == nil {
		// 已存在：位置不对就挪，名字不对就改。
		name := baseName(node.Path)
		if name != title {
			if err := e.Coll.RenameFolder(it.UID, title); err != nil {
				return err
			}
			name = title
		}
		curParent := parentPath(node.Path)
		if curParent != parentDir {
			if err := e.Coll.MoveFolder(it.UID, joinPath(parentDir, name)); err != nil {
				return err
			}
		}
		rep.Pulled++
		return nil
	}
	if err := e.Coll.CreateFolderWithUID(parentDir, title, it.UID); err != nil {
		return err
	}
	rep.Pulled++
	return nil
}

// applyAPI 落地一个请求：已有就按远端覆盖（本地改动先留冲突副本），没有就新建。
func (e *Engine) applyAPI(it Item, rep *Report) error {
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("解析请求: %w", err)
	}

	existing, err := e.Coll.ReadRequest(it.UID)
	if err == nil {
		// 本地有未推送改动：先留副本再覆盖（LWW + 副本，协议 §4.4）。
		if e.isDirty(it.UID) {
			if _, cerr := e.Coll.SaveConflictCopy(existing, it.ItemRev, it.Payload); cerr != nil {
				rep.Errors = append(rep.Errors, it.UID+": 保存冲突副本失败: "+cerr.Error())
			} else {
				rep.Conflicts++
			}
		}
		existing.Name = p.Name
		existing.Method = p.Method
		existing.URL = p.URL
		existing.Meta.UID = it.UID
		existing.Meta.BaseRev = it.ItemRev
		if err := ApplySyncExtra(existing, p.Extra); err != nil {
			return err
		}
		if err := e.Coll.SaveRequest(existing); err != nil {
			return err
		}
		rep.Pulled++
		return e.markSynced(it.UID, it.ItemRev)
	}

	// 新建：先落到所属分组，再改内容。
	parentDir, perr := e.parentDirOf(p.GroupUID)
	if perr != nil {
		return perr
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = "未命名请求"
	}
	created, cerr := e.Coll.CreateRequestWithUID(parentDir, name, p.Method, it.UID)
	if cerr != nil {
		return cerr
	}
	created.Name = name
	created.Method = p.Method
	created.URL = p.URL
	created.Meta.BaseRev = it.ItemRev
	if err := ApplySyncExtra(created, p.Extra); err != nil {
		return err
	}
	if err := e.Coll.SaveRequest(created); err != nil {
		return err
	}
	rep.Pulled++
	return e.markSynced(it.UID, it.ItemRev)
}

// applyDoc 落地一篇文档：已有就覆盖正文，没有就新建后填内容。
func (e *Engine) applyDoc(it Item, rep *Report) error {
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("解析文档: %w", err)
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = "未命名文档"
	}
	content := e.localizeContent(p.Content, rep)
	if doc, err := e.Coll.ReadDoc(it.UID); err == nil {
		doc.Name = name
		doc.Content = content
		doc.Icon = p.Icon
		if p.DocSeq != 0 {
			doc.Seq = p.DocSeq
		}
		if err := e.Coll.SaveDoc(doc); err != nil {
			return err
		}
		rep.Pulled++
		return nil
	}
	parentDir, err := e.parentDirOf(p.PID)
	if err != nil {
		return err
	}
	created, err := e.Coll.CreateDoc(name, it.UID, parentDir)
	if err != nil {
		return err
	}
	created.Content = content
	created.Icon = p.Icon
	if err := e.Coll.SaveDoc(created); err != nil {
		return err
	}
	rep.Pulled++
	return nil
}

// applyExample 落地一个响应示例。示例按所属请求（APIUID）定位文件。
func (e *Engine) applyExample(it Item, rep *Report) error {
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("解析示例: %w", err)
	}
	if strings.TrimSpace(p.APIUID) == "" {
		rep.Skipped++
		return nil // 没有所属请求：无从落地
	}
	if _, err := e.Coll.UpsertResponseExampleFile(&ResponseExample{
		UID: it.UID, APIUID: p.APIUID, Name: p.Name,
		Sample: p.Sample, Status: p.Status, ContentType: p.ContentType, Seq: p.Seq,
	}); err != nil {
		return err
	}
	rep.Pulled++
	return nil
}

// applyVarEnv 落地一个环境（变量由 applyVariable 逐个补进来）。
func (e *Engine) applyVarEnv(it Item, rep *Report) error {
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("解析环境: %w", err)
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		rep.Skipped++
		return nil
	}
	// 同名环境的变量先留一份：环境条目只带名字，变量是单独的条目。
	vars := []Var{}
	if file, err := explorerEnvByName(e.Coll, name); err == nil {
		vars = file
	}
	if err := e.Coll.SaveEnv(Env{UID: it.UID, Name: name, Vars: vars}); err != nil {
		return err
	}
	rep.Pulled++
	return nil
}

// applyVariable 落地环境里的一个变量：读出该环境、改这一个变量、再整份写回。
func (e *Engine) applyVariable(it Item, rep *Report) error {
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("解析变量: %w", err)
	}
	envName := strings.TrimSpace(p.Name)
	if envName == "" {
		rep.Skipped++
		return nil
	}
	vars, _ := explorerEnvByName(e.Coll, envName)
	value := p.Value
	// secret 值：服务端存的是密文（enc:v1:），本机有口令时解密成明文落盘。
	if strings.HasPrefix(value, "enc:v1:") && e.Cipher != nil && e.Cipher.Enabled() {
		if plain, err := e.Cipher.Open(value); err == nil {
			value = plain
		}
	}
	enabled := true
	if p.Enabled != nil {
		enabled = *p.Enabled
	}
	replaced := false
	for i := range vars {
		if vars[i].UID == it.UID || vars[i].Name == p.Name {
			vars[i].UID = it.UID
			vars[i].Value = value
			vars[i].Secret = p.Secret
			vars[i].Enabled = enabled
			replaced = true
			break
		}
	}
	if !replaced {
		vars = append(vars, Var{UID: it.UID, Name: p.Name, Value: value, Secret: p.Secret, Enabled: enabled})
	}
	if err := e.Coll.SaveEnv(Env{Name: envName, Vars: vars}); err != nil {
		return err
	}
	rep.Pulled++
	return nil
}

// applyDelete 删掉远端已删的条目（本地进回收站，可恢复）。
func (e *Engine) applyDelete(it Item, rep *Report) error {
	node, err := e.Coll.nodeOf(it.UID)
	if err != nil {
		return nil // 本地本来就没有：幂等
	}
	switch node.Type {
	case "folder":
		return e.Coll.RemoveFolder(node.Path)
	case "request":
		if err := e.Coll.DeleteRequest(it.UID); err != nil {
			return err
		}
		rep.Pulled++
		return nil
	default:
		rep.Skipped++
		return nil
	}
}

// parentDirOf 把「父分组 uid」换成「父目录相对路径」；空 uid 表示集合根。
func (e *Engine) parentDirOf(parentUID string) (string, error) {
	if strings.TrimSpace(parentUID) == "" {
		return "", nil
	}
	node, err := e.Coll.nodeOf(parentUID)
	if err != nil {
		// 父分组还没到（拓扑序被破坏）：先放根，下一轮会随父一起修正。
		return "", nil
	}
	return node.Path, nil
}

// markSynced 记下这条已按当前内容同步到 itemRev。
func (e *Engine) markSynced(uid string, itemRev int64) error {
	node, err := e.Coll.nodeOf(uid)
	if err != nil {
		return nil
	}
	return e.Coll.MarkSynced(uid, node.Hash, itemRev)
}

// isDirty 报告某条目是否本地改过还没推。
func (e *Engine) isDirty(uid string) bool {
	node, err := e.Coll.nodeOf(uid)
	if err != nil {
		return false
	}
	return node.SyncedHash == "" || node.SyncedHash != node.Hash
}

// ---- 推送 ----

// pushDirty 把本地变更推上去：分组先于请求（拓扑序），逐条处理服务端结果。
func (e *Engine) pushDirty(rep *Report) error {
	nodes, err := e.Coll.DirtyNodes()
	if err != nil {
		return fmt.Errorf("读取待推送条目: %w", err)
	}
	if len(nodes) == 0 && len(e.Coll.LoadPendingDeletes()) == 0 {
		return nil
	}
	sort.SliceStable(nodes, func(i, j int) bool {
		return typeRankForNode(nodes[i]) < typeRankForNode(nodes[j])
	})

	ops := make([]Op, 0, len(nodes))
	// 服务端只回 op_id，所以要自己维护 op_id → 节点 的映射。
	meta := make(map[string]index.Node, len(nodes))
	for _, node := range nodes {
		op, ok, oerr := e.opFor(node, rep)
		if oerr != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("%s %s: %v", node.Type, node.UID, oerr))
			continue
		}
		if !ok {
			continue
		}
		ops = append(ops, op)
		meta[op.OpID] = node
	}

	// 删除事件也走 push（op=delete）。
	pending := e.Coll.LoadPendingDeletes()
	for _, item := range pending {
		opID := NewUID()
		ops = append(ops, Op{
			OpID: opID, Op: syncapi.OpDelete, Type: item.Type, UID: item.UID,
		})
		// 删除没有节点可查，用空节点占位，靠 opID 把结果对回来。
		meta[opID] = index.Node{UID: item.UID, Type: "deleted"}
	}

	if len(ops) == 0 {
		return nil
	}
	resp, err := e.CLI.Push(&PushReq{
		ProjectID: e.Bind.ProjectID,
		Ops:       ops,
	})
	if err != nil {
		return fmt.Errorf("推送: %w", err)
	}
	return e.applyPushResults(resp, meta, pending, rep)
}

// typeRankForNode 让分组排在请求前面。
func typeRankForNode(node index.Node) int {
	if node.Type == "folder" {
		return 0
	}
	return 1
}

// opFor 把一个脏节点翻译成推送操作；返回 ok=false 表示跳过（首版不支持的类目）。
func (e *Engine) opFor(node index.Node, rep *Report) (Op, bool, error) {
	switch node.Type {
	case "folder":
		payload := Payload{Title: node.Title}
		if parentUID := e.folderUIDOf(parentPath(node.Path)); parentUID != "" {
			payload.PID = parentUID
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return Op{}, false, err
		}
		return Op{
			OpID: NewUID(), Op: syncapi.OpUpsert, Type: syncapi.TypeGroup,
			UID: node.UID, BaseRev: node.BaseRev, Payload: raw,
		}, true, nil

	case "request":
		req, err := e.Coll.ReadRequest(node.UID)
		if err != nil {
			return Op{}, false, err
		}
		payload := Payload{
			Name: req.Name, Method: req.Method, URL: req.URL,
			Extra: SyncExtra(req),
		}
		if groupUID := e.folderUIDOf(parentPath(node.Path)); groupUID != "" {
			payload.GroupUID = groupUID
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return Op{}, false, err
		}
		return Op{
			OpID: NewUID(), Op: syncapi.OpUpsert, Type: syncapi.TypeAPI,
			UID: node.UID, BaseRev: node.BaseRev, Payload: raw,
		}, true, nil

	case "doc":
		doc, err := e.Coll.ReadDoc(node.UID)
		if err != nil {
			return Op{}, false, err
		}
		payload := Payload{
			Name: doc.Name, Content: e.serverizeContent(doc.Content, rep),
			Icon: doc.Icon, DocSeq: doc.Seq,
		}
		if parentUID := e.folderUIDOf(parentPath(node.Path)); parentUID != "" {
			payload.PID = parentUID
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return Op{}, false, err
		}
		return Op{
			OpID: NewUID(), Op: syncapi.OpUpsert, Type: syncapi.TypeDoc,
			UID: node.UID, BaseRev: node.BaseRev, Payload: raw,
		}, true, nil

	case "variable_env":
		payload := Payload{Name: envNameOfPath(node.Path)}
		if payload.Name == "" {
			rep.Skipped++
			return Op{}, false, nil
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return Op{}, false, err
		}
		return Op{
			OpID: NewUID(), Op: syncapi.OpUpsert, Type: syncapi.TypeVarEnv,
			UID: node.UID, BaseRev: node.BaseRev, Payload: raw,
		}, true, nil

	case "variable":
		envName := envNameOfPath(node.Path)
		file, err := explorer.LoadEnvFile(e.Coll.Dir, envName)
		if err != nil {
			return Op{}, false, err
		}
		var target *Var
		for i := range file.Vars {
			if file.Vars[i].UID == node.UID {
				target = &file.Vars[i]
				break
			}
		}
		if target == nil {
			rep.Skipped++
			return Op{}, false, nil
		}
		value := target.Value
		// secret 值离开本机前加密（服务端只存密文）；没设口令就不推这个值。
		if target.Secret {
			if e.Cipher == nil || !e.Cipher.Enabled() {
				rep.Skipped++
				return Op{}, false, nil
			}
			enc, _, serr := e.Cipher.Seal(value)
			if serr != nil {
				return Op{}, false, serr
			}
			value = enc
		}
		enabled := target.Enabled
		payload := Payload{
			Name: envName, EnvUID: e.folderUIDOf(""), // 占位：环境 uid 由 env 条目自己的推送负责
			Value: value, Secret: target.Secret, Enabled: &enabled,
		}
		if envNode, eerr := e.envNodeUID(envName); eerr == nil {
			payload.EnvUID = envNode
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return Op{}, false, err
		}
		return Op{
			OpID: NewUID(), Op: syncapi.OpUpsert, Type: syncapi.TypeVariable,
			UID: node.UID, BaseRev: node.BaseRev, Payload: raw,
		}, true, nil

	case "example":
		example, apiUID, err := e.findExample(node.Path)
		if err != nil || apiUID == "" {
			rep.Skipped++
			return Op{}, false, nil
		}
		payload := Payload{
			Name: example.Name, APIUID: apiUID, Sample: example.Body,
			Status: example.Status, Seq: example.Seq,
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return Op{}, false, err
		}
		return Op{
			OpID: NewUID(), Op: syncapi.OpUpsert, Type: syncapi.TypeExample,
			UID: node.UID, BaseRev: node.BaseRev, Payload: raw,
		}, true, nil

	case "field_mapping":
		items, err := explorer.ListFieldMappings(e.Coll.Dir)
		if err != nil {
			return Op{}, false, err
		}
		for _, item := range items {
			if item.UID != node.UID {
				continue
			}
			payload := Payload{Field: item.Field, FieldType: item.Type, Description: item.Description}
			raw, err := json.Marshal(payload)
			if err != nil {
				return Op{}, false, err
			}
			return Op{
				OpID: NewUID(), Op: syncapi.OpUpsert, Type: syncapi.TypeFieldMapping,
				UID: node.UID, BaseRev: node.BaseRev, Payload: raw,
			}, true, nil
		}
		rep.Skipped++
		return Op{}, false, nil

	default:
		rep.Skipped++
		return Op{}, false, nil
	}
}

// applyPushResults 按服务端逐条结果更新本地同步状态。
func (e *Engine) applyPushResults(resp *PushResp, meta map[string]index.Node, pending []PendingDelete, rep *Report) error {
	okDeletes := make(map[string]bool, len(pending))
	for _, result := range resp.Results {
		node, known := meta[result.OpID]
		switch result.Status {
		case syncapi.StatusOK:
			if !known {
				break
			}
			if node.Type == "deleted" {
				okDeletes[node.UID] = true
				rep.Pushed++
				break
			}
			if err := e.Coll.MarkSynced(node.UID, node.Hash, result.ItemRev); err != nil {
				rep.Errors = append(rep.Errors, node.UID+": 记录同步状态失败: "+err.Error())
			}
			rep.Pushed++
		case "conflict":
			// 版本落后：把服务端版本拉下来当基线，下一轮再推（简单可靠）。
			rep.Conflicts++
			if known && node.Type != "deleted" {
				_ = e.Coll.MarkSynced(node.UID, "", result.ItemRev)
			}
		default:
			rep.Rejected++
			reason := result.Reason
			if reason == "" {
				reason = result.Status
			}
			who := result.OpID
			if known {
				who = node.UID
			}
			rep.Errors = append(rep.Errors, who+": 服务端拒绝（"+reason+"）")
		}
	}
	// 推送成功的删除要从队列里摘掉。
	done := make([]PendingDelete, 0, len(okDeletes))
	for _, item := range pending {
		if okDeletes[item.UID] {
			done = append(done, item)
		}
	}
	if len(done) > 0 {
		if err := e.Coll.RemovePendingDeletes(done); err != nil {
			rep.Errors = append(rep.Errors, "清理删除队列失败: "+err.Error())
		}
	}
	return nil
}

// folderUIDOf 由目录路径反查分组 uid（空路径 = 集合根，返回空）。
func (e *Engine) folderUIDOf(dir string) string {
	if dir == "" {
		return ""
	}
	nodes, err := e.Coll.db.List()
	if err != nil {
		return ""
	}
	for _, node := range nodes {
		if node.Type == "folder" && node.Path == dir {
			return node.UID
		}
	}
	return ""
}

// ---- 路径工具 ----

// parentPath 取相对路径的父目录（"a/b/c.yml" → "a/b"，"c.yml" → ""）。
func parentPath(rel string) string {
	rel = strings.Trim(rel, "/")
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return ""
}

// baseName 取相对路径的最后一段。
func baseName(rel string) string {
	rel = strings.Trim(rel, "/")
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return rel[i+1:]
	}
	return rel
}

// joinPath 拼目录路径，忽略空段。
func joinPath(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Trim(part, "/")
		if part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, "/")
}

// envNameOfPath 从「environments/dev.yml」取出环境名。
func envNameOfPath(rel string) string {
	base := baseName(rel)
	base = strings.TrimSuffix(base, ".yml")
	return strings.TrimSpace(base)
}

// envNodeUID 找某个环境下环境的 uid（变量条目要带 EnvUID 指回去）。
func (e *Engine) envNodeUID(envName string) (string, error) {
	nodes, err := e.Coll.db.List()
	if err != nil {
		return "", err
	}
	want := "environments/" + envName + ".yml"
	for _, node := range nodes {
		if node.Type == "variable_env" && node.Path == want {
			return node.UID, nil
		}
	}
	return "", ErrNotFound
}

// findExample 按示例文件路径反查它的内容与所属请求 uid。
func (e *Engine) findExample(rel string) (explorer.Example, string, error) {
	for _, entry := range e.Coll.ex.Entries {
		if entry.Kind != explorer.KindHTTP {
			continue
		}
		for _, example := range explorer.Examples(e.Coll.Dir, entry.File) {
			if example.File != rel {
				continue
			}
			return example, entryUID(entry), nil
		}
	}
	return explorer.Example{}, "", ErrNotFound
}

// applyFieldMapping 落地一条字段字典（viva 的字典是整份文件，读-合并-写回）。
func (e *Engine) applyFieldMapping(it Item, rep *Report) error {
	var p Payload
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return fmt.Errorf("解析字段字典: %w", err)
	}
	if strings.TrimSpace(p.Field) == "" {
		rep.Skipped++
		return nil
	}
	items, err := explorer.ListFieldMappings(e.Coll.Dir)
	if err != nil {
		return err
	}
	replaced := false
	for i := range items {
		if items[i].UID == it.UID {
			items[i].Field = p.Field
			items[i].Type = p.FieldType
			items[i].Description = p.Description
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, explorer.FieldMapping{
			UID: it.UID, Field: p.Field, Type: p.FieldType, Description: p.Description,
		})
	}
	if err := explorer.SaveFieldMappings(e.Coll.Dir, items); err != nil {
		return err
	}
	if err := e.Coll.Reload(); err != nil {
		return err
	}
	rep.Pulled++
	return nil
}
