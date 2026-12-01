package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// 请求文件的移动与重命名：底层函数已存在，这里只做工作区选择与可读回执。

// MoveRequestArgs 把一条请求移进目标分组。
type MoveRequestArgs struct {
	Workspace string `json:"workspace,omitempty"`
	Path      string `json:"path" jsonschema:"请求的相对路径"`
	Folder    string `json:"folder,omitempty" jsonschema:"目标分组（留空 = 集合根）"`
}

// RenameRequestArgs 给一条请求改名（显示名与磁盘文件名都改）。
type RenameRequestArgs struct {
	Workspace string `json:"workspace,omitempty"`
	Path      string `json:"path" jsonschema:"请求的相对路径"`
	Name      string `json:"name" jsonschema:"新名称（只写名字，不要带路径分隔符）"`
}

// MoveRequest 把请求移进目标分组，返回新的相对路径。
func (s *Service) MoveRequest(_ context.Context, in MoveRequestArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	entry := findRequest(ws.Dir, in.Path)
	if entry == nil {
		return "", fmt.Errorf("没有找到请求 %q", in.Path)
	}
	rel, err := explorer.MoveEntry(ws.Dir, entry, strings.TrimSpace(in.Folder))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已移动请求 %s → path=%s name=%s group=%s\n",
		in.Path, rel, entry.Name, groupLabel(in.Folder)), nil
}

// RenameRequest 改请求的显示名与磁盘文件名，返回新的相对路径。
func (s *Service) RenameRequest(_ context.Context, in RenameRequestArgs) (string, error) {
	ws, err := s.pick(in.Workspace)
	if err != nil {
		return "", err
	}
	entry := findRequest(ws.Dir, in.Path)
	if entry == nil || entry.Payload == nil {
		return "", fmt.Errorf("没有找到请求 %q", in.Path)
	}
	if err := checkMCPEntryName("名称含非法字符", in.Name, false); err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	// RenameEntry 负责 info.name，RenameEntryFile 负责磁盘文件名；先改内容再改名。
	if err := explorer.RenameEntry(ws.Dir, entry, name); err != nil {
		return "", err
	}
	rel, err := explorer.RenameEntryFile(ws.Dir, entry, name)
	if err != nil {
		return "", err
	}
	// 请求 uid 在 meta.uid（Entry.UID 是文档的，请求为空）。
	return fmt.Sprintf("已重命名请求 %s → path=%s name=%s id=%s\n",
		in.Path, rel, name, orDash(entry.Payload.Meta.UID)), nil
}
