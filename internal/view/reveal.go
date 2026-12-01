package view

// 「打开所在目录」：把集合根目录交给系统文件管理器。
//
// 与「打开集合」的目录选择器不同：那个要用户挑目录，这个只是把已有目录展示出来。

import (
	"os/exec"
	"runtime"
)

// revealDir 用系统默认文件管理器打开 dir。
//
// 优先 gio（走 portal，Wayland 下也正常），退回 xdg-open；macOS / Windows 各用原生命令。
// 只 Start 不 Wait：文件管理器是长期进程，等它会挂住界面。
func revealDir(dir string) error {
	if dir == "" {
		return nil
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", dir)
	case "windows":
		command = exec.Command("explorer", dir)
	default:
		if _, err := exec.LookPath("gio"); err == nil {
			command = exec.Command("gio", "open", dir)
		} else {
			command = exec.Command("xdg-open", dir)
		}
	}
	return command.Start()
}

// revealRoot 打开第 root 个集合的目录。
func (m *Model) revealRoot(root int) {
	if root < 0 || root >= len(m.roots) || m.roots[root].col == nil {
		return
	}
	dir := m.roots[root].col.Dir
	_ = revealDir(dir)
	// 失败不弹窗：文件管理器没装时用户自己会看到「没反应」，
	// 比在界面上抛一句「gio: not found」更少干扰。
}

// repoLabel / repoURL 是「关于」页展示的仓库地址。
//
// 图标按钮的文案与可点击打开的地址都来自这里，改仓库时两处一起改。
const (
	repoLabel = "leihenshang/api-doc-go-viva"
	repoURL   = "https://github.com/leihenshang/api-doc-go-viva"
)

// openURL 用系统浏览器打开一个地址（与 revealDir 同思路：只 Start 不 Wait）。
func openURL(url string) {
	if url == "" {
		return
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if _, err := exec.LookPath("gio"); err == nil {
			command = exec.Command("gio", "open", url)
		} else {
			command = exec.Command("xdg-open", url)
		}
	}
	_ = command.Start()
}
