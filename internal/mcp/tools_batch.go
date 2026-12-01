package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/importers"
)

// 批量创建与 OpenAPI 导入：复用单条创建 / 已有导入器，单条失败不影响其余条目。

// BatchCreateRequestsArgs 一次新建多条请求。
type BatchCreateRequestsArgs struct {
	Workspace string              `json:"workspace,omitempty"`
	Requests  []CreateRequestArgs `json:"requests" jsonschema:"要新建的请求列表"`
}

// ImportOpenAPIArgs 导入一份 OpenAPI 3 文档（JSON 或 YAML）。
type ImportOpenAPIArgs struct {
	Workspace string `json:"workspace,omitempty"`
	Folder    string `json:"folder,omitempty" jsonschema:"导入到哪个分组（留空 = 集合根）"`
	Base      string `json:"base,omitempty" jsonschema:"地址前缀；文档没有 servers 时必填，如 {{host}}/api"`
	Content   string `json:"content" jsonschema:"OpenAPI 文档正文（JSON 或 YAML）"`
}

// CreateRequests 逐条复用 CreateRequest：成功与失败都回报，不做回滚。
func (s *Service) CreateRequests(ctx context.Context, in BatchCreateRequestsArgs) (string, error) {
	if len(in.Requests) == 0 {
		return "", fmt.Errorf("requests 不能为空")
	}
	var b strings.Builder
	done := 0
	for index, item := range in.Requests {
		if item.Workspace == "" {
			item.Workspace = in.Workspace
		}
		text, err := s.CreateRequest(ctx, item)
		if err != nil {
			fmt.Fprintf(&b, "- [%d] 失败：%v\n", index+1, err)
			continue
		}
		done++
		fmt.Fprintf(&b, "- [%d] %s\n", index+1, strings.TrimSpace(text))
	}
	fmt.Fprintf(&b, "汇总：成功 %d 条，失败 %d 条\n", done, len(in.Requests)-done)
	return b.String(), nil
}

// ImportOpenAPI 把 OpenAPI 文档转成请求并落盘，回报 summary 的分组 / 请求 / 备注数。
func (s *Service) ImportOpenAPI(_ context.Context, in ImportOpenAPIArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Content) == "" {
		return "", fmt.Errorf("content 不能为空：把 OpenAPI 的 JSON / YAML 粘进来")
	}
	items, parsed, err := importers.OpenAPI([]byte(in.Content), in.Base)
	if err != nil {
		return "", err
	}
	written, err := importers.Write(ws.Dir, strings.Trim(strings.TrimSpace(in.Folder), "/"), items)
	if err != nil {
		return "", err
	}
	notes := make([]string, 0, len(parsed.Notes)+len(written.Notes))
	notes = append(notes, parsed.Notes...)
	notes = append(notes, written.Notes...)
	return fmt.Sprintf("已导入 OpenAPI：Folders=%d Requests=%d\nNotes（%d）：%s\n",
		written.Folders, written.Requests, len(notes), strings.Join(notes, "；")), nil
}
