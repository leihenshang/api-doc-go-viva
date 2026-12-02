package explorer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// 新建集合的磁盘语义集中在这个文件里：解析根目录、建根、探名避让、建目录、写清单、
// 失败回滚。UI 只负责取"根目录"和"集合名"，不碰文件系统。
//
// 与 InitCollection 的分工：那个函数只管"往一个已存在的目录里写清单"，契约是
// 「目录必须存在」「已有清单则拒绝」，既有用例与「打开集合」链路都依赖它，所以
// 这里**不**把 MkdirAll 塞进去，而是先自己把目录建好再交给它。

// maxSlugRunes 是目录名的上限：太长的名字在 Windows 上容易逼近 260 字符的路径限制，
// 按 rune 截断（不是 byte）以免从中间切坏中文。
const maxSlugRunes = 64

// CreateCollection 在 root 下按 name 建一个新集合目录并初始化，返回集合的绝对路径。
//
// root 不存在会被创建（0700）；同名目录按「空目录复用 → -2..-99 → 时间戳」避让，
// 绝不覆盖已有内容。name 是给用户看的展示名（可中文），落盘目录名由 slugCollectionDir
// 从它推导——两者解耦，`~/.local/share/.../login-api/` 的展示名可以是「登录接口」。
func CreateCollection(root, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("集合名不能为空")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("解析集合位置: %w", err)
	}
	// 0700 是刻意的：清单里存的是明文接口描述，环境文件里可能有明文 header/变量；
	// 父目录只有本用户可进，同机其他用户就翻不到这些文件。
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("创建数据目录失败: %w", err)
	}
	dir, err := createCollectionDir(abs, slugCollectionDir(name))
	if err != nil {
		return "", err
	}
	if err := InitCollection(dir, name); err != nil {
		// 回滚只删"我们自己刚建的那一层空目录"：os.Remove 对非空目录会失败，
		// 所以半初始化的目录（清单已写、环境没建成）会留下来 —— 那正是我们要的：
		// 下次用同样的名字新建时会命中「空目录复用/同名避让」逻辑，内容不丢。
		_ = os.Remove(dir)
		return "", err
	}
	return dir, nil
}

// createCollectionDir 在 root 里按 slug 找一个是空的落点并建出来，返回其路径。
//
// 先试 slug 本身，再 slug-2..slug-99，最后退到带时间戳的名字：`新建集合-2` 比
// `新建集合-20261202-143015` 好读得多，而单人工具里 98 个同名已经不可能出现。
func createCollectionDir(root, slug string) (string, error) {
	for index := 0; index < 99; index++ {
		candidate := slug
		if index > 0 {
			candidate = fmt.Sprintf("%s-%d", slug, index+1)
		}
		dir := filepath.Join(root, candidate)
		// 空目录直接复用：用户可能先手动建好了目录，别在它旁边再堆一个 -2。
		if empty, ok := emptyDir(dir); ok {
			return empty, nil
		}
		if err := os.Mkdir(dir, 0o700); err == nil {
			return dir, nil
		} else if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("创建集合目录失败: %w", err)
		}
	}
	stamp := time.Now().Format("20060102-150405")
	for index := 0; ; index++ {
		candidate := fmt.Sprintf("%s-%s", slug, stamp)
		if index > 0 {
			candidate = fmt.Sprintf("%s-%s-%d", slug, stamp, index+1)
		}
		dir := filepath.Join(root, candidate)
		if err := os.Mkdir(dir, 0o700); err == nil {
			return dir, nil
		} else if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("创建集合目录失败: %w", err)
		}
	}
}

// emptyDir 判断 dir 是不是一个已存在的空目录；是就返回它的绝对路径。
func emptyDir(dir string) (string, bool) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", false
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) > 0 {
		return "", false
	}
	return dir, true
}

// slugCollectionDir 把展示名转成安全的目录名。
//
// 规则与顺序：去首尾空白 → 全角空格按空白处理 → 空白与路径分隔符折叠成 "-" →
// 剔除文件系统与 Windows 不接受的字符 → 折叠连续 "-" → 去掉首尾的 "-" 与 "." →
// 按 rune 截断 → 空结果退回 "collection"。
func slugCollectionDir(name string) string {
	var out strings.Builder
	lastDash := false
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' ||
			r == '"' || r == '<' || r == '>' || r == '|' || unicode.IsControl(r):
			continue
		case unicode.IsSpace(r):
			if !lastDash {
				out.WriteByte('-')
				lastDash = true
			}
		default:
			out.WriteRune(r)
			lastDash = false
		}
	}
	slug := strings.Trim(out.String(), "-.")
	slug = strings.TrimSuffix(slug, ".") // Windows 不允许尾点
	slug = strings.ReplaceAll(slug, "--", "-")
	if runes := []rune(slug); len(runes) > maxSlugRunes {
		slug = strings.Trim(string(runes[:maxSlugRunes]), "-.")
	}
	if slug == "" {
		slug = "collection"
	}
	if isWindowsReservedName(slug) {
		// CON / NUL / COM1 这类名字在 Windows 上建目录会 EINVAL，加个前缀绕开。
		slug = "collection-" + slug
	}
	return slug
}

// isWindowsReservedName 判断名字是否撞上 Windows 的设备名（不区分大小写）。
//
// 这些名字在所有平台上都避开：一条集合目录可能被用户拷到 U 盘再拿到 Windows 上用。
func isWindowsReservedName(name string) bool {
	upper := strings.ToUpper(name)
	switch upper {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(upper) == 4 {
		prefix := upper[:3]
		digit := upper[3]
		if (prefix == "COM" || prefix == "LPT") && digit >= '1' && digit <= '9' {
			return true
		}
	}
	return false
}
