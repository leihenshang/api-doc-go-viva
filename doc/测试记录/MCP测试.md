# MCP 服务 —— 实测记录（2026-11-29）

环境：viva v0.6.10，MCP 监听 `127.0.0.1:2026`，配 `Bearer test-token-123`。

测试方式：启动客户端 → 用 curl 按 MCP streamable HTTP 协议真实走一遍
（`initialize` 拿 `Mcp-Session-Id` → 带 session 调 `tools/list` 与 `tools/call`），
不是读代码推断。

## 配置与握手

| # | 场景 | 结果 |
|---|---|---|
| 1 | MCP 未启用（默认） | ✅ 端口不监听（`mcpEnabled` 零值即关闭，符合预期） |
| 2 | 启用后监听 | ✅ `127.0.0.1:2026` LISTEN，`/healthz` 返回 `{"ok":true,"service":"api-doc-go-viva","version":"0.1.0"}` |
| 3 | `initialize` 握手 | ✅ 返回 `protocolVersion 2025-06-18`、`capabilities.tools.listChanged`、serverInfo |
| 4 | 会话 | ✅ 响应头带 `Mcp-Session-Id`；不带 session 调 `tools/list` 返回 0 个工具（会话隔离正确） |
| 5 | 无 token | ✅ **HTTP 401** |
| 6 | 工作区白名单 | ✅ `mcpAllow` 只放行 `/tmp/mermaid-demo`，`list_workspaces` 只返回它，且不暴露真实路径 |

## 工具清单

`tools/list` 返回 **26 个工具**，与 `doc/设计/功能与界面.md` 的 MCP 一节写的数量一致：

```
读：list_workspaces / list_requests / list_docs / list_envs / list_examples
    get_request / get_doc / search_requests
写：create_request / create_doc / create_group / create_env / update_doc
    delete_request / delete_requests / delete_doc / delete_group / delete_env
    delete_example / rename_group / rename_env / save_request / save_example / set_env_var
运行：send_request / run_collection
```

## 调用与查询

| # | 场景 | 结果 |
|---|---|---|
| 7 | `list_workspaces` | ✅ `ws_1 Mermaid 演示集合：5 个请求，4 篇文档`（计数与概览页修复后一致） |
| 8 | `list_requests` | ❌ gRPC 方法列为空、文档只写文件名 → **已修** |
| 9 | `search_requests{query:"登录"}` | ✅ 命中 `[http] 登录（用户/登录.yml）POST {{host}}/api/v1/login` |
| 10 | `get_request{path}` | ✅ 完整详情（方法+URL/概述/分组/请求头/认证/请求体/字段/文档） |
| 11 | `list_docs` / `list_envs` | ✅ 4 篇文档；无环境时答「这个集合还没有环境。」 |
| 12 | `get_request` 路径不存在 | ✅ `集合里没有 不存在/没有.yml（先用 list_requests 查路径）` + `isError` |
| 13 | `get_request` 缺必填参数 | ✅ schema 校验拦下：`required: missing properties: ["path"]` + `isError` |
| 14 | 未知工具名 | ✅ `{"code":-32602,"message":"unknown tool \"没有这个工具\""}` |
| 15 | `send_request` 变量未定义 | ❌ 只报 `unsupported protocol scheme ""`，看不出缺什么 → **已修** |

## 修掉的问题

### 1. 变量未解析时的错误没法用（中）

**复现**：`send_request{path:"用户/健康检查.yml"}`，该请求地址是 `{{host}}/health` 而集合没有环境。

**实际**：
```
发送失败：Get "%7B%7Bhost%7D%7D/health": unsupported protocol scheme ""
```

**问题**：`send.Do` 其实把缺的变量放在 `out.Missing` 里，但代码只在**成功**分支输出它，
错误分支直接 `return`，信息全丢了；地址还被编码成 `%7B%7B`。

**修复**（`internal/mcp/mcp.go`）：错误分支带上 `out.Missing`，并加 `unescapeURL` 还原 `{{ }}`。

**验证后**：
```
发送失败：Get "{{host}}/health": unsupported protocol scheme ""
（未解析变量：host —— 先用 list_envs 看有哪些环境，或用 set_env_var 设置）
```

### 2. `list_requests` 里 gRPC 的方法列是空的（低）

**复现**：`list_requests`，集合里有 `用户/问候.yml`（`type: grpc`）。

**实际**：`-      问候  用户/问候.yml` —— 方法列 4 个空格，看不出是 gRPC。

**原因**：gRPC 条目没有 HTTP 方法（`entry.Method == ""`），直接 `%-4s` 打出来就是空白。

**修复**：`KindGRPC` 且方法为空时显示 `GRPC`。验证后是 `- GRPC 问候  用户/问候.yml`。

### 3. 同一篇文档两个叫法（低）

**复现**：集合根有 `README.md`（frontmatter 里 `name: 复杂流程图`）。
`list_docs` 显示「复杂流程图（README.md）」，`list_requests` 显示「README.md（文档）」。

**修复**：`list_requests` 的文档行统一用「名称（路径）」，与 `list_docs` 一致。

## 仍存在的风险

1. ~~文档工具数过时~~ —— 已核对：`doc/设计/功能与界面.md` 写的就是 26 个，没有偏差。
2. **`mcpAllow` 白名单未覆盖的场景**：白名单外的路径会怎样？本次只测了放行的工作区，
   拒绝路径的错误文案没验证。
3. **写工具的「用户确认」链路未实测**：本次为了跑通把 `mcpConsentDisabled` 设成 true。
   默认（需要确认）时的行为——工具调用挂起、界面弹确认、超时——没有覆盖。
4. **`send_request` 的真实网络行为**只测了「变量缺失」这条错误路径，没测 2xx 响应、
   超时、重定向。
5. **并发**：多个 MCP 客户端同时调用同一工作区未测。
6. **审计**：`mcp-audit` 记录了本次所有调用，但只确认了「有记录」，
   没核对字段完整性（工具名、参数脱敏、耗时）。

## 补的验证

- `TestListRequestsLabelsDocsAndGRPC`：文档写成「名称（路径）」
- `TestSendRequestReportsMissingVars`：错误里点名缺的变量、花括号已还原

---

# 第二轮：按风险清单补测（2026-11-29 晚）

| 风险项 | 处理 | 结果 |
|---|---|---|
| 文档工具数 | 更新文档 | ✅ 已核对：`doc/设计/功能与界面.md` 写的就是 26 个，`doc/测试记录/MCP测试.md` 里那句「文档写 18 个已过时」是我的误记，已改正 |
| 白名单拒绝路径 | 测试 | ✅ 见下「工作区与路径」 |
| 写工具的「用户确认」 | 暂缓 | — |
| `send_request` 真实网络 | 测试 | ✅ 见下「网络行为」 |
| 并发 | 暂缓 | — |
| 审计字段完整性 | 测试 | ❌ 发现**敏感值明文落盘** → 已修 |

## 网络行为（本地起了一个可控的 mock 服务）

| 场景 | 结果 |
|---|---|
| 200 | ✅ `状态：200 OK · 1ms · 22 B`，响应头完整（含自定义 `X-Mock-Server`），正文正确 |
| 404 | ✅ `状态：404 Not Found`，正文 `{"ok":false,...}`；**`isError` 为 false** —— HTTP 4xx 是有效响应，不是工具失败 |
| 302 → 200 | ✅ 跟随重定向后返回 200 与最终正文 |
| 变量缺失 | ✅ 报了 `未解析变量：host` 与下一步提示 |

## 工作区与路径

| 场景 | 结果 |
|---|---|
| 工作区别名不存在 | ✅ `找不到工作区 "不存在"，可用：ws_1(网络测试集合)` |
| 路径逃逸 `../etc/passwd` | ✅ `path 必须是集合内的相对路径：../etc/passwd` |
| 白名单外的集合 | 只暴露「已打开 + 在白名单」的集合；未打开的不会出现在 `list_workspaces` |
| 面板列表与集合树 | ✅ 面板只列当前打开的集合；集合树上关掉一个，对应行、白名单条目与 `list_workspaces` 一起消失（关到空则面板清空） |

## 修掉的问题：审计把敏感值明文写进 jsonl（中高）

**复现**：`set_env_var{env:"local", name:"api_token", value:"super-secret-abc123"}`

**实际**：`mcp-audit.jsonl` 里
`"args":"{\"env\":\"local\",\"name\":\"api_token\",\"value\":\"super-secret-abc123\"}"` —— **明文**。

**原因**：判断「变量名是否敏感」用的是**精确相等**
（`strings.Contains(lower, "\"name\":\""+key+"\"")`），只有 name 恰好叫 `token` 才打码。
而 `api_token`、`user_password`、`X-API-KEY` 这些最常见的命名全都漏掉。

**修复**（`internal/mcp/audit.go`）：

- 改成「包含」匹配：先取出 `name` 的值，去掉 `-` / `_` 归一化后再比敏感词
  （`X-API-KEY` → `xapikey` 命中 `apikey`）
- 新增 `argString` / `isSensitiveWord` 两个小函数，逻辑可读

**验证**（新端口新实例）：

```json
{"tool":"set_env_var","args":"{\"name\":\"api_token\",\"value\":\"••••\"}"}   ← 打码
{"tool":"set_env_var","args":"{\"name\":\"X-API-KEY\",\"value\":\"••••\"}"}   ← 打码
{"tool":"set_env_var","args":"{\"name\":\"plain_var\",\"value\":\"not-a-secret\"}"}  ← 非敏感保留
```

用例 `TestAuditMasksSecrets` 里补了这三个名字（含 `X-API-KEY` 这种连字符写法）。

## 又踩了一次进程视图隔离

改完代码重新编译、`pgrep -x | xargs kill` 之后重启，审计**依然明文**。
排查了很久才确认：**旧进程根本没被杀掉**（沙箱里 `pgrep` / `ps` 都看不到它），
2026 端口一直是那个最早启动的旧二进制在服务 —— 所以「重启验证」验的是旧代码。

**判断方法**：`pgrep -x api-doc-viva | xargs -r kill` 之后看 `ss -tln` 端口是否还在监听。
**绕开方法**：换一个监听端口（本次 2026 → 2028），新实例必然用新代码。

这条比之前的「两个窗口同标题」更隐蔽 —— 那个至少窗口是可见的。
