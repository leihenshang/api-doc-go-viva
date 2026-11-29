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

`tools/list` 返回 **26 个工具**（文档里写的 18 个已过时）：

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

1. **文档工具数是 18，实际 26** —— `doc/` 与 README 里的清单过时了，容易误导接入方。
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
