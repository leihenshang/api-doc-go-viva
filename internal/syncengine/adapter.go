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
	"strings"

	"github.com/google/uuid"
	syncapi "github.com/leihenshang/api-doc-go-share/syncapi"
	collection "github.com/leihenshang/api-doc-go-share/collection"
	"github.com/leihenshang/api-doc-go-viva/internal/index"
)

// ---- 第一类：共享库已有，直接别名 ----

// Var 是环境变量。共享库的 EnvVar 已经带 UID（同步用的 ext_uid）与 Secret 标记。
type Var = collection.EnvVar

// Request 是请求文件。engine 只用到它的 HTTP 块与 Extra（保留未知字段）。
type Request = collection.RequestFile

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
