// Package syncengine 是把 Wails 版的同步引擎移植到 viva 的适配层与引擎本体。
//
// 为什么要 adapter：Wails 的 engine.go 直接调用它自己的 internal/collection（18715 行），
// viva 的对应实现是 internal/explorer + 共享库 share/collection，两边的类型与函数名不同。
// 这里用「中间结构 + 转换」把差异收在一处，engine 的逻辑就能基本原样搬过来。
//
// 落点分三类：
//  1. 共享库已有的类型 → 直接 type alias（EnvVar、RequestFile、Node 等）
//  2. 两边表示不同但语义一致的 → 定义中间结构 + 双向转换（Env 的 Name 在 share 里是 Info.Name）
//  3. 只有 Wails 侧才有的纯函数 → 原样搬实现（图片嗅探、hash 校验、URL 生成）
package syncengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"

	"fmt"

	"github.com/google/uuid"
	collection "github.com/leihenshang/api-doc-go-share/collection"
	syncapi "github.com/leihenshang/api-doc-go-share/syncapi"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/index"
)

// ---- 第一类：共享库已有，直接别名 ----

// Var 是环境变量。共享库的 EnvVar 已经带 UID（同步用的 ext_uid）与 Secret 标记。
type Var = collection.EnvVar

// Request 是 engine 眼里的请求：**扁平的领域模型**（Name/URL/Path 都在顶层）。
//
// Wails 版的 engine 到处是 `req.Name` / `req.URL` / `req.Path`，而 viva 的文件结构是嵌套的
// （Info.Name / HTTP.URL，且没有 Path 字段）—— 与其改 engine 的几十处访问，不如在这里
// 保持它习惯的形状，读写时与 RequestFile 互转（Env 用的是同一套办法）。
type Request struct {
	UID      string
	Path     string // 相对集合根
	Name     string
	Method   string
	URL      string
	Seq      int
	Docs     string
	Summary  string
	Headers  []collection.KV
	Params   []collection.KV
	Body     collection.Body
	Auth     *collection.Auth
	Settings *collection.RequestSettings
	Meta     collection.FileMeta
	Extra    map[string]any
}

// RequestFromFile 把文件结构 + 相对路径转成扁平模型。
func RequestFromFile(file *collection.RequestFile, path string) *Request {
	if file == nil {
		return nil
	}
	return &Request{
		UID: file.Meta.UID, Path: path,
		Name: file.Info.Name, Seq: file.Info.Seq,
		Method: file.HTTP.Method, URL: file.HTTP.URL,
		Docs: file.Docs, Summary: file.Summary,
		Headers: file.HTTP.Headers, Params: file.HTTP.Params,
		Body: file.HTTP.Body, Auth: file.HTTP.Auth,
		Settings: file.Settings, Meta: file.Meta, Extra: file.Extra,
	}
}

// ToFile 转回文件结构（保留 uids / baseRev / 未知顶层字段）。
func (r *Request) ToFile() *collection.RequestFile {
	if r == nil {
		return nil
	}
	file := &collection.RequestFile{}
	file.Info.Name = r.Name
	file.Info.Seq = r.Seq
	file.Meta = r.Meta
	file.Meta.UID = r.UID
	file.Docs = r.Docs
	file.Summary = r.Summary
	file.HTTP.Method = r.Method
	file.HTTP.URL = r.URL
	file.HTTP.Headers = r.Headers
	file.HTTP.Params = r.Params
	file.HTTP.Body = r.Body
	file.HTTP.Auth = r.Auth
	file.Settings = r.Settings
	file.Extra = r.Extra
	return file
}

// Node 是索引里的一条，直接复用 internal/index 的结构（它的字段就是同步需要的全部）。
type Node = index.Node

// ---- 第二类：表示不同，用中间结构 + 转换 ----

// Env 是环境。Wails 版把名字放在顶层，共享库放在 info.name；
// engine 里大量 `env.Name` 的访问，所以这里保持 Wails 的形状，读写时转换。
type Env struct {
	UID  string `json:"uid,omitempty"`
	Name string `json:"name"`
	Vars []Var  `json:"vars"`
}

// EnvFromFile 把共享库的环境文件转成中间结构。
func EnvFromFile(file *collection.EnvFile) Env {
	if file == nil {
		return Env{}
	}
	return Env{UID: file.UID, Name: file.Info.Name, Vars: file.Vars}
}

// EnvToFile 转回共享库的结构（保留 Extra：整份重写时未知顶层字段要原样带回）。
func EnvToFile(env Env, extra map[string]any) *collection.EnvFile {
	file := &collection.EnvFile{UID: env.UID, Vars: env.Vars, Extra: extra}
	file.Info.Name = env.Name
	return file
}

// PendingDelete 是本地待推送的删除事件（tombstone）。uid 为空表示老数据没有 uid，
// 只能按路径删。
type PendingDelete struct {
	UID  string
	Type string // group | api | doc | var_env | variable | field_mapping
	Path string
}

// FieldMapping 是字段映射（请求体字段 → 文档字段）。同步按 uid 走，内容只用于 hash。
type FieldMapping struct {
	UID      string
	Request  string
	Mappings map[string]string
}

// ---- 第三类：Wails 侧的纯函数，原样搬 ----

const (
	// MaxDocImageBytes 单张文档图片上限（与服务端上传上限、前端提示同一数值）。
	MaxDocImageBytes = 5 << 20
	// DocAssetURLPrefix 文档图片的只读 URL 前缀。
	// 刻意不用 /assets：那是前端构建产物目录，会互相覆盖。
	DocAssetURLPrefix = "/doc-assets/"
)

// SniffImageMime 按文件头识别允许的图片类型；不认识返回空串。
// 只放行位图：SVG 能在同源页面执行脚本，绝不按图片放行。
func SniffImageMime(data []byte) string {
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "image/jpeg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// ValidAssetHash 判断是不是本项目生成的内容寻址文件名。
// 同时挡路径穿越：只允许 64 位小写 hex。
func ValidAssetHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	for i := 0; i < len(hash); i++ {
		ch := hash[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// DocAssetURL 由内容 hash 生成 Markdown 里引用的 URL。
func DocAssetURL(hash string) string { return DocAssetURLPrefix + hash }

// ContentHash 按内容算 sha256（小写 hex），文档图片与字段映射的 dirty 判定都用它。
func ContentHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ExampleDirForPath 是请求文件对应的示例目录名：同名 .examples 目录。
//
//	users/login.yml → users/login.examples
func ExampleDirForPath(reqPath string) string {
	reqPath = strings.TrimSpace(reqPath)
	if reqPath == "" {
		return ""
	}
	if i := strings.LastIndexAny(reqPath, `/\`); i >= 0 {
		return reqPath[:i+1] + strings.TrimSuffix(reqPath[i+1:], ".yml") + ".examples"
	}
	return strings.TrimSuffix(reqPath, ".yml") + ".examples"
}

// FieldMappingHash 是字段映射的内容 hash，用于判断是否需要推送。
func FieldMappingHash(fm FieldMapping) string {
	keys := make([]string, 0, len(fm.Mappings))
	for k := range fm.Mappings {
		keys = append(keys, k+"="+fm.Mappings[k])
	}
	// 排序后拼：map 遍历顺序随机，不排序会导致同一份内容算出不同 hash。
	sortStrings(keys)
	return ContentHash([]byte(strings.Join(keys, "\n")))
}

// ConflictKindExample 是响应示例类冲突的标记。
const ConflictKindExample = "example"

// ConflictKindDoc 是文档类冲突的标记。
const ConflictKindDoc = "doc"

// ConflictKindEnv 是环境类冲突的标记（服务端返回 conflict 时用于生成冲突副本名）。
const ConflictKindEnv = "env"

// sortStrings 是插入排序：字段映射的 key 通常个位数，省一次 sort 包的分配。
func sortStrings(items []string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j] < items[j-1]; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// ---- syncapi 契约类型：engine 里直接用这些名字 ----

type (
	Meta     = syncapi.Meta
	State    = syncapi.State
	Item     = syncapi.Item
	Changes  = syncapi.Changes
	Snapshot = syncapi.Snapshot
	Op       = syncapi.Op
	OpResult = syncapi.OpResult
	PushReq  = syncapi.PushReq
	PushResp = syncapi.PushResp
	Payload  = syncapi.Payload
)

// NewUID 生成条目身份（UUID v4）。新建条目时要写进文件 meta.uid。
func NewUID() string { return uuid.NewString() }

// ---- 任务 3：把 explorer 的包级函数包成 engine 需要的形状 ----

// SaveDefaults 写集合的默认值（engine 的 defaults.go 用）。
// viva 的 explorer 是包级函数 + 目录参数，Wails 版是集合对象的方法，这里转一次。
func SaveDefaults(col *explorer.Collection, def collection.Defaults) error {
	if col == nil {
		return fmt.Errorf("集合未打开")
	}
	return explorer.SaveDefaults(col.Dir, def)
}

// ---- 任务 5：从 Markdown 提取图片 URL ----

// DocImageURLs 提取文档正文里的图片地址（Markdown ![]() 与 HTML <img src>）。
// 两种写法都要覆盖，否则 HTML 图片既不会被离线镜像，也不会在同步时本地化/服务端化。
func DocImageURLs(content string) []string {
	var out []string
	for _, m := range imageURLPattern.FindAllStringSubmatch(content, -1) {
		u := m[1]
		if u == "" && len(m) > 2 {
			u = m[2]
		}
		u = strings.TrimSpace(u)
		// 去掉可选的 <…> 包裹：后面的下载/改写都按纯 URL 匹配。
		if strings.HasPrefix(u, "<") {
			if i := strings.Index(u, ">"); i > 0 {
				u = u[1:i]
			}
		}
		// 去掉 "title"：Markdown 允许 ![a](url "标题")，不裁掉会整条匹配失败。
		if i := strings.IndexAny(u, " \t\n"); i > 0 {
			u = u[:i]
		}
		if u != "" {
			out = append(out, u)
		}
	}
	return out
}

// imageURLPattern 匹配 Markdown 的 ![](...) 与 HTML 的 <img src="...">。
var imageURLPattern = regexp.MustCompile(`!\[[^\]]*\]\(([^)]+)\)|<img[^>]+src=["']([^"']+)["']`)

// ---- 任务 7：请求 extra 的序列化（服务端 SyncPayload.extra 的取值） ----

// 服务端认识的 extra 键（S11 契约）。值一律输出：空串表示清空，键缺失表示不改 ——
// 「本地删掉的字段服务端也要删掉」靠的是**始终给出这些键**，而不是靠省略。
const (
	extraKeyDesc      = "desc"
	extraKeySummary   = "summary"
	extraKeyHeaders   = "headers"
	extraKeyParams    = "params"
	extraKeyRetType   = "retType"
	extraKeyRetParams = "retParams"
	extraKeyRetSample = "retSample"
	// viva 自有键：服务端当不透明 JSON 存（Payload.Extra 是 string），Web 端不解析。
	extraKeyBodyType   = "bodyType"
	extraKeyBody       = "body"
	extraKeyBodyForm   = "bodyForm"
	extraKeyBodyFields = "bodyFields"
	extraKeyBodyDescs  = "bodyDescs"
	extraKeyAuth       = "auth"
	extraKeySettings   = "settings"
)

// SyncExtra 把请求的可同步字段聚合成 extra JSON。
//
// 与 Wails 版的差别：那边从客户端领域模型取十来个字段（含响应文档、脚本、断言），
// viva 的 RequestFile 只有 HTTP 块 + Extra，所以「收不到的」一律原样从 r.Extra 合并，
// 保证脚本 / 断言 / 响应文档这类 viva 存在 Extra 里的内容不丢。
func SyncExtra(r *Request) string {
	if r == nil {
		return ""
	}
	extra := map[string]any{
		extraKeyDesc:       r.Docs,
		extraKeySummary:    r.Summary,
		extraKeyHeaders:    marshalKVList(r.Headers),
		extraKeyParams:     marshalKVList(r.Params),
		extraKeyRetType:    "",
		extraKeyRetParams:  "",
		extraKeyRetSample:  "",
		extraKeyBodyType:   r.Body.Type,
		extraKeyBody:       r.Body.Raw,
		extraKeyBodyForm:   r.Body.Form,
		extraKeyBodyDescs:  r.Body.Descs,
		extraKeyBodyFields: r.Body.Fields,
		extraKeyAuth:       r.Auth,
		extraKeySettings:   r.Settings,
	}
	// r.Extra 里是 viva 保留的未知/扩展字段（脚本、断言、响应文档…）：
	// 只补契约里没有的键，避免覆盖上面算好的值。
	for key, value := range r.Extra {
		if _, exists := extra[key]; !exists {
			extra[key] = value
		}
	}
	raw, err := json.Marshal(extra)
	if err != nil {
		return ""
	}
	return string(raw)
}

// marshalKVList 把键值行序列化成 JSON 字符串（空列表给空串，与 Wails 版一致）。
func marshalKVList(rows []collection.KV) string {
	if len(rows) == 0 {
		return ""
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return ""
	}
	return string(raw)
}

// ApplySyncExtra 把服务端下来的 extra JSON 写回请求（SyncExtra 的逆操作）。
// 只覆盖它认识的键；不认识的留给 r.Extra 原样保留，避免丢字段。
func ApplySyncExtra(r *Request, extra string) error {
	if r == nil || strings.TrimSpace(extra) == "" {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(extra), &raw); err != nil {
		return fmt.Errorf("解析同步 extra: %w", err)
	}
	if v, ok := raw[extraKeyDesc].(string); ok {
		r.Docs = v
	}
	if v, ok := raw[extraKeySummary].(string); ok {
		r.Summary = v
	}
	if v, ok := raw[extraKeyHeaders].(string); ok && v != "" {
		var rows []collection.KV
		if json.Unmarshal([]byte(v), &rows) == nil {
			r.Headers = rows
		}
	}
	if v, ok := raw[extraKeyParams].(string); ok && v != "" {
		var rows []collection.KV
		if json.Unmarshal([]byte(v), &rows) == nil {
			r.Params = rows
		}
	}
	if v, ok := raw[extraKeyBodyType].(string); ok {
		r.Body.Type = v
	}
	if v, ok := raw[extraKeyBody].(string); ok {
		r.Body.Raw = v
	}
	// 其余键（脚本 / 断言 / 响应文档…）原样留在 Extra 里。
	if r.Extra == nil {
		r.Extra = map[string]any{}
	}
	for key, value := range raw {
		switch key {
		case extraKeyDesc, extraKeySummary, extraKeyHeaders, extraKeyParams,
			extraKeyBodyType, extraKeyBody:
			continue
		}
		r.Extra[key] = value
	}
	return nil
}
