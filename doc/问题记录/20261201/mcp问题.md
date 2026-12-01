MCP调整

1. MCP服务-集合已经勾选了打开了可写，并且关闭了“写操作确认”，但是还会出现弹窗提示确认create_doc,update_doc等
2. ai调用MCP提示成功，实际上页面没有自动刷新，集合树上没有任何展示，修复这个问题，并在集合菜单里添加刷新按钮



## 三、写入过程中遇到的可优化问题（按影响排序）

**1. 文档无法放进分组，请求与文档天然割裂（影响最大）**

`create_doc` 只接受 `name`，我传 `申诉管理/申诉管理接口.md` 直接被拒：

```
文档名不合法: "申诉管理/申诉管理接口.md"
```

只能落到 `docs/`；随后 `list_docs?folder=申诉管理` 返回「没有文档」。结果就是：**目录里只有接口，说明文档跑到 docs 根**，与“建目录→接口+md 放一起”的诉求不符。
建议：`create_doc` 增加 `folder` 参数（或允许 `docs/申诉管理/xxx.md` 这类相对路径）。

**2. 不能写请求体**

`create_request` 传 `body` 直接校验失败：

```
validating "arguments": validating root: unexpected additional properties ["body"]
```

发起申诉、反馈、导出都是 POST，body 才是重点，现在只能写进文档，请求本身是“空壳”。
建议：支持 `body` + `bodyType`（json/raw/form），并支持 `description/docs`。

**3. 搜索不覆盖文档正文**

搜 `通知单号`（文档正文明确有此词）返回「没有匹配「通知单号」的条目」，因为只匹配名称/路径/方法/地址。
建议：把 MD 正文纳入索引，或单独提供 `search_docs`、并在 `search_requests` 的返回里区分命中字段。

**4. workspace 必须先由客户端打开，且别名不稳定**

未打开时所有工具统一报「没有可访问的集合：请在客户端打开一个集合目录」；打开后别名是自动生成的 `ws_1`，而集合名是 `api-doc-go-viva-test`——跨会话别名可能变化。
建议：错误信息里列出“当前可用的别名 + 名称 + 路径”，或在工具层支持按名称/路径解析。

**5. URL 没有环境变量支持**

集合当前「环境（无）」，只能把 `http://127.0.0.1:28083` 写死在 5 条请求里，换环境要逐条改；`create_request` 也不校验 URL 可达性。
建议：`create_request` 支持 `{{baseUrl}}` 占位，并在变量未定义时给出可操作提示（或提供一条默认环境模板）。

**6. 报错信息太粗**

`文档名不合法` 不说明原因（斜杠？非法字符？长度？），需要靠试探。建议返回合法字符集 + 示例。

**7. 不能移动/重命名文件**

`save_request` 只能改名称、方法、地址、请求头，改不了所属分组；`rename_group` 只改显示名（`folder.yml`），目录名不变。目录名或文件名写错只能删了重建。
建议：提供 `move_request`、`rename_request`（同时改文件名）。

**8. 创建返回信息偏弱**

只返回一句“已新建请求 申诉管理/xxx.yml”，没有结构化的 id/groupId，也没有回显最终生效的 url/headers，需要再调 `list_requests` 或 `get_request` 才能确认。

**9. 缺少批量创建**

5 条请求 = 5 次调用，且一次调用一个文件；批量导入一份 OpenAPI/表格的能力缺失（当前只能逐条手搓）。

**10. 目录内不能“说明 + 接口”混排**

OpenCollection 结构决定了 folder 只放请求、`docs/` 只放文档，缺少“频道/页面”概念；对接口文档这种“说明在前、请求在后”的场景不友好。

---

## 处理记录（2026-12-01）

按 M1–M12 逐项落地，M1–M12 均已修复并有测试（M12 的 folder 语义在后续修正中最终落定）。

| 项 | 状态 | 修复位置 | 测试依据 |
|---|---|---|---|
| M1 写操作确认开关语义反了 | 已修复 | `internal/view/dialogs.go`（开关标签改「跳过写操作确认」+ Tooltip；底层 `settings.MCPConsentDisabled` 语义不变）、`internal/view/tips_position_test.go`（提示文案同步） | `internal/view/mcp_write_refresh_test.go::TestMCPSkipConsentSwitch`：无头点开关后 `MCPConsentDisabled==true`，`confirmMCPWrite` 不排队直接返回 nil |
| M2 AI 写入后自动刷新 + 集合菜单刷新按钮 | 已修复 | `internal/mcp/server.go`（Config/ToolOptions 增 `AfterWrite`，仅 `write && err==nil` 调用）、`internal/view/mcp.go`（`changed` 缓冲通道 + 预取 Invalidator 唤醒 + `drainMCPChanged`）、`internal/view/model.go`（初始化通道）、`internal/view/page.go`（帧首 drain）、`internal/view/tree.go`（集合菜单「刷新集合」） | `internal/mcp/afterwrite_test.go::TestAfterWriteOnlyOnSuccess`（读/确认拒绝/失败都不通知，成功通知一次）；`internal/view/mcp_write_refresh_test.go::TestMCPAfterWriteRefreshesTree`、`TestRefreshCollectionMenu`（Snapshot 出现磁盘新增条目） |
| M3 create_doc 支持 folder | 已修复（folder 落盘位置以 M12 的最终语义为准：相对集合根，非 `docs/<folder>/`） | `internal/explorer/doc.go`（新增 `CreateDocIn`，`CreateDoc` 委托；folder 去首尾斜杠、拒绝绝对路径/反斜杠/空/./.. 段）、`internal/mcp/tools_more.go`（`CreateDocArgs.Folder`、`ListDocs` 兼容两种前缀） | `internal/mcp/feature_test.go::TestCreateDocInFolder`：文件落在 `<folder>/接入说明.md`（并断言不落 `docs/申诉管理/`）、`list_docs folder=申诉管理` 命中、`../越界` 与目录不存在均被拒 |
| M4 create_request 支持 body/description/docs | 已修复 | `internal/mcp/tools.go`（`Body/BodyType/Description/Docs` 入参，`parseBodySpec` 映射 none/json/text/raw/form/multipart，form 按 JSON object<string,string> 解析，`SaveRequest` 一次落盘） | `internal/mcp/feature_test.go::TestCreateRequestBodyAndDocs`：json/form 体、概述与详细说明从 `get_request` 读回；坏格式与未知类型报错 |
| M5 搜索覆盖文档正文 | 已修复 | `internal/mcp/tools_more.go`（`entry.Content` 入 haystack，返回行标「命中：正文」或「命中：名称/路径/方法/地址」） | `internal/mcp/feature_test.go::TestSearchCoversDocBody` |
| M6 稳定别名与可操作错误 | 已修复 | `internal/mcp/mcp.go`（`workspaceAlias` = `ws_` + sha256(清理后绝对路径) 前 8 位；`pick` 无工作区提示列出打开目录 + MCP 勾选 + `list_workspaces`）、`internal/mcp/mcp_test.go`（ws_1 断言改为前缀 + 名称） | `internal/mcp/feature_test.go::TestStableWorkspaceAlias`：同目录两次一致、不同目录不同、按名称/别名可解析、空工作区提示含修复路径 |
| M7 URL 支持 {{变量}} 并提示未定义 | 已修复 | `internal/mcp/tools.go`（`urlVarWarning` 合并 globals + 所有环境的 `LoadEnv`，用 `send.Resolve` 取 missing；不拒绝创建，追加「⚠ URL 变量未定义：xxx。用 set_env_var 定义，或改成实际地址。」） | `internal/mcp/feature_test.go::TestURLVariableWarning`：无环境时有提示且请求仍创建；定义变量后提示消失 |
| M8 细化校验错误信息 | 已修复 | `internal/mcp/tools.go`（`checkMCPEntryName`：空/路径分隔符/非法字符具体原因 + 合法字符集示例 + folder 用法；保留「文档名不合法」「名称含非法字符」前缀），`internal/mcp/tools_more.go`（create_doc 复用） | `internal/mcp/feature_test.go::TestDetailedNameErrors`：含 `/` 时提示「路径分隔符」「folder 参数」 |
| M9 move_request / rename_request | 已修复 | `internal/mcp/tools_mutate.go`（新工具，写组；返回新相对路径）、`internal/explorer/mutate.go`（新增 `RenameEntryFile`）、`internal/mcp/server.go`（注册） | `internal/mcp/feature_test.go::TestMoveAndRenameRequest`：移动后新路径可 findRequest；重命名后文件名与 `info.name` 都更新 |
| M10 创建返回结构化信息 | 已修复 | `internal/mcp/tools.go`、`internal/mcp/tools_more.go`（保留「已新建请求/文档 <path>」首行，追加 `path= name= id= group= method= url= headers=`）、`internal/mcp/tools_more_test.go`（解析首行兼容） | `internal/mcp/feature_test.go::TestCreateStructuredReceipt` |
| M11 批量创建 / OpenAPI 导入 | 已修复 | `internal/mcp/tools_batch.go`（`create_requests` 逐条复用 `CreateRequest` 不回滚；`import_openapi` 调 `importers.OpenAPI` + `importers.Write`，返回 Folders/Requests/Notes）、`internal/mcp/server.go`（注册，工具数 26→30；只读隐藏清单同步） | `internal/mcp/feature_test.go::TestBatchCreateAndImportOpenAPI`：批量 2 条落盘；最小 OpenAPI JSON 导入 1 条 |
| M12 目录内说明+接口混排 | 已修复 | 前置核验：B19 + `api-doc-go-share/collection/types.go:90` 已定义 doc 与 request 同级同目录混排；`internal/explorer/collection.go:132-160 scan()` 已把任意目录的 .md（子目录 README 除外）读成条目；`internal/view/tree.go:61-94` 已按 parentDir 混排展示——磁盘格式与展示层无需改动，原「结构限制」结论不成立。修正写入路径：`internal/explorer/doc.go`（`CreateDocIn` 的 folder 从「相对 docs/」改为「相对集合根」的空/多级分组目录，空仍落 docs/；删掉 `os.MkdirAll`，改为 `os.Stat` + `IsDir` 校验，目录不存在/不是目录时明确报出目录名并提示「请先创建目录」；`cleanDocFolder` 加强纯空格、隐藏目录、空段与 . / .. 校验；`filepath.EvalSymlinks` 防止 symlink 越界）；`internal/mcp/tools_more.go`（jsonschema 同步新语义，回执 group 取最终落盘父目录，`list_docs` 双前缀兼容旧位置）；`internal/view/model.go`、`internal/view/tree.go`（createDoc 接受可选 folder，条目行菜单传所在分组、分组菜单传该分组）；`internal/importers/opencollection.go`、`internal/syncengine/collection.go`（导入/同步是重建整棵结构，显式建 docs/，不受 create_doc 不建目录影响）。 | `internal/explorer/doc_test.go`：`TestCreateDocInExistingArbitraryFolder`、`TestCreateDocInNestedFolder`、`TestCreateDocInMissingFolderReportsAndDoesNotCreate`、`TestCreateDocDefaultFolderMissing`、`TestCreateDocDefaultFolderExistsKeepsLegacy`、`TestCreateDocInRejectsIllegalFolders`、`TestCreateDocInRejectsSymlinkEscape`、`TestCreateDocInRejectsFileAsFolder`、`TestCreateDocInRejectsIllegalNames`；`internal/mcp/tools_more_test.go`：`TestCreateDocFolderRelativeToCollectionRoot`、`TestCreateDocMissingFolderErrorViaMCP`、`TestListDocsKeepsLegacyDocsPrefix`；`internal/view/tree_menu_test.go::TestCreateDocInSelectedFolder`。变异验证见交付说明：恢复 `os.MkdirAll` 时「目录不存在」用例 FAIL，改回 `docs/<folder>` 时「任意目录」用例 FAIL，均已恢复。 |

### 实现中发现并处理的偏差

1. `explorer.RenameEntry` 按原设计只改 `info.name`、不改磁盘文件名，与 M9「文件名/Info.Name 都更新」的测试要求冲突。按最小可行方案新增 `explorer.RenameEntryFile`（与 `MoveEntry` 同口径的冲突补号），MCP 侧先调 `RenameEntry` 再调它；未改动 `RenameEntry` 原有语义。
2. `AfterWrite` 回调只塞通道不会触发重绘（实测无头驱动需显式唤醒）。在 `startMCP` 里预先取 `&m.invalidator` 指针，回调只做非阻塞发送 + 唤醒窗口，不触碰 Model 数据。
3. `create_env` / `set_env_var` 原来写入的变量 `Enabled=false`，`LoadEnv` 解析时会被跳过，导致 M7「定义变量后提示消失」不成立；新建的变量现在默认启用。`set_env_var` 更新已有变量时保留用户设定的 Enabled（禁用状态不会被静默重新启用），回执会提示它仍处于禁用状态。
4. M7 提示口径按发送路径取变量（globals + 默认环境，即环境的字典序第一个），不再合并所有环境——否则变量只定义在别的环境时会出现「创建不提示、发送才失败」。提示里注明按哪个环境解析。
5. M10 请求回执的 id 改取文件 `meta.uid`：`Entry.UID` 只对文档有值，请求恒为空。移动 / 重命名回执同样修正。
6. M12 的 folder 语义最终定为「相对集合根」，与 M3 首版「相对 docs/」不同；M3 行已同步标注以 M12 为准。
7. `CreateDocIn` 的 folder 校验比 `create_request` 的 `resolveFolder` 更严：额外拒绝空段、`.`/`..`、隐藏目录与指向集合外的符号链接（`resolveFolder` 会 `Clean` 后放行前两者）。核心语义（相对集合根）一致，严格度不同。
8. 已知边界（本次未改，非回归）：`os.Stat` 的任何错误都归为「目标目录不存在」，权限类错误会得到该文案；`Stat → EvalSymlinks → OpenFile` 存在 TOCTOU 窗口（单用户本机场景可忽略）；`syncengine.CreateDoc` 在 folder 非空时先建 `docs/` 再搬走，会残留空 `docs/`——该行为与 HEAD 一致，非本次引入。

