package explorer

// 字段字典（字段映射）：项目级的「字段路径 → 类型 + 说明」表，用来生成接口的返回参数说明。
//
// 存集合根的 field_mappings.yml（随集合进版本库，与服务端 field_mapping 表双向同步）。
// 结构与 Wails 版一致，两边的集合目录可以互相拷。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// FieldMappingFile 是字段字典的落盘文件名。
const FieldMappingFile = "field_mappings.yml"

// FieldMapping 是字典里的一条。Field 是字段路径（如 data.list[].id）。
type FieldMapping struct {
	UID         string `yaml:"uid" json:"uid"`
	Field       string `yaml:"field" json:"field"`
	Type        string `yaml:"type" json:"type"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

// fieldMappingDoc 是文件结构（留出顶层对象以便后续扩展）。
type fieldMappingDoc struct {
	Mappings []FieldMapping `yaml:"mappings"`
}

// 与服务端列宽对齐：超长在 push 时会被拒，这里提前拦。
const (
	fieldMappingFieldMax = 100
	fieldMappingTypeMax  = 100
	fieldMappingDescMax  = 100
)

// ListFieldMappings 读字段字典；文件不存在返回空列表（不是错误）。
func ListFieldMappings(collectionDir string) ([]FieldMapping, error) {
	data, err := os.ReadFile(filepath.Join(collectionDir, FieldMappingFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读 %s: %w", FieldMappingFile, err)
	}
	var doc fieldMappingDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", FieldMappingFile, err)
	}
	return doc.Mappings, nil
}

// SaveFieldMappings 整份写回字段字典（空列表时删文件，不留空壳）。
func SaveFieldMappings(collectionDir string, list []FieldMapping) error {
	for _, item := range list {
		if err := validateFieldMapping(item); err != nil {
			return err
		}
	}
	path := filepath.Join(collectionDir, FieldMappingFile)
	if len(list) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := yaml.Marshal(fieldMappingDoc{Mappings: list})
	if err != nil {
		return err
	}
	return writeAtomic(path, data)
}

// DeleteFieldMapping 按 uid 删一条；找不到时返回 nil（幂等）。
func DeleteFieldMapping(collectionDir, uid string) error {
	list, err := ListFieldMappings(collectionDir)
	if err != nil {
		return err
	}
	kept := make([]FieldMapping, 0, len(list))
	for _, item := range list {
		if item.UID != uid {
			kept = append(kept, item)
		}
	}
	if len(kept) == len(list) {
		return nil
	}
	return SaveFieldMappings(collectionDir, kept)
}

// validateFieldMapping 校验必填与列宽。
func validateFieldMapping(item FieldMapping) error {
	field := strings.TrimSpace(item.Field)
	if field == "" {
		return fmt.Errorf("字段路径不能为空")
	}
	if len(field) > fieldMappingFieldMax {
		return fmt.Errorf("字段路径超长（%d > %d）", len(field), fieldMappingFieldMax)
	}
	if len(item.Type) > fieldMappingTypeMax {
		return fmt.Errorf("类型超长（%d > %d）", len(item.Type), fieldMappingTypeMax)
	}
	if len(item.Description) > fieldMappingDescMax {
		return fmt.Errorf("说明超长（%d > %d）", len(item.Description), fieldMappingDescMax)
	}
	return nil
}
