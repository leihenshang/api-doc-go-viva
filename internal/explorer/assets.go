package explorer

// 文档图片的内容寻址存取：<集合>/assets/<sha256>。
//
// 与首页「离线附件」共用同一个目录与命名（按内容去重），所以这里是唯一入口。
// 路径规则与 Wails 版保持一致，两个客户端的集合目录可以互相拷。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// assetsDir 是内容寻址资源目录名。
const assetsDir = "assets"

// AssetPath 是某个 hash 对应的本地路径（不保证存在）。
func (c *Collection) AssetPath(hash string) string {
	return filepath.Join(c.Dir, assetsDir, hash)
}

// HasAsset 资源是否已落在本地。
func (c *Collection) HasAsset(hash string) bool {
	if hash == "" {
		return false
	}
	_, err := os.Stat(c.AssetPath(hash))
	return err == nil
}

// SaveAsset 按内容寻址保存资源，返回实际使用的 hash。
// hash 传空则由内容算出；同名文件已存在时直接命中（同图去重），不重复写盘。
func (c *Collection) SaveAsset(hash string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("资源内容为空")
	}
	if hash == "" {
		sum := sha256.Sum256(data)
		hash = hex.EncodeToString(sum[:])
	}
	// 只允许 64 位小写 hex：挡掉 "../" 之类把文件写到集合外面的路径。
	if !IsAssetHash(hash) {
		return "", fmt.Errorf("非法的资源 hash: %q", hash)
	}
	dir := filepath.Join(c.Dir, assetsDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	full := filepath.Join(dir, hash)
	if _, err := os.Stat(full); err == nil {
		return hash, nil // 内容寻址：同名即同内容
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return "", err
	}
	return hash, nil
}

// LoadAsset 读回资源内容。
func (c *Collection) LoadAsset(hash string) ([]byte, error) {
	if !IsAssetHash(hash) {
		return nil, fmt.Errorf("非法的资源 hash: %q", hash)
	}
	return os.ReadFile(c.AssetPath(hash))
}

// IsAssetHash 判断是不是本项目生成的内容寻址文件名（64 位小写 hex）。
func IsAssetHash(hash string) bool {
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
