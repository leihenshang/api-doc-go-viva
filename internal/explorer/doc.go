package explorer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/leihenshang/api-doc-go-share/collection"
	"gopkg.in/yaml.v3"
)

// DefaultDocFolder 是新建文档的默认目录，与客户端的 CreateDoc 默认位一致。
const DefaultDocFolder = "docs"

// docFront 文档 frontmatter：与客户端 docFront 同口径（只认这三项，其余原样保留在 Front 里）。
type docFront struct {
	UID  string `yaml:"uid,omitempty"`
	Name string `yaml:"name,omitempty"`
	Seq  int    `yaml:"seq,omitempty"`
}

// readDocEntry 把一篇 .md 读成文档条目。
//
// 口径与客户端 parseDocFile 一致：无 frontmatter（或 frontmatter 解析失败）时全文即正文，
// name 取文件名、uid 由相对路径哈希得到；无论哪种情况，正文与原始 frontmatter 都保留，
// 保存时按原样写回，避免改写客户端维护的 uid/name/seq。
func (c *Collection) readDocEntry(path, group string) (*Entry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 %s: %w", path, err)
	}
	rel, relErr := filepath.Rel(c.Dir, path)
	if relErr != nil {
		rel = path
	}
	relSlash := filepath.ToSlash(rel)
	text := string(data)
	front, yamlPart, body := splitFrontmatter(text)
	meta := docFront{}
	if front != "" {
		if err := yaml.Unmarshal([]byte(yamlPart), &meta); err != nil {
			// 分隔线不一定是 frontmatter（README 里常见）：当作没有，全文都是正文。
			front, body = "", text
		}
	}
	name := meta.Name
	if name == "" {
		base := filepath.Base(relSlash)
		name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	uid := meta.UID
	if uid == "" {
		sum := sha256.Sum256([]byte(relSlash))
		uid = "md-" + hex.EncodeToString(sum[:])[:16]
	}
	return &Entry{
		Name:    name,
		Group:   group,
		File:    relSlash,
		Kind:    KindDoc,
		UID:     uid,
		Seq:     meta.Seq,
		Content: body,
		Front:   front,
	}, nil
}

// splitFrontmatter 拆出 frontmatter：raw 含首尾 `---\n`（保存时原样写回），
// yamlPart 是中间那段 YAML，body 是正文。
func splitFrontmatter(text string) (raw, yamlPart, body string) {
	if !strings.HasPrefix(text, "---\n") {
		return "", "", text
	}
	end := strings.Index(text[4:], "\n---\n")
	if end < 0 {
		return "", "", text
	}
	cut := 4 + end + 5
	return text[:cut], text[4 : 4+end], text[cut:]
}

// CreateDoc 在集合的默认 docs/ 下新建一篇 Markdown，返回相对集合根的路径。
// 与客户端 CreateDoc 一致：重名自动加 -2、-3，绝不覆盖已有文件。
func CreateDoc(collectionDir, name string) (string, error) {
	return CreateDocIn(collectionDir, "", name)
}

// CreateDocIn 在集合根下的 folder 目录里新建一篇 Markdown（folder 为空等价于 CreateDoc，落 docs/）。
//
// folder 与 create_request 的 folder 同为「相对集合根的分组目录」，
// 但这里的校验更严：额外拒绝空段、. / ..、隐藏目录与指向集合外的符号链接。
// 目标目录必须事先存在，本函数绝不替调用方建目录；写文件用 O_EXCL，绝不覆盖。
func CreateDocIn(collectionDir, folder, name string) (string, error) {
	name = strings.TrimSpace(name)
	if !collection.ValidEntryName(name) {
		return "", fmt.Errorf("文档名不合法: %q", name)
	}
	sub, err := cleanDocFolder(folder)
	if err != nil {
		return "", err
	}
	// 空 folder 落默认 docs/；非空 folder 就是集合根下的同名目录（可多级）。
	display := sub
	if display == "" {
		display = DefaultDocFolder
	}
	rootAbs, err := filepath.Abs(collectionDir)
	if err != nil {
		return "", fmt.Errorf("解析集合根: %w", err)
	}
	dir := filepath.Join(rootAbs, filepath.FromSlash(display))
	info, statErr := os.Stat(dir)
	if statErr != nil {
		return "", fmt.Errorf("目标目录不存在: %s，请先创建该目录再创建文档（请先创建目录后再重试）: %w", display, statErr)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("目标不是目录: %s，请先创建该目录再创建文档（请先创建目录后再重试）", display)
	}
	// 目录存在还不够：symlink 可能把写入引到集合外，解析后必须仍在集合根内。
	rootResolved, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", fmt.Errorf("解析集合根 %s: %w", rootAbs, err)
	}
	dirResolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("解析目标目录 %s: %w", display, err)
	}
	if dirResolved != rootResolved &&
		!strings.HasPrefix(dirResolved, rootResolved+string(os.PathSeparator)) {
		return "", fmt.Errorf("文档分组不合法: %q（符号链接指向集合外）", folder)
	}
	base := collection.SanitizeFileName(name)
	for i := 1; i <= 999; i++ {
		fileName := base + ".md"
		if i > 1 {
			fileName = fmt.Sprintf("%s-%d.md", base, i)
		}
		full := filepath.Join(dir, fileName)
		file, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("创建文档: %w", err)
		}
		_, writeErr := file.WriteString("# " + name + "\n\n")
		closeErr := file.Close()
		if writeErr != nil {
			return "", fmt.Errorf("写入文档: %w", writeErr)
		}
		if closeErr != nil {
			return "", fmt.Errorf("关闭文档: %w", closeErr)
		}
		rel, relErr := filepath.Rel(rootAbs, full)
		if relErr != nil {
			return "", relErr
		}
		return filepath.ToSlash(rel), nil
	}
	return "", fmt.Errorf("同名文档过多: %s", base)
}

// cleanDocFolder 校验并清理文档分组目录：只允许相对集合根的正斜杠路径段。
// 空串表示用默认 docs/；纯空格、绝对路径、反斜杠、空段、. / .. 与隐藏目录都拒绝。
// 返回的路径用正斜杠，方便直接拼到集合根后面。
func cleanDocFolder(folder string) (string, error) {
	raw := folder
	if raw == "" {
		return "", nil
	}
	folder = strings.TrimSpace(raw)
	if folder == "" {
		return "", fmt.Errorf("文档分组不合法: %q（纯空格请留空以使用默认 docs/）", raw)
	}
	if strings.Contains(folder, `\`) {
		return "", fmt.Errorf("文档分组不合法: %q（不能用反斜杠，请用 /）", raw)
	}
	if strings.HasPrefix(folder, "/") || filepath.IsAbs(folder) {
		return "", fmt.Errorf("文档分组不合法: %q（必须是相对集合根的路径）", raw)
	}
	parts := strings.Split(strings.Trim(folder, "/"), "/")
	for _, part := range parts {
		if part == "" {
			return "", fmt.Errorf("文档分组不合法: %q（不能有空段）", raw)
		}
		if part == "." || part == ".." {
			return "", fmt.Errorf("文档分组不合法: %q（不能有 . 或 .. 段）", raw)
		}
		if strings.HasPrefix(part, ".") {
			return "", fmt.Errorf("文档分组不合法: %q（段 %q 是以 . 开头的隐藏目录）", raw, part)
		}
	}
	return strings.Join(parts, "/"), nil
}

// SaveDoc 写回一篇文档：frontmatter 原样保留（没有就不写），正文换成 body。
// 先写同目录临时文件再改名，崩溃时不会留下半篇文档。
func SaveDoc(collectionDir, rel, front, body string) error {
	full, err := safeJoin(collectionDir, rel)
	if err != nil {
		return err
	}
	return writeAtomic(full, []byte(front+body))
}

// safeJoin 把集合内的相对路径拼成绝对路径，并拒绝越界（..、绝对路径、符号环）。
func safeJoin(root, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("路径越界: %q", rel)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	full := filepath.Join(rootAbs, clean)
	if !strings.HasPrefix(full, rootAbs+string(os.PathSeparator)) {
		return "", fmt.Errorf("路径越界: %q", rel)
	}
	return full, nil
}

// writeAtomic 同目录临时文件 + rename：崩溃时要么旧文件、要么新文件。
// 权限沿用已有文件（新文件 0644），不让 0600 的临时文件把集合变成别人读不了。
func writeAtomic(full string, data []byte) error {
	mode := fs.FileMode(0o644)
	if info, statErr := os.Stat(full); statErr == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".md-*")
	if err != nil {
		return fmt.Errorf("写临时文件: %w", err)
	}
	name := tmp.Name()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("设置权限: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("写临时文件: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("落盘: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("关闭临时文件: %w", err)
	}
	if err := os.Rename(name, full); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("替换文档: %w", err)
	}
	return nil
}
