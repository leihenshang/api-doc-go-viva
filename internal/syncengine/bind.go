package syncengine

// 绑定信息与设备标识：集合目录下的 .sync.json 记录「关联到哪个服务端项目」，
// 设备 ID 落在本机配置目录，用来让服务端区分是哪台机器推的。
//
// 与 Wails 版的差异只有一处：令牌加密用 viva 自己的 internal/secrets
// （全局 Configure 式，未设置口令时透传明文），而不是它的 patvault。
// 明文落盘的风险靠 0600 权限 + .sync.json 已在集合 .gitignore 里控制。

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/secrets"
	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// BindFileName 是绑定文件名（放集合根，随集合一起走）。
const BindFileName = ".sync.json"

// 三档同步方式。语义只影响「何时触发」与「是否推送」，不影响能不能读。
const (
	// ModeAuto 双向：拉了也推。
	ModeAuto = "auto"
	// ModeManual 手动为主：只在用户点同步时跑，但那时仍是双向。
	ModeManual = "manual"
	// ModeMirror 只读镜像：只拉不推，本地改动不会被服务端接受。
	ModeMirror = "mirror"
)

// BindInfo 是一份绑定信息。
type BindInfo struct {
	Linked bool `json:"linked"`
	// Enabled 是同步开关：关掉时配置与游标都留着，只是不自动跑、树上也不显示状态图标。
	// 与 Linked 的区别：Linked 说「绑过没有」，Enabled 说「现在要不要同步」。
	Enabled   bool   `json:"enabled"`
	ServerURL string `json:"serverUrl"`
	ProjectID uint64 `json:"projectId"`
	Mode      string `json:"mode"` // auto | manual | mirror
	// Cursor 本地已应用的 change_log 游标。
	Cursor int64 `json:"cursor"`
	// GlobalCursor 全局变量已同步到的变更 id。全局变量不属于任何项目、不推进项目游标，
	// 所以「Cursor 或 GlobalCursor 任一前进」都要拉一次增量。
	GlobalCursor int64 `json:"globalCursor,omitempty"`
	// Token 访问令牌，只存在于内存：落盘一律写 TokenEnc 密文。
	Token string `json:"-"`
	// DocHashes 是「文档 uid → 上次同步时的内容 hash」：文档正文在独立文件里，
	// 索引只记请求/分组，拉取后靠它判断文档是不是本地改过。
	DocHashes map[string]string `json:"docHashes,omitempty"`
	// ExampleHashes / VarHashes / EnvHashes 同样是「条目 uid → 上次同步内容 hash」，
	// 分别给示例、变量、环境用（它们不在请求文件里，索引只记请求/分组）。
	ExampleHashes map[string]string `json:"exampleHashes,omitempty"`
	VarHashes     map[string]string `json:"varHashes,omitempty"`
	EnvHashes     map[string]string `json:"envHashes,omitempty"`
	// FieldMappingHashes 保留字段以对齐 Wails 版的绑定文件结构。
	// 字段字典本身已经有（explorer/field_mapping.go），但同步时这个映射目前始终为空：
	// 留着字段只为绑定文件跨版本兼容，不代表功能缺失。
	FieldMappingHashes map[string]string `json:"fieldMappingHashes,omitempty"`
	// LastError 是上一轮同步的错误摘要（空 = 上次成功）。集合树上的云图标据此上色：
	// 非空标红。只在同步结束时写，不参与同步逻辑本身。
	LastError string `json:"lastError,omitempty"`
	// LastSyncAt 是上一次同步的时间（Unix 秒），界面上显示「几分钟前」。
	LastSyncAt int64 `json:"lastSyncAt,omitempty"`
	// AssetURLs 是「内容 hash → 服务端 URL」的离线映射：拉下来的文档图片改写成本地
	// /doc-assets/<hash>，再推送时靠它换回服务端 URL（否则每次同步都会把图片地址重推一遍）。
	AssetURLs map[string]string `json:"assetUrls,omitempty"`
	// TokenEnc 是 Token 的密文（secrets 的 enc: 前缀）。
	TokenEnc string `json:"tokenEnc,omitempty"`
	// TokenLocked 表示密文存在但本机解不开（换机 / 口令改了）：仅内存标记，
	// 供界面提示「请重新填写令牌」，绝不落盘。
	TokenLocked bool `json:"-"`
	// legacyPlain 仅用于读旧版 .sync.json 的明文 token 字段，读后立即迁移成密文。
	legacyPlain bool
}

// ModeOf 归一化同步方式：空值当 auto，非法值也当 auto。
func ModeOf(mode string) string {
	switch strings.TrimSpace(mode) {
	case ModeManual:
		return ModeManual
	case ModeMirror:
		return ModeMirror
	default:
		return ModeAuto
	}
}

// LoadBind 读集合的绑定信息。文件不存在返回零值（未绑定）。
func LoadBind(dir string) (BindInfo, error) {
	var b BindInfo
	data, err := os.ReadFile(filepath.Join(dir, BindFileName))
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return b, fmt.Errorf("解析 %s: %w", BindFileName, err)
	}
	b.Mode = ModeOf(b.Mode)
	switch {
	case b.TokenEnc != "":
		if tok, ok := secrets.Open(b.TokenEnc); ok {
			b.Token = tok
		} else {
			b.TokenLocked = true
		}
	case b.legacyPlain:
		// 旧明文：读出来立刻改写成密文，失败就下次再试。
		b.legacyPlain = false
		_ = SaveBind(dir, b)
	}
	return b, nil
}

// SaveBind 写绑定。内存里的 Token 绝不直接落盘，只写密文。
//
// 空 Token 的两种情形要分清：
//   - 解绑（Linked=false）→ 清掉密文；
//   - 已关联但解不开（TokenLocked）→ 保留既有密文，否则一次保存就把令牌误删了。
func SaveBind(dir string, b BindInfo) error {
	out := b
	out.Token = ""
	out.legacyPlain = false
	switch {
	case strings.TrimSpace(b.Token) != "":
		enc, ok := secrets.Seal(b.Token)
		if !ok {
			// 口令没配置时 secrets 透传明文：仍然写，但用 tokenEnc 字段承载，
			// 保证读取路径统一（Open 对明文也返回原文）。
			enc = b.Token
		}
		out.TokenEnc = enc
	case !b.Linked:
		out.TokenEnc = ""
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化同步绑定: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, BindFileName), data, 0o600)
}

// IsLinked 集合是否已关联服务端（三个条件都成立才算）。
func IsLinked(dir string) bool {
	b, err := LoadBind(dir)
	return err == nil && b.Linked && strings.TrimSpace(b.ServerURL) != "" && b.ProjectID > 0
}

// ---- 设备标识 ----

// DeviceID 是本机的设备标识，形如 dev-1a2b3c4d5e6f7a8b。
// 第一次调用生成并落盘，之后每次都读同一个 —— 服务端靠它区分「哪台机器推的」。
func DeviceID() string {
	if id := readDeviceID(); id != "" {
		return id
	}
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	id := "dev-" + hex.EncodeToString(buf)
	// 落盘失败不阻断：退回「每次随机」仍能同步，只是冲突日志里设备名不稳定。
	_ = writeDeviceID(id)
	return id
}

// deviceIDPath 是设备标识文件路径（与 settings.json 同目录）。
func deviceIDPath() string {
	dir, err := settings.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "device_id")
}

func readDeviceID() string {
	p := deviceIDPath()
	if p == "" {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeDeviceID(id string) error {
	p := deviceIDPath()
	if p == "" {
		return fmt.Errorf("无法定位配置目录")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(id), 0o600)
}
