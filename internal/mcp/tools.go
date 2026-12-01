package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/leihenshang/api-doc-go-share/collection"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"github.com/leihenshang/api-doc-go-viva/internal/send"
)

// 工具分组与读写标记：界面上的「工具组」勾选与「只读」开关都按这两个字段过滤。
const (
	GroupCollection = "collection" // 集合与请求（读）
	GroupDocs       = "docs"       // 文档
	GroupEnv        = "env"        // 环境变量
	GroupExample    = "example"    // 响应示例
	GroupNetwork    = "network"    // 真实发送
	GroupWrite      = "write"      // 写工具：改磁盘
)

// Groups 是界面里可勾选的分组（顺序固定，README 与设置面板都用它）。
var Groups = []string{GroupCollection, GroupDocs, GroupEnv, GroupExample, GroupNetwork, GroupWrite}

// 以下是新增工具的入参：字段名即 MCP 的工具参数名。

// EnvArgs 选一个环境（不填就是全部）。
type EnvArgs struct {
	Workspace string `json:"workspace,omitempty" jsonschema:"集合别名（省略用第一个）"`
	Env       string `json:"env,omitempty" jsonschema:"环境名；省略则列出全部环境"`
}

// SetEnvArgs 写一个环境变量。
type SetEnvArgs struct {
	Workspace string `json:"workspace,omitempty"`
	Env       string `json:"env" jsonschema:"环境名（不存在则新建）"`
	Name      string `json:"name" jsonschema:"变量名"`
	Value     string `json:"value" jsonschema:"变量值"`
	Secret    bool   `json:"secret,omitempty" jsonschema:"写成敏感值（落 *.secrets.yml）"`
	Delete    bool   `json:"delete,omitempty" jsonschema:"为真时删除这个变量"`
}

// ExampleArgs 列出一条请求的响应示例。
type ExampleArgs struct {
	Workspace string `json:"workspace,omitempty"`
	Path      string `json:"path" jsonschema:"请求的相对路径（list_requests 给的 path）"`
}

// SaveRequestArgs 改一条已有请求（只给要改的字段，其余保持原样）。
type SaveRequestArgs struct {
	Workspace string            `json:"workspace,omitempty"`
	Path      string            `json:"path" jsonschema:"请求的相对路径"`
	Name      string            `json:"name,omitempty" jsonschema:"新名称（留空不改）"`
	Method    string            `json:"method,omitempty" jsonschema:"HTTP 方法"`
	URL       string            `json:"url,omitempty" jsonschema:"请求地址"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"要设置的请求头（同名覆盖）"`
}

// CreateRequestArgs 新建一条请求。
type CreateRequestArgs struct {
	Workspace   string            `json:"workspace,omitempty"`
	Folder      string            `json:"folder,omitempty" jsonschema:"目标分组（相对路径，留空落集合根）"`
	Name        string            `json:"name" jsonschema:"请求名（只写名字，不要带路径分隔符）"`
	Method      string            `json:"method" jsonschema:"HTTP 方法"`
	URL         string            `json:"url" jsonschema:"请求地址，可用 {{变量}} 占位符"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body,omitempty" jsonschema:"请求体：json/text/raw 是原文，form/multipart 是 JSON 对象"`
	BodyType    string            `json:"body_type,omitempty" jsonschema:"请求体类型：none/json/text/raw/form/multipart"`
	Description string            `json:"description,omitempty" jsonschema:"一句话概述（落 summary 字段）"`
	Docs        string            `json:"docs,omitempty" jsonschema:"详细说明（Markdown，落 docs 字段）"`
}

// ListEnvs 列出环境与变量（敏感值只给掩码）。
func (s *Service) ListEnvs(_ context.Context, in EnvArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	names, err := explorer.ListEnvs(ws.Dir)
	if err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "这个集合还没有环境。", nil
	}
	filter := strings.TrimSpace(in.Env)
	var b strings.Builder
	for _, name := range names {
		if filter != "" && name != filter {
			continue
		}
		vars, loadErr := explorer.LoadEnvVars(ws.Dir, name)
		if loadErr != nil {
			continue
		}
		fmt.Fprintf(&b, "环境 %s（%d 个变量）\n", name, len(vars))
		for _, v := range vars {
			value := v.Value
			if v.Secret {
				value = "••••"
			}
			fmt.Fprintf(&b, "- %s = %s\n", v.Name, value)
		}
	}
	if b.Len() == 0 {
		return "没有找到环境 " + filter, nil
	}
	return b.String(), nil
}

// SetEnvVar 写 / 删一个环境变量。
func (s *Service) SetEnvVar(_ context.Context, in SetEnvArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	env, name := strings.TrimSpace(in.Env), strings.TrimSpace(in.Name)
	if env == "" || name == "" {
		return "", fmt.Errorf("env 与 name 都不能为空")
	}
	vars, _ := explorer.LoadEnvVars(ws.Dir, env)
	updated := make([]collection.EnvVar, 0, len(vars)+1)
	replaced, wasDisabled := false, false
	for _, v := range vars {
		if v.Name != name {
			updated = append(updated, v)
			continue
		}
		replaced = true
		if in.Delete {
			continue
		}
		// 保留用户设过的 Enabled：只改值不该偷偷把禁用的变量重新启用。
		wasDisabled = !v.Enabled
		v.Value, v.Secret = in.Value, in.Secret
		updated = append(updated, v)
	}
	if !replaced && !in.Delete {
		// 新变量默认启用：LoadEnv 只认 Enabled 的变量，漏了它发送时解析不到。
		updated = append(updated, collection.EnvVar{Name: name, Value: in.Value, Secret: in.Secret, Enabled: true})
	}
	if err := explorer.SaveEnvAll(ws.Dir, env, updated); err != nil {
		return "", err
	}
	if in.Delete {
		return fmt.Sprintf("已删除环境 %s 里的变量 %s", env, name), nil
	}
	note := ""
	if wasDisabled {
		note = "（该变量仍是禁用状态，发送时不会解析；要启用请在界面改）"
	}
	return fmt.Sprintf("已写入环境 %s：%s%s", env, name, note), nil
}

// ListExamples 列出一条请求保存过的响应示例。
func (s *Service) ListExamples(_ context.Context, in ExampleArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	examples := explorer.Examples(ws.Dir, in.Path)
	if len(examples) == 0 {
		return "这条请求还没有保存过响应示例。", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s 有 %d 份响应示例：\n", in.Path, len(examples))
	for _, example := range examples {
		fmt.Fprintf(&b, "- %s：%d，耗时 %d ms，%d 字节\n",
			example.Name, example.Status, example.DurationMS, example.Size)
	}
	return b.String(), nil
}

// SaveRequest 改一条已有请求：只动入参里给了的字段。
func (s *Service) SaveRequest(_ context.Context, in SaveRequestArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	entry := findRequest(ws.Dir, in.Path)
	if entry == nil || entry.Payload == nil {
		return "", fmt.Errorf("没有找到请求 %q", in.Path)
	}
	file := entry.Payload
	if name := strings.TrimSpace(in.Name); name != "" {
		file.Info.Name = name
	}
	if method := strings.TrimSpace(in.Method); method != "" {
		file.HTTP.Method = strings.ToUpper(method)
	}
	if url := strings.TrimSpace(in.URL); url != "" {
		file.HTTP.URL = url
	}
	for key, value := range in.Headers {
		setKV(&file.HTTP.Headers, key, value)
	}
	if err := explorer.SaveRequest(ws.Dir, entry.File, file); err != nil {
		return "", err
	}
	return fmt.Sprintf("已更新请求 %s", entry.File), nil
}

// CreateRequest 新建一条请求：请求头、请求体、概述与详细说明一次落盘。
func (s *Service) CreateRequest(_ context.Context, in CreateRequestArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	if err := checkMCPEntryName("名称含非法字符", in.Name, true); err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = "GET"
	}
	// 先解析请求体，格式不对就别留下半条请求。
	body, err := parseBodySpec(in.BodyType, in.Body)
	if err != nil {
		return "", err
	}
	rel, err := explorer.CreateRequest(ws.Dir, strings.TrimSpace(in.Folder), name, method, strings.TrimSpace(in.URL))
	if err != nil {
		return "", err
	}
	entry := findRequest(ws.Dir, rel)
	if entry == nil || entry.Payload == nil {
		return "", fmt.Errorf("请求 %s 建好后读不回来", rel)
	}
	file := entry.Payload
	file.Summary = strings.TrimSpace(in.Description)
	file.Docs = strings.TrimSpace(in.Docs)
	file.HTTP.Body = body
	for key, value := range in.Headers {
		setKV(&file.HTTP.Headers, key, value)
	}
	if err := explorer.SaveRequest(ws.Dir, rel, file); err != nil {
		return "", err
	}
	var out strings.Builder
	// 请求的 uid 在文件 meta.uid 里；Entry.UID 只给文档用，取它会得到空串。
	fmt.Fprintf(&out, "已新建请求 %s\npath=%s name=%s id=%s group=%s method=%s url=%s headers=%s\n",
		rel, rel, name, orDash(entry.Payload.Meta.UID), groupLabel(in.Folder), method,
		orDash(strings.TrimSpace(in.URL)), headerLabel(in.Headers))
	if warning := urlVarWarning(ws.Dir, in.URL); warning != "" {
		out.WriteString(warning + "\n")
	}
	return out.String(), nil
}

// checkMCPEntryName 在 MCP 层给出比 explorer 更可操作的错误：原因 + 合法字符集 + 示例 + folder 用法。
// prefix 保留底层口径（「文档名不合法」/「名称含非法字符」），兼容已有调用方与测试。
func checkMCPEntryName(prefix, name string, folderHint bool) error {
	trimmed := strings.TrimSpace(name)
	reason := ""
	switch {
	case trimmed == "":
		reason = "名字是空的"
	case strings.ContainsAny(trimmed, `/\`):
		reason = "含路径分隔符 / 或 \\"
	case !collection.ValidEntryName(trimmed):
		reason = "含非法字符（: * ? \" < > | 或控制字符），或超过 120 字、以点开头/结尾"
	}
	if reason == "" {
		return nil
	}
	msg := fmt.Sprintf("%s: %q（原因：%s）。合法字符：中文、字母、数字、空格、-、_、.，例如「申诉登记」", prefix, name, reason)
	if folderHint {
		msg += "；要放进分组请用 folder 参数（如 folder=申诉管理），不要把斜杠写进 name"
	}
	return fmt.Errorf("%s", msg)
}

// parseBodySpec 把 MCP 的 body_type + body 转成落盘的请求体。
// form / multipart 的 body 只接受 JSON object<string,string>，字段按名字排序保证可复现。
func parseBodySpec(bodyType, body string) (collection.Body, error) {
	kind := strings.ToLower(strings.TrimSpace(bodyType))
	switch kind {
	case "", "none":
		return collection.Body{}, nil
	case "json", "text", "raw":
		if kind == "raw" {
			kind = "text"
		}
		return collection.Body{Type: kind, Raw: body}, nil
	case "form", "multipart":
		var obj map[string]string
		if err := json.Unmarshal([]byte(body), &obj); err != nil {
			return collection.Body{}, fmt.Errorf("%s 请求体要写成 JSON 对象（键和值都是字符串），例如 {\"field\":\"value\"}：%w", kind, err)
		}
		keys := make([]string, 0, len(obj))
		for key := range obj {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		rows := make([]collection.KV, 0, len(keys))
		for _, key := range keys {
			rows = append(rows, collection.KV{Name: key, Value: obj[key], Enabled: true})
		}
		return collection.Body{Type: kind, Form: rows}, nil
	default:
		return collection.Body{}, fmt.Errorf("body_type %q 不认识：可用 none / json / text / raw / form / multipart", bodyType)
	}
}

// urlVarWarning 检查 URL 里的 {{变量}} 在「发送时真正会用的变量集」里有没有定义。
// 口径必须与 loadEnvVars / send_request 一致：globals + 默认环境（列表里第一个），
// 不能合并所有环境——否则 A 环境定义的变量会掩盖 B 环境下的缺失，提示成假阴性。
// 允许写占位符，只是给出可操作的修复提示。
func urlVarWarning(dir, url string) string {
	vars := explorer.LoadGlobals(dir)
	scope := "当前环境"
	if names, err := explorer.ListEnvs(dir); err == nil && len(names) > 0 {
		scope = "环境 " + names[0]
		if loaded, loadErr := explorer.LoadEnv(dir, names[0]); loadErr == nil {
			for key, value := range loaded {
				vars[key] = value
			}
		}
	}
	_, missing := send.Resolve(url, vars)
	if len(missing) == 0 {
		return ""
	}
	return "⚠ URL 变量未定义：" + strings.Join(missing, "、") +
		"（按" + scope + "解析）。用 set_env_var 定义，或改成实际地址。"
}

// groupLabel 把 folder 写成回执里的 group 字段。
func groupLabel(folder string) string {
	if trimmed := strings.Trim(strings.TrimSpace(folder), "/"); trimmed != "" {
		return trimmed
	}
	return "—"
}

// headerLabel 把请求头写成可读的 key=value 列表（按键排序）。
func headerLabel(headers map[string]string) string {
	if len(headers) == 0 {
		return "—"
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	rows := make([]string, 0, len(keys))
	for _, key := range keys {
		rows = append(rows, key+"="+headers[key])
	}
	return strings.Join(rows, ", ")
}

// findRequest 按相对路径在集合里找条目。
func findRequest(dir, rel string) *explorer.Entry {
	col, err := explorer.Load(dir)
	if err != nil {
		return nil
	}
	for _, entry := range col.Entries {
		if entry.File == rel {
			return entry
		}
	}
	return nil
}

// setKV 在键值表里写一项：同名改值，没有就追加。
func setKV(rows *[]collection.KV, name, value string) {
	for i := range *rows {
		if (*rows)[i].Name == name {
			(*rows)[i].Value = value
			(*rows)[i].Enabled = true
			return
		}
	}
	*rows = append(*rows, collection.KV{Name: name, Value: value, Enabled: true})
}

// toolCall 包一层：审计记录（工具名 / 是否写 / 用时 / 结果）。
func (a *Audit) wrap(tool string, write bool, run func() (string, error)) (string, error) {
	started := time.Now()
	text, err := run()
	a.Record(tool, write, nil, started, err)
	return text, err
}
