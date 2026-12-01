# api-doc-go-viva

用 [Viva](https://github.com/vivaui/viva)（Go 优先、原生 GPU 绘制的桌面框架，无 WebView）复刻
api-doc-go 桌面客户端的**可行性验证版**：同一份集合文件、同一个 Go 内核，界面换成 Viva 的原生窗口。

**结论：可行。** 集合格式与 HTTP 执行层原样复用（`api-doc-go-share/collection`），
界面层用 Viva 的声明式 API 写成普通 Go 代码，无头测试能完整驱动「点行 → 点发送 → 断言响应」。

![集合概览：四张数字卡 + 常用动作，固定的「集合」页](doc/图片/viva-overview.png)

![请求页：树里选中请求，右侧地址栏与分段编辑，动作按钮紧跟 URL](doc/图片/viva-request.png)

![文档条目：左栏源码、右栏实时预览](doc/图片/viva-docs.png)

## 跑起来

Go 1.26；Linux 需要可用的 Vulkan 驱动。

```bash
export PATH=$PATH:$HOME/go/bin

bash scripts/check.sh          # 门禁：gofmt + build + vet + test（含无头界面测试）

bin/dev start                  # 构建到 bin/.cache/ 并后台启动，日志 bin/.cache/dev.log
bin/dev status | log | stop | restart
COLLECTION=../api-doc-go-proj ENV_NAME= bin/dev start   # 换集合 / 关环境
```

`GOWORK=off` 只在本机需要：上一级的 `go.work` 只 `use` 三个正式模块，本模块不在其中。
`go.mod` 依赖 `api-doc-go-share` 的正式版本、没有 `replace`，换台机器 `go mod download` 即可构建。

首次启动没给 `-collection` 时，先找上次打开的集合，再回落到示例集合，都没有就打开「尚未打开集合」
首屏（点「打开集合」选目录），不会直接退出——Windows 双击 exe 同理。

## 文档

`doc/` 按 `规范 / 设计 / 测试记录 / 踩坑 / 升级记录 / 问题记录` 分类，全部文档的入口是
[`doc/README.md`](doc/README.md)（含分类索引与「新文档该放哪一类」的判断规则）。常看几篇：

| 文档 | 内容 |
|---|---|
| [`doc/设计/功能与界面.md`](doc/设计/功能与界面.md) | 做了什么、集合树逐项能力、界面截图、组件与图标、UI 基线 |
| [`doc/规范/上手与构建.md`](doc/规范/上手与构建.md) | 怎么跑、多集合根、Windows 构建、`.deb` / NSIS 打包、目录说明 |
| [`doc/规范/测试与验证.md`](doc/规范/测试与验证.md) | 无头用例怎么证明它真的通了、实测数据、框架层面的发现、明确没做的 |
| [`doc/设计/任务清单.md`](doc/设计/任务清单.md) | 未做项（N 编号）、上游待办、明确不做 |
| [`doc/设计/执行计划.md`](doc/设计/执行计划.md) | 各批次的完成表（T 编号）与验收口径 |
| [`doc/设计/mermaid.md`](doc/设计/mermaid.md) | 文档预览渲染 Mermaid：五个方案的取舍、实现原理（切段 + goja 跑 dagre + canvas 绘制）、给 viva 的 PR 建议 |
| [`doc/踩坑/环境与崩溃.md`](doc/踩坑/环境与崩溃.md) | 本机踩过的崩溃、软件 Vulkan 规定、xdotool 截图规则 |
| [`doc/升级记录/viva-0.6.9.md`](doc/升级记录/viva-0.6.9.md) | 升级 v0.6.9 的破坏性变更迁移、已替换的自有实现、没换的项与原因、复查清单 |
| [`doc/升级记录/viva-0.6.10.md`](doc/升级记录/viva-0.6.10.md) | 升级 v0.6.10 的记录：无破坏性变更、skills 差异、新组件的适配评估 |
| [`doc/规范/ime-linux.md`](doc/规范/ime-linux.md) | Linux 下系统输入法打不出中文的原因与证据 |
| [`doc/规范/third-party.md`](doc/规范/third-party.md) | 第三方依赖与许可：直接 / 间接依赖、嵌入的 dagre.min.js、经 viva 引入的图标（Lucide，ISC）、分发义务 |
| [`ui_reference/README.md`](ui_reference/README.md) | Wails 版 UI 参考：截图、metrics、令牌 |

## AI 助手

仓库带 Viva 官方的 `building-with-viva` skill（`.claude/skills/` 与 `.agents/skills/` 各一份只读拷贝，
对应 v0.6.9）：写界面、改交互之前先读它。项目约定、硬规则与提交前检查见 [`AGENTS.md`](AGENTS.md)。

## 许可

本项目采用 **MIT + Commons Clause** 双重许可，完整条款见 [`LICENSE`](LICENSE)。

该许可允许用户免费使用、修改与再分发本项目，包括用于公司内部生产环境，或将其作为组件集成到自有
产品中分发与销售；但依据 Commons Clause 的限制，不得将本软件本身（含更名或仅作表层修改后的版本）
作为商品出售，亦不得以其主要功能为核心对外提供收费服务。如需商业授权，请通过仓库 issue 与作者联系。

补充说明：

- 本许可属于 **source-available** 许可，并非 OSI 所定义的开源许可——Commons Clause 不满足开源定义；
- 版权归作者所有，作者保留随时改用更宽松许可条款的权利；
- 第三方依赖依各自许可独立授权（viva 为 Apache-2.0，goja、dagre 为 MIT 等），本许可不变更其条款，
  详见 [`doc/规范/third-party.md`](doc/规范/third-party.md)；再分发时须保留本许可声明。
