package explorer

// 全局变量：服务端 scope=3，跨项目共享，客户端只读镜像（管理员在服务端维护）。
//
// 落在集合根的 globals.yml，结构与环境文件一致，便于复用同一套读写与编辑面板。
// **优先级低于环境变量**：查找 {{名字}} 时顺序是 请求级 > 集合（环境）> 全局。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leihenshang/api-doc-go-share/collection"
	"gopkg.in/yaml.v3"
)

// GlobalsFileName 是全局变量的落盘文件。
const GlobalsFileName = "globals.yml"

// GlobalsName 是它在环境下拉里的显示名（也是编辑面板里用来识别的名字）。
const GlobalsName = "全局变量"

// LoadGlobalsFile 读全局变量文件；不存在时返回空结构（名字已设好）。
func LoadGlobalsFile(collectionDir string) (*collection.EnvFile, error) {
	data, err := os.ReadFile(filepath.Join(collectionDir, GlobalsFileName))
	if errors.Is(err, os.ErrNotExist) {
		file := &collection.EnvFile{}
		file.Info.Name = GlobalsName
		return file, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读 %s: %w", GlobalsFileName, err)
	}
	file, err := collection.DecodeEnv(data)
	if err != nil {
		return nil, fmt.Errorf("解析 %s: %w", GlobalsFileName, err)
	}
	return file, nil
}

// SaveGlobalsFile 整份写回全局变量文件（保留未知顶层字段）。
func SaveGlobalsFile(collectionDir string, file *collection.EnvFile) error {
	if file == nil {
		return fmt.Errorf("全局变量为空")
	}
	file.Info.Name = GlobalsName
	// share 没导出 EncodeEnv（写入路径在 explorer 内部），这里直接 marshal：
	// 全局变量文件是本客户端自己写的，不涉及别的客户端的未知字段，不需要 Extra 保留。
	data, err := yaml.Marshal(file)
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(collectionDir, GlobalsFileName), data)
}

// LoadGlobals 返回「名字 → 值」的扁平表（只收启用的变量），用于变量解析。
func LoadGlobals(collectionDir string) map[string]string {
	out := map[string]string{}
	file, err := LoadGlobalsFile(collectionDir)
	if err != nil || file == nil {
		return out
	}
	for _, v := range file.Vars {
		if v.Enabled && v.Name != "" {
			out[v.Name] = v.Value
		}
	}
	return out
}
