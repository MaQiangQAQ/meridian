# 经纬 · Meridian

**在一个中文控制台里管理多台推理节点，让应用通过统一接口调用模型。**

经纬基于 [llama-swap](https://github.com/mostlygeek/llama-swap) 构建。运维人员可以查看 GPU 占用、切换模型、打开节点终端。应用可以通过 OpenAI 兼容接口发起请求，也可以通过 `/v1-ready` 只选择已就绪的对话模型，避免一次聊天触发模型切换。

[查看演练场](#核心优势) · [了解系统架构](#系统架构) · [查看部署示例](deploy/)

## 数据与隐私

| 使用场景 | 数据去向 |
| --- | --- |
| 对话演练场 | 已保存的会话写入当前浏览器的 IndexedDB，可包含对话和图片。共用浏览器时，请在离开前清理会话。 |
| 模型调用 | 网关将请求转发给配置的推理后端。接入远程节点时，输入内容会发往该节点。 |
| Open WebUI | 部署示例将应用数据保存在 Compose 文件旁的 `data/` 目录。备份和共享部署文件时请单独处理该目录。 |

使用 [Open WebUI 模板](deploy/open-webui/docker-compose.example.yml) 前，在模板同目录的 `.env` 中设置 `WEBUI_SECRET_KEY`。可用 `openssl rand -hex 32` 生成，后续重启沿用同一值。示例中的 `sk-meridian-demo` 是客户端占位值。仅当后端只能由可信代理访问，且代理会清除并重新设置身份请求头时，才启用模板中的 Tailscale 单点登录选项。

---

## 核心优势

### 1. 全栈深度中文化与精细交互体验
- **全站原生中文精修**：覆盖侧边栏导航、模型看板、硬件监控、性能曲线、调用记录、API 接入指引、系统设置、全部 10 项演练场、网页终端与 MCP 治理面板，术语统一自然，无生硬机翻。
- **清晰的模型生命周期状态反馈**：新增「启动中 / 准备中 / 启动失败」实时状态指示与加载提示，避免点击大模型启动时界面无响应的焦虑。
- **节点色标与并发槽位指引**：API 接入页自动按资源池分组展示模型并发关系，并一键生成 `curl`、OpenAI Python SDK 及并发异步脚本。

### 2. 10 项全模态演练场 · 按用途严格分类隔离
内置完整的多模态在线演练场，并在前端模型选择器（`modelUtils.ts` + `ModelSelector.svelte`）实现**基于输入/输出模态与能力标签的严格隔离**：
- 语音识别页签**只会看到语音识别模型**，语音合成页签**只会看到语音合成模型**，重排/文档解析/实时语音/生图/生视频各自独立，不再把所有模型混在一个下拉框里；
- 自动清理浏览器缓存中的历史误选，单模型页签打开即自动选中；
- 下拉分组标题全中文展示（`可用模型` / `快捷配置` / `自动路由` / `对等节点`）。

| 演练场任务 | 标准接口协议 | 用途过滤规则 |
| :--- | :--- | :--- |
| **对话（Chat）** | `POST /v1/chat/completions` | 文本/视觉输入 → 纯文本输出（自动排除实时语音模型） |
| **工具/文档对话（Docs）** | `POST /v1/chat/completions` | 具备 `function_calling` 能力且纯文本输出 |
| **图像生成与编辑（Image）** | `POST /v1/images/generations` & `/edits` | 图像输出模态 |
| **视频生成（Video）** | `POST /v1/videos` | 视频输出模态 |
| **文档解析（OCR）** | `POST /v1/documents/parse` | 文档解析输出模态 |
| **语义重排（Rerank）** | `POST /v1/rerank` | `reranker` 能力标签 |
| **语音识别（ASR）** | `POST /v1/audio/transcriptions` | 音频输入 → 纯文本输出 |
| **语音合成（TTS）** | `POST /v1/audio/speech` + `/v1/audio/voices` | 纯文本输入 → 音频输出 |
| **实时语音对话（Realtime）** | `WS /v1/realtime` | 音频输入 + 音频输出（双向流式 PCM） |
| **并发压测（Concurrency）** | 并发流式 `/v1/chat/completions` | 仅限对话模型与自动路由 |

### 3. 桌面级手感的网页多节点终端（Web Terminal）
基于 `xterm.js` 深度补齐了主流桌面终端（VS Code Terminal / iTerm2 / Windows Terminal）的日常交互习惯：
- **智能 `Ctrl+C`**：有选中文本时自动复制并给出轻提示，无选中时照常发送 `^C` 中断信号；
- **无重复粘贴**：原生支持 `Ctrl+V`（Win/Linux）、`Cmd+V`（macOS）、`Ctrl/Cmd+Shift+V` 与鼠标中键粘贴，保留终端多行粘贴保护（bracketed paste）；
- **自定义深色终端右键菜单**：复制、粘贴、全选缓冲区、终端内搜索、清空屏幕、滚动到底部、放大/缩小字号、发送中断信号（`Shift+右键` 可回退浏览器原生菜单）；
- **10,000 行缓冲区即时搜索**：`Ctrl/Cmd+F` 浮层搜索历史输出，支持大小写开关 `Aa`、`Enter` / `Shift+Enter` 上下跳转高亮；
- **字号缩放与会话保持**：`Ctrl/Cmd + / - / 0` 动态缩放并持久化字号；支持 `tmux` 后台保活，刷新页面不中断任务；
- **双重安全门禁**：Tailscale 节点身份实时校验（`tailscaled` LocalAPI WhoIs）+ 独立 scrypt 密码锁。

### 4. 就绪态对话网关（`/v1-ready`）与 Open WebUI 全功能联动
- **防误触发保护**：面向外部对话前端（如 Open WebUI）提供独立的 `/v1-ready` 端点——仅列出当前已 `ready` 的纯对话/视觉对话模型，自动剔除未加载模型以及 ASR / TTS / Realtime / Rerank / 生图 / 生视频 / OCR 模型；若请求未就绪模型直接返回友好中文提示（`503 model_not_ready`），不触发意外的 GPU 驱逐与切换。
- **Open WebUI 一站式联动**：附带完整编排模板，可一键将聊天（`/v1-ready`）、语音输入（ASR）、消息朗读（TTS）、文生图与知识库 RAG 混合检索重排全部接入经纬网关。

### 5. 异构算力矩阵调度、零停机运维与受控 Cluster MCP
- **矩阵编排（Matrix Router）**：通过声明式逻辑表达式灵活定义资源池内的互斥与共存策略，支持异构算力按需启停与多服务常驻并行。
- **零停机运维**：支持 `-watch-config` 配置热重载，以及 `-detach-on-shutdown -adopt-running` 在升级重启网关时无缝接管已运行的推理进程，不中断线上模型。
- **多节点遥测与同源 NAS 代理**：统一看板实时查看各节点 GPU/显存/内存/磁盘/容器与 1 小时历史性能曲线，并支持将局域网存储面板同源反代至控制台。
- **多用户受控 Cluster MCP**：内置支持 RBAC（`viewer` / `operator` / `admin`）、Tailscale 身份强绑定、主机与目录白名单、受保护 GPU 隔离及审计日志的集群 MCP 服务端，便于安全接入 AI 运维客户端。

---

## 系统架构

```mermaid
flowchart TB
    subgraph Clients["多端统一接入"]
        UI["经纬 Web 控制台<br/>(全中文 · 10 项演练场 · 终端 · 监控 · MCP)"]
        OWUI["Open WebUI<br/>(对话 /v1-ready · 语音 · 生图 · RAG 重排)"]
        SDK["OpenAI SDK / 第三方应用 / MCP 客户端"]
    end

    subgraph GW["经纬核心网关 Meridian (Go + Svelte 5 · :19090)"]
        R1["/v1/* 全模态路由 & Matrix 编排"]
        R2["/v1-ready/* 仅就绪对话防误触发代理"]
        R3["/api/cluster/* 多节点硬件遥测与性能曲线"]
        R4["/api/terminal/* Tailscale + 密码锁多节点终端"]
        R5["/api/cluster-mcp RBAC 受控集群 MCP"]
    end

    subgraph Workers["异构计算节点（可按需自由扩展）"]
        N1["主控与常规推理节点<br/>(LLM · VLM · 视频 · 文档 OCR)"]
        N2["多模态扩展计算节点<br/>(图像 · 语义重排 · ASR · TTS · 实时语音)"]
    end

    UI & OWUI & SDK --> GW
    R1 & R2 --> N1 & N2
    R3 & R4 & R5 -.->|SSH / 隧道| N1 & N2
```

---

## 项目结构

```text
meridian/
├── llama-swap.go                       # 网关入口（-ui-dir / -nas-url / -terminal-auth-file / -adopt-running）
├── internal/server/
│   ├── ready_v1.go                     # /v1-ready 就绪态对话过滤与保护中间件
│   ├── cluster.go                      # 多节点与多卡 GPU 遥测、容器分类与性能采样
│   ├── terminal.go                     # Tailscale WhoIs + scrypt 密码锁多节点 Web 终端
│   ├── cluster_mcp.go                  # 多用户 RBAC 受控集群 MCP 与操作审计
│   ├── nas.go                          # 同源 NAS 反向代理
│   └── adopt.go                        # 零停机重启接管运行中模型
├── ui/                                 # 全中文 Svelte 5 + Tailwind v4 + xterm.js 控制台
│   └── src/
│       ├── lib/modelUtils.ts           # 演练场按用途严格过滤引擎
│       ├── components/playground/      # 10 项全模态交互演练场
│       └── routes/                     # ModelsDash / Hardware / Performance / Terminal / Chat / ApiAccess
└── deploy/                             # 脱敏参考部署套件（开箱参考）
    ├── config.example.yaml             # 多资源池全模态 Matrix 配置模板
    ├── services/                       # OpenAI 兼容 TTS / Realtime / Image FastAPI 服务端模板
    ├── scripts/                        # 远端推理服务生命周期包装脚本模板
    ├── systemd/                        # systemd --user 托管与 SSH 隧道模板
    └── open-webui/                     # Open WebUI 全功能联动模板
```

---

## 快速开始

### 1. 构建全中文前端控制台
```bash
cd ui
npm ci
npm run build
```
构建产物输出至 `internal/server/ui_dist/`，既可编译嵌入单个二进制，也可通过 `-ui-dir` 直接挂载实现**零停机前端热更新**。

### 2. 编译并启动经纬网关
```bash
go test ./internal/server/...
go build -o bin/meridian .

cp deploy/config.example.yaml config.yaml
# 按你的实际模型服务与节点信息修改 config.yaml 后先做语法与矩阵校验：
./bin/meridian -config config.yaml -validate

# 启动网关（推荐开启热重载与重启接管）
./bin/meridian \
  -config config.yaml \
  -listen 127.0.0.1:19090 \
  -ui-dir internal/server/ui_dist \
  -watch-config \
  -detach-on-shutdown \
  -adopt-running
```

### 3. 配套多模态服务与 Open WebUI 联动
- **音频 / 实时语音 / 图像服务端参考实现**：见 [`deploy/services/`](deploy/services/)（含 `tts_server.py`、`omni_realtime_server.py`、`image_server.py`）。
- **Open WebUI 联动编排**：见 [`deploy/open-webui/docker-compose.example.yml`](deploy/open-webui/docker-compose.example.yml)。
- **常驻服务托管模板**：见 [`deploy/systemd/`](deploy/systemd/)。

---

## 致谢与许可

本项目基于开源项目 [mostlygeek/llama-swap](https://github.com/mostlygeek/llama-swap)（MIT License）构建与深度定制，沿用 [MIT License](LICENSE.md)。
