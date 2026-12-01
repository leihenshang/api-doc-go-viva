package syncengine

// Collection 是 engine 眼里的「集合」：它按 **uid** 操作条目，内部翻译成
// viva internal/explorer 的「按路径」操作，并用 internal/index 维护 uid ↔ 路径映射。
//
// 为什么需要这一层：Wails 版的 engine 直接调用它自己的 collection.Collection（18715 行），
// 那是一套「内存里持有整棵树 + 方法可直接按 uid 改」的领域模型。viva 的 explorer 是
// 函数式 API（传目录 + 相对路径），没有 uid 概念，所以这里补两块：
//  1. 索引：uid → path / hash / syncedHash / baseRev（SQLite，可重建）
//  2. 同步专有状态：待推送删除队列、冲突副本（放 <集合>/.sync/）
//
// 不支持的部分（viva 本身没有这些功能，不是适配偷懒）：
//   - 字段映射（ListFieldMappings 等）：viva 没有字段映射功能
//   - 全局变量（UpsertGlobal）：viva 没有全局变量功能
// 这几个方法明确返回 ErrUnsupported，engine 迁入时对应分支要删掉或提示用户。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	collection "github.com/leihenshang/api-doc-go-share/collection"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/index"
	"gopkg.in/yaml.v3"
)

// ErrUnsupported 表示 viva 版没有对应功能（不是适配失败）。
var ErrUnsupported = errors.New("viva 版暂不支持该功能")

// ErrNotFound 表示按 uid 找不到条目。
var ErrNotFound = errors.New("条目不存在")

// syncDirName 是同步状态目录（索引、待推送删除、冲突副本都放这里，不污染集合内容）。
const syncDirName = ".sync"

// Collection 见包注释。
type Collection struct {
	Dir string

	ex *explorer.Collection
	db *index.DB

	mu sync.Mutex
}

// OpenCollection 打开一个集合的同步视图：先 explorer.Load 建树，再重建索引
// （索引是派生数据，每次打开都按文件重建；syncedHash/baseRev 由 Rebuild 内部保留）。
func OpenCollection(dir string) (*Collection, error) {
	ex, err := explorer.Load(dir)
	if err != nil {
		return nil, fmt.Errorf("打开集合 %s: %w", dir, err)
	}
	syncDir := filepath.Join(dir, syncDirName)
	if err := os.MkdirAll(syncDir, 0o755); err != nil {
		return nil, err
	}
	db, err := index.Open(filepath.Join(syncDir, "index.db"))
	if err != nil {
		return nil, fmt.Errorf("打开同步索引: %w", err)
	}
	c := &Collection{Dir: dir, ex: ex, db: db}
	if err := c.Rebuild(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return c, nil
}

// Close 关闭索引。
func (c *Collection) Close() error {
	if c.db != nil {
		return c.db.Close()
	}
	return nil
}

// Reload 重扫集合文件并重建索引（在磁盘被外部改动后调用）。
func (c *Collection) Reload() error {
	ex, err := explorer.Load(c.Dir)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.ex = ex
	c.mu.Unlock()
	return c.Rebuild()
}

// Rebuild 按当前树重建索引。
func (c *Collection) Rebuild() error {
	return c.db.Rebuild(c.nodes())
}

// nodes 把 explorer 的树拍平成索引节点。uid 来自文件 meta（没有就跳过 —— 由
// ensureUID 在真正需要时补写，重建索引不该改文件）。
func (c *Collection) nodes() []index.Node {
	out := make([]index.Node, 0, len(c.ex.Entries)+len(c.ex.Folders))
	for _, folder := range c.ex.Folders {
		uid := folderUID(c.Dir, folder.Dir)
		if uid == "" {
			continue
		}
		out = append(out, index.Node{
			UID: uid, Type: "folder", Path: folder.Dir, Title: folder.Name,
			// 分组没有文件内容，用「名字 + 路径」当摘要：改名/挪位置都会让它变脏，
			// 这是推送需要的信号。留空会让 isDirty 恒真、每轮都重推。
			Hash: ContentHash([]byte(folder.Name + "|" + folder.Dir)),
		})
	}
	// 字段字典：一条一个节点，都挂在 field_mappings.yml 这个文件上。
	for _, fm := range listFieldMappings(c.Dir) {
		if fm.UID == "" {
			continue
		}
		out = append(out, index.Node{
			UID: fm.UID, Type: "field_mapping", Path: explorer.FieldMappingFile,
			Title: fm.Field, Hash: ContentHash([]byte(fm.Field + "|" + fm.Type + "|" + fm.Description)),
		})
	}
	// 环境与变量：环境一个节点，变量各自一个节点（协议里它们是两类条目）。
	// uid 都来自环境文件；老集合还没写过 uid 时这里收不进索引 —— 先跑一次「补 uid」
	// 才会开始同步它们（缺失时跳过，不阻断其它条目）。
	for _, name := range listEnvNames(c.Dir) {
		file, err := explorer.LoadEnvFile(c.Dir, name)
		if err != nil {
			continue
		}
		envPath := "environments/" + name + ".yml"
		envHash := ContentHash([]byte(name))
		if file.UID != "" {
			out = append(out, index.Node{
				UID: file.UID, Type: "variable_env", Path: envPath, Title: name, Hash: envHash,
			})
		}
		for _, v := range file.Vars {
			if v.UID == "" {
				continue
			}
			out = append(out, index.Node{
				UID: v.UID, Type: "variable", Path: envPath, Title: v.Name, Hash: VarHash(v),
			})
		}
	}
	for _, entry := range c.ex.Entries {
		// 示例：没有稳定 uid，用相对路径当身份（协议里 example 按 uid 走，路径改名会让它
		// 变成新条目 —— 接受这个代价，示例改名很少见）。
		if entry.Kind == explorer.KindHTTP {
			for _, example := range explorer.Examples(c.Dir, entry.File) {
				out = append(out, index.Node{
					UID: example.File, Type: "example", Path: example.File,
					Title: example.Name, Hash: ContentHash([]byte(example.Body)),
				})
			}
		}
		uid := entryUID(entry)
		if uid == "" {
			continue
		}
		node := index.Node{
			UID: uid, Type: "request", Path: entry.File,
			Title: entry.Name, Method: entry.Method, URL: entry.URL,
			Hash: c.FileHashOf(entry.File),
		}
		if entry.Kind == explorer.KindDoc {
			node.Type = "doc"
		}
		out = append(out, node)
	}
	return out
}

// entryUID 取条目的 uid：请求读 meta.uid，文档用 explorer 已解析的 UID。
func entryUID(entry *explorer.Entry) string {
	if entry.UID != "" {
		return entry.UID
	}
	if entry.Payload != nil {
		return entry.Payload.Meta.UID
	}
	return ""
}

// folderUID 读 folder.yml 里登记的 uid；没有返回空（由 ensure* 补写）。
func folderUID(collectionDir, dir string) string {
	if dir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(collectionDir, dir, "folder.yml"))
	if err != nil {
		return ""
	}
	var file collection.FolderFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return ""
	}
	return file.Meta.UID
}

// ---- 查找与索引维护 ----

// nodeOf 按 uid 取索引节点。
func (c *Collection) nodeOf(uid string) (index.Node, error) {
	node, ok, err := c.db.Get(uid)
	if err != nil {
		return index.Node{}, err
	}
	if !ok {
		return index.Node{}, ErrNotFound
	}
	return node, nil
}

// entryByPath 在已加载的树里按相对路径找条目。
func (c *Collection) entryByPath(path string) (*explorer.Entry, error) {
	for _, entry := range c.ex.Entries {
		if entry.File == path {
			return entry, nil
		}
	}
	return nil, ErrNotFound
}

// FileHashOf 是文件内容摘要（同步脏检测的输入）。文件不在时返回空串。
func (c *Collection) FileHashOf(rel string) string {
	data, err := os.ReadFile(filepath.Join(c.Dir, rel))
	if err != nil {
		return ""
	}
	return ContentHash(data)
}

// MarkSynced 记下「这个 uid 已按 hash 同步到 baseRev」。
func (c *Collection) MarkSynced(uid, hash string, baseRev int64) error {
	return c.db.MarkSynced(uid, hash, baseRev)
}

// DirtyNodes 是自上次同步后内容变了的节点。
func (c *Collection) DirtyNodes() ([]index.Node, error) {
	return c.db.Dirty()
}

// Info 是集合概要（engine 只用名字）。
type CollectionInfo struct {
	Name string
	Dir  string
}

// Info 返回集合概要。
func (c *Collection) Info() (*CollectionInfo, error) {
	return &CollectionInfo{Name: c.ex.Name, Dir: c.Dir}, nil
}

// ---- 请求 ----

// ReadRequest 按 uid 读请求。返回的文件结构里 meta 带 uid/baseRev。
func (c *Collection) ReadRequest(uid string) (*Request, error) {
	node, err := c.nodeOf(uid)
	if err != nil {
		return nil, err
	}
	entry, err := c.entryByPath(node.Path)
	if err != nil {
		return nil, err
	}
	if entry.Payload == nil {
		return nil, ErrNotFound
	}
	return RequestFromFile(entry.Payload, entry.File), nil
}

// SaveRequest 保存请求（落盘 + 刷新索引里这行的 hash/标题）。
func (c *Collection) SaveRequest(r *Request) error {
	if r == nil {
		return fmt.Errorf("请求为空")
	}
	path := c.pathOfUID(r.Meta.UID)
	if path == "" {
		return fmt.Errorf("请求不在索引里（uid=%s），先 CreateRequestWithUID", r.Meta.UID)
	}
	if err := explorer.SaveRequest(c.Dir, path, r.ToFile()); err != nil {
		return err
	}
	// Reload 而不是 Rebuild：Rebuild 只重算索引，c.ex 里那条 entry 的内容还是旧的。
	return c.Reload()
}

// CreateRequestWithUID 新建请求并写入 uid。
func (c *Collection) CreateRequestWithUID(folder, name, method, uid string) (*Request, error) {
	if uid == "" {
		uid = NewUID()
	}
	rel, err := explorer.CreateRequest(c.Dir, folder, name, method, "")
	if err != nil {
		return nil, err
	}
	// 新建后必须重扫：Rebuild 用的是打开时那份树，新文件不在里面。
	if err := c.Reload(); err != nil {
		return nil, err
	}
	entry, err := c.entryByPath(rel)
	if err != nil || entry.Payload == nil {
		return nil, fmt.Errorf("新建后读不回 %s", rel)
	}
	file := entry.Payload
	file.Meta.UID = uid
	if err := explorer.SaveRequest(c.Dir, rel, file); err != nil {
		return nil, err
	}
	if err := c.Rebuild(); err != nil {
		return nil, err
	}
	return RequestFromFile(file, rel), nil
}

// RenameRequest 改名（按 uid 定位）。
func (c *Collection) RenameRequest(uid, name string) error {
	node, err := c.nodeOf(uid)
	if err != nil {
		return err
	}
	entry, err := c.entryByPath(node.Path)
	if err != nil {
		return err
	}
	if err := explorer.RenameEntry(c.Dir, entry, name); err != nil {
		return err
	}
	return c.Rebuild()
}

// MoveRequest 移动到另一个分组。
func (c *Collection) MoveRequest(uid, destFolder string) error {
	node, err := c.nodeOf(uid)
	if err != nil {
		return err
	}
	entry, err := c.entryByPath(node.Path)
	if err != nil {
		return err
	}
	if _, err := explorer.MoveEntryTo(c.Dir, c.Dir, entry, destFolder); err != nil {
		return err
	}
	return c.Rebuild()
}

// DeleteRequest 把请求移进回收站。
func (c *Collection) DeleteRequest(uid string) error {
	node, err := c.nodeOf(uid)
	if err != nil {
		return err
	}
	entry, err := c.entryByPath(node.Path)
	if err != nil {
		return err
	}
	if err := explorer.TrashEntry(c.Dir, entry); err != nil {
		return err
	}
	if err := c.db.Delete(uid); err != nil {
		return err
	}
	return c.Rebuild()
}

// ---- 文档 ----

// DocEntry 是 engine 眼里的文档条目。
type DocEntry struct {
	UID     string
	Name    string
	File    string // 相对集合根
	Path    string // 与 File 同值：engine 沿用 Wails 的字段名
	Icon    string // 文档图标（frontmatter 里可选）
	Content string
	Front   string // 原始 frontmatter（含 ---）
	Seq     int
}

// ReadDoc 按 uid 读文档。
func (c *Collection) ReadDoc(uid string) (*DocEntry, error) {
	node, err := c.nodeOf(uid)
	if err != nil {
		return nil, err
	}
	for _, entry := range c.ex.Entries {
		if entry.File != node.Path || entry.Kind != explorer.KindDoc {
			continue
		}
		return &DocEntry{
			UID: uid, Name: entry.Name, File: entry.File, Path: entry.File,
			Content: entry.Content, Front: entry.Front, Seq: entry.Seq,
		}, nil
	}
	return nil, ErrNotFound
}

// SaveDoc 保存文档正文（frontmatter 原样带回）。
func (c *Collection) SaveDoc(d *DocEntry) error {
	if d == nil {
		return fmt.Errorf("文档为空")
	}
	return explorer.SaveDoc(c.Dir, d.File, d.Front, d.Content)
}

// ListDocs 列出全部文档。
func (c *Collection) ListDocs() ([]*DocEntry, error) {
	out := make([]*DocEntry, 0, 8)
	for _, entry := range c.ex.Entries {
		if entry.Kind != explorer.KindDoc {
			continue
		}
		out = append(out, &DocEntry{
			UID: entry.UID, Name: entry.Name, File: entry.File, Path: entry.File,
			Content: entry.Content, Front: entry.Front, Seq: entry.Seq,
		})
	}
	return out, nil
}

// CreateDoc 新建文档。
func (c *Collection) CreateDoc(name, uid, folder string) (*DocEntry, error) {
	// 同步是在本地重建服务端条目：CreateDoc 本身不建目录，docs/ 由这里显式准备。
	if err := os.MkdirAll(filepath.Join(c.Dir, explorer.DefaultDocFolder), 0o755); err != nil {
		return nil, fmt.Errorf("创建 docs 目录: %w", err)
	}
	rel, err := explorer.CreateDoc(c.Dir, name)
	if err != nil {
		return nil, err
	}
	// 新建后先重扫：entryByPath 查的是 c.ex 这棵树，新文件不在里面。
	if err := c.Reload(); err != nil {
		return nil, err
	}
	entry, err := c.entryByPath(rel)
	if err != nil {
		return nil, err
	}
	out := &DocEntry{UID: uid, Name: entry.Name, File: rel, Content: entry.Content, Front: entry.Front}
	_ = c.Rebuild()
	if folder != "" {
		// 目标分组与新建位置不同时搬一下（engine 拉取时会带 folder）。
		if _, err := explorer.MoveEntryTo(c.Dir, c.Dir, entry, folder); err != nil {
			return out, err
		}
		_ = c.Rebuild()
	}
	return out, nil
}

// DeleteDoc 把文档移进回收站。
func (c *Collection) DeleteDoc(uid string) error {
	node, err := c.nodeOf(uid)
	if err != nil {
		return err
	}
	for _, entry := range c.ex.Entries {
		if entry.File == node.Path && entry.Kind == explorer.KindDoc {
			if err := explorer.TrashEntry(c.Dir, entry); err != nil {
				return err
			}
			_ = c.db.Delete(uid)
			return c.Rebuild()
		}
	}
	return ErrNotFound
}

// ---- 环境 ----

// SaveEnv 保存环境（变量整份覆盖）。
func (c *Collection) SaveEnv(env Env) error {
	if strings.TrimSpace(env.Name) == "" {
		return fmt.Errorf("环境名为空")
	}
	if err := explorer.SaveEnvAll(c.Dir, env.Name, env.Vars); err != nil {
		return err
	}
	if err := c.Reload(); err != nil {
		return err
	}
	// 注意：这里只写变量，不回写环境主文件的 uid —— explorer 目前只暴露
	// 「按变量整份覆盖」（SaveEnvAll），没有整份写回的入口。环境 uid 由拉取端
	// 在首次见到新环境时写入，之后保持不变；缺 uid 时按环境名当身份（rename 会变）。
	return nil
}

// ListEnvs 列出全部环境。
func (c *Collection) ListEnvs() ([]Env, error) {
	names, err := explorer.ListEnvs(c.Dir)
	if err != nil {
		return nil, err
	}
	out := make([]Env, 0, len(names))
	for _, name := range names {
		file, err := explorer.LoadEnvFile(c.Dir, name)
		if err != nil {
			continue
		}
		out = append(out, EnvFromFile(file))
	}
	return out, nil
}

// RenameEnv 环境改名。expectHash 非空且与当前不符时返回错误（防覆盖别人的改动）。
func (c *Collection) RenameEnv(oldName, newName, expectHash string) error {
	if expectHash != "" {
		file, err := explorer.LoadEnvFile(c.Dir, oldName)
		if err != nil {
			return err
		}
		if got := EnvHash(file.Info.Name); got != expectHash {
			return fmt.Errorf("环境 %q 已被改动，跳过改名", oldName)
		}
	}
	return explorer.RenameEnv(c.Dir, oldName, newName)
}

// DeleteEnv 删除环境。
func (c *Collection) DeleteEnv(name string) error {
	return explorer.DeleteEnv(c.Dir, name)
}

// SetDefaults 写集合默认值。
func (c *Collection) SetDefaults(d *collection.Defaults) error {
	if d == nil {
		return nil
	}
	return explorer.SaveDefaults(c.Dir, *d)
}

// ---- 分组 ----

// CreateFolderWithUID 新建分组并登记 uid。
func (c *Collection) CreateFolderWithUID(parent, name, uid string) error {
	dir, err := explorer.CreateFolder(c.Dir, parent, name)
	if err != nil {
		return err
	}
	if uid != "" {
		if err := setFolderUID(c.Dir, dir, uid); err != nil {
			return err
		}
	}
	return c.Reload()
}

// RenameFolder 分组改名。
func (c *Collection) RenameFolder(uid, name string) error {
	node, err := c.nodeOf(uid)
	if err != nil {
		return err
	}
	for _, folder := range c.ex.Folders {
		if folder.Dir == node.Path {
			if err := explorer.RenameFolder(c.Dir, folder, name); err != nil {
				return err
			}
			return c.Rebuild()
		}
	}
	return ErrNotFound
}

// MoveFolder 移动分组到另一个父目录。
func (c *Collection) MoveFolder(uid, destParent string) error {
	node, err := c.nodeOf(uid)
	if err != nil {
		return err
	}
	base := filepath.Base(node.Path)
	target := base
	if destParent != "" {
		target = destParent + "/" + base
	}
	if target == node.Path {
		return nil
	}
	if err := c.moveDir(node.Path, target); err != nil {
		return err
	}
	return c.Rebuild()
}

// setFolderUID 把 uid 写进分组描述文件（folder.yml 的 meta.uid）。
func setFolderUID(collectionDir, dir, uid string) error {
	path := filepath.Join(collectionDir, dir, "folder.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var file collection.FolderFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return err
	}
	file.Meta.UID = uid
	out, err := yaml.Marshal(file)
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}

// moveDir 在集合内移动目录（分组移动）。目标已存在时报错，不偷偷合并。
func (c *Collection) moveDir(from, to string) error {
	src := filepath.Join(c.Dir, from)
	dst := filepath.Join(c.Dir, to)
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("目标分组 %q 已存在", to)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.Rename(src, dst)
}

// ---- 待推送删除（tombstone） ----

// LoadPendingDeletes 读待推送的删除队列。
func (c *Collection) LoadPendingDeletes() []PendingDelete {
	path := filepath.Join(c.Dir, syncDirName, "pending-deletes.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []PendingDelete
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

// RemovePendingDeletes 从队列里删掉已推送成功的项。
func (c *Collection) RemovePendingDeletes(done []PendingDelete) error {
	if len(done) == 0 {
		return nil
	}
	drop := make(map[string]bool, len(done))
	for _, item := range done {
		drop[item.UID] = true
	}
	kept := make([]PendingDelete, 0, len(done))
	for _, item := range c.LoadPendingDeletes() {
		if !drop[item.UID] {
			kept = append(kept, item)
		}
	}
	path := filepath.Join(c.Dir, syncDirName, "pending-deletes.json")
	if len(kept) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// AddPendingDelete 记一条待推送删除（本地删了但还没告诉服务端）。
func (c *Collection) AddPendingDelete(item PendingDelete) error {
	list := c.LoadPendingDeletes()
	for _, existing := range list {
		if existing.UID == item.UID {
			return nil
		}
	}
	list = append(list, item)
	path := filepath.Join(c.Dir, syncDirName, "pending-deletes.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// ---- 冲突副本 ----

// SaveConflictCopy 把本地版本另存一份「冲突副本」，返回副本的相对路径。
func (c *Collection) SaveConflictCopy(r *Request, serverRev int64, serverPayload []byte) (string, error) {
	if r == nil {
		return "", fmt.Errorf("请求为空")
	}
	path := c.pathOfUID(r.Meta.UID)
	if path == "" {
		return "", fmt.Errorf("请求不在索引里")
	}
	name := conflictName(path, serverRev)
	return c.SaveConflictSnapshot("request", r.Meta.UID, name, path, nil, string(serverPayload), serverRev)
}

// SaveConflictSnapshot 把「本地内容」写进冲突副本文档，返回相对路径。
// kind 只影响文件名前缀，便于用户辨认是哪类条目冲突。
func (c *Collection) SaveConflictSnapshot(kind, uid, name, rel string, local []byte, remote string, serverRev int64) (string, error) {
	dir := filepath.Join(c.Dir, syncDirName, "conflicts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	stamp := time.Now().Format("20060102-150405")
	fileName := fmt.Sprintf("%s-%s-%d-%s.md", kind, sanitizeFile(name), serverRev, stamp)
	full := filepath.Join(dir, fileName)

	var b strings.Builder
	b.WriteString("# 同步冲突副本\n\n")
	fmt.Fprintf(&b, "- 条目：%s（uid %s）\n", name, uid)
	fmt.Fprintf(&b, "- 本地路径：%s\n", rel)
	if serverRev > 0 {
		fmt.Fprintf(&b, "- 服务端版本：%d\n", serverRev)
	}
	b.WriteString("\n## 本地内容\n\n```\n")
	if local != nil {
		b.Write(local)
	}
	b.WriteString("\n```\n")
	if remote != "" {
		b.WriteString("\n## 服务端内容\n\n```\n")
		b.WriteString(remote)
		b.WriteString("\n```\n")
	}
	if err := os.WriteFile(full, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return filepath.ToSlash(filepath.Join(syncDirName, "conflicts", fileName)), nil
}

// conflictName 拼冲突副本的显示名。
func conflictName(rel string, serverRev int64) string {
	base := strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
	if serverRev > 0 {
		return fmt.Sprintf("%s-冲突-%d", base, serverRev)
	}
	return base + "-冲突"
}

// sanitizeFile 去掉文件名里不安全的字符。
func sanitizeFile(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", " ", "-")
	return replacer.Replace(strings.TrimSpace(name))
}

// ---- 响应示例 ----

// ResponseExample 是 engine 眼里的响应示例（只同步名/状态/正文/序号）。
type ResponseExample struct {
	UID         string
	Path        string // 与 File 同值：engine 沿用 Wails 的字段名
	APIUID      string
	Name        string
	File        string
	Sample      string
	Status      int
	ContentType string
	Seq         int
}

// ListAllResponseExamples 列出所有请求下的示例。
func (c *Collection) ListAllResponseExamples() ([]*ResponseExample, error) {
	out := make([]*ResponseExample, 0, 16)
	for _, entry := range c.ex.Entries {
		if entry.Kind != explorer.KindHTTP {
			continue
		}
		apiUID := entryUID(entry)
		for _, example := range explorer.Examples(c.Dir, entry.File) {
			out = append(out, &ResponseExample{
				APIUID: apiUID, Name: example.Name, File: example.File, Path: example.File,
				Sample: example.Body, Status: example.Status, Seq: example.Seq,
			})
		}
	}
	return out, nil
}

// UpsertResponseExampleFile 写入一个示例文件（engine 拉取示例时用）。
func (c *Collection) UpsertResponseExampleFile(ex *ResponseExample) (string, error) {
	if ex == nil || ex.APIUID == "" {
		return "", fmt.Errorf("示例缺少所属请求")
	}
	node, err := c.nodeOf(ex.APIUID)
	if err != nil {
		return "", err
	}
	saved, err := explorer.SaveExample(c.Dir, node.Path, explorer.Example{
		Name: ex.Name, Status: ex.Status, Body: ex.Sample, Seq: ex.Seq,
	})
	if err != nil {
		return "", err
	}
	return saved, nil
}

// DeleteResponseExampleByUID 删除示例。viva 的示例按文件路径定位，这里按名反查。
func (c *Collection) DeleteResponseExampleByUID(uid string) error {
	for _, entry := range c.ex.Entries {
		if entry.Kind != explorer.KindHTTP {
			continue
		}
		for _, example := range explorer.Examples(c.Dir, entry.File) {
			if example.File == uid {
				return explorer.DeleteExample(c.Dir, example.File)
			}
		}
	}
	return ErrNotFound
}

// ---- 资源（转发 explorer 的内容寻址存取） ----

// HasAsset 资源是否已在本地。
func (c *Collection) HasAsset(hash string) bool { return c.ex.HasAsset(hash) }

// SaveAsset 按内容寻址保存资源，返回 hash。
func (c *Collection) SaveAsset(hash string, data []byte) (string, error) {
	return c.ex.SaveAsset(hash, data)
}

// AssetPath 资源的本地路径。
func (c *Collection) AssetPath(hash string) string { return c.ex.AssetPath(hash) }

// RemoveFolder 把分组（含其中内容）移进回收站。
func (c *Collection) RemoveFolder(dir string) error {
	for _, folder := range c.ex.Folders {
		if folder.Dir == dir {
			if err := explorer.TrashFolder(c.Dir, folder); err != nil {
				return err
			}
			return c.Rebuild()
		}
	}
	return ErrNotFound
}

// ---- 明确不支持（viva 没有这些功能） ----

// UpsertGlobal 全局变量：viva 没有全局变量功能。
func (c *Collection) UpsertGlobal(v Var) (Var, error) { return Var{}, ErrUnsupported }

// ---- 字段字典（项目级单文件 field_mappings.yml） ----

// ListFieldMappings 读字段字典。
func (c *Collection) ListFieldMappings() ([]FieldMapping, error) {
	items, err := explorer.ListFieldMappings(c.Dir)
	if err != nil {
		return nil, err
	}
	out := make([]FieldMapping, 0, len(items))
	for _, item := range items {
		out = append(out, FieldMapping{UID: item.UID, Request: item.Field, Mappings: map[string]string{
			"type": item.Type, "description": item.Description,
		}})
	}
	return out, nil
}

// SaveFieldMappings 整份写回字段字典。
func (c *Collection) SaveFieldMappings(list []FieldMapping) error {
	items := make([]explorer.FieldMapping, 0, len(list))
	for _, fm := range list {
		items = append(items, explorer.FieldMapping{
			UID: fm.UID, Field: fm.Request,
			Type: fm.Mappings["type"], Description: fm.Mappings["description"],
		})
	}
	if err := explorer.SaveFieldMappings(c.Dir, items); err != nil {
		return err
	}
	return c.Reload()
}

// DeleteFieldMapping 按 uid 删一条。
func (c *Collection) DeleteFieldMapping(uid string) error {
	if err := explorer.DeleteFieldMapping(c.Dir, uid); err != nil {
		return err
	}
	return c.Reload()
}

// ---- 内部工具 ----

// pathOfUID 由 uid 反查相对路径。
func (c *Collection) pathOfUID(uid string) string {
	node, err := c.nodeOf(uid)
	if err != nil {
		return ""
	}
	return node.Path
}

// sortedUIDs 只用于测试与日志：按 uid 排序，便于比对。
func (c *Collection) sortedUIDs() []string {
	nodes, err := c.db.List()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(nodes))
	for _, node := range nodes {
		out = append(out, node.UID)
	}
	sort.Strings(out)
	return out
}

// listFieldMappings 是 explorer 读取的薄包装（字段字典文件不存在时返回空）。
func listFieldMappings(collectionDir string) []explorer.FieldMapping {
	items, err := explorer.ListFieldMappings(collectionDir)
	if err != nil {
		return nil
	}
	return items
}

// listEnvNames 列出集合里的环境名（environments/*.yml）。
func listEnvNames(collectionDir string) []string {
	names, err := explorer.ListEnvs(collectionDir)
	if err != nil {
		return nil
	}
	return names
}

// explorerEnvByName 取某个环境现有的变量列表（环境条目与变量条目的合并基础）。
// 环境不存在时返回空列表与 nil —— 合并逻辑会把第一只变量当成新建。
func explorerEnvByName(c *Collection, name string) ([]Var, error) {
	file, err := explorer.LoadEnvFile(c.Dir, name)
	if err != nil {
		return nil, err
	}
	return file.Vars, nil
}

// SyncLogFileName 是同步日志（每次一轮一行摘要，保留最近若干行）。
const SyncLogFileName = "sync.log"

// AppendSyncLog 追加一行日志；超过 maxSyncLogLines 行时从头裁剪，避免无限增长。
func (c *Collection) AppendSyncLog(line string) error {
	path := filepath.Join(c.Dir, syncDirName, SyncLogFileName)
	lines := make([]string, 0, 64)
	if data, err := os.ReadFile(path); err == nil {
		for _, existing := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(existing) != "" {
				lines = append(lines, existing)
			}
		}
	}
	lines = append(lines, line)
	const maxSyncLogLines = 500
	if len(lines) > maxSyncLogLines {
		lines = lines[len(lines)-maxSyncLogLines:]
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// SyncLogTail 读最后 n 行日志（界面上展示最近的同步历史）。
func (c *Collection) SyncLogTail(n int) []string {
	path := filepath.Join(c.Dir, syncDirName, SyncLogFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := make([]string, 0, n)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	// 最新的在前
	for left, right := 0, len(lines)-1; left < right; left, right = left+1, right-1 {
		lines[left], lines[right] = lines[right], lines[left]
	}
	return lines
}
