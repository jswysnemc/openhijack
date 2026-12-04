# OpenHijack

本地 HTTPS/HTTP 代理服务器，支持自定义本地劫持域名、请求体与请求头覆写、最小侵入透明透传以及资源内嵌的图形化 Web 控制台。既可让仅支持固定服务商（如 OpenAI）的客户端（如 Trae IDE）接入自选上游，也可作为低侵入本地网关为 OpenCode Go 等上游补充必需请求头与请求体字段。

## 工作原理

```
客户端 → https://<hijack_host>:443 (默认 api.openai.com)
               ↓ (hosts 劫持)
       127.0.0.1:443 (本地 HTTPS 代理，附带内嵌 Web 控制台)
               ↓ (按规则覆写请求体/请求头并转发)
       https://your-upstream-provider/v1/...
```

1. 生成自签名 CA 证书（CN=OpenHijack_CA），按配置的 `hijack_host` 签发服务器证书
2. 安装 CA 到系统信任库
3. 修改系统 `hosts`，将 `hijack_host` 指向 `127.0.0.1` 与 `::1`
4. 在本地 443 端口启动 HTTPS 代理，同时在 `127.0.0.1:18080` 启动图形化 Web 控制台
5. 根据工作模式拦截或透明转发请求：
   - **最小侵入 · 透明模式**：保留客户端原始 `model`，透明透传 `/v1/models` 与客户端 `Authorization`，关闭提示词拦截，仅应用配置的请求体与请求头覆写
   - **模型映射 · 劫持模式**：`GET /v1/models` 返回映射模型，`POST /v1/chat/completions` 重写模型 ID 并使用配置组上游密钥
6. 停止时自动清理 `hosts` 条目与系统 CA 信任

## 功能

- 请求体覆写：支持 JSON 深度合并、点分路径字段剥离（`body_delete_fields`）与开关控制
- 请求头覆写：支持自定义上游请求头（如 OpenCode Go 必需的 `x-opencode-session`、`User-Agent`、`x-opencode-client`）及 `{{session_id}}` 稳定会话占位符
- 最小侵入透明模式：可独立控制模型透明、鉴权透明与提示词透明
- 自定义本地劫持域名（`hijack_host`）：自动联动 `hosts` 写入、更新、清理与服务器证书签发
- 内嵌静态资源的图形化 Web 控制台（单一可执行文件，零外部前端依赖）：
  - 上游配置组增删改查、快速切换与保存后即时热重载
  - 可视化字段表与 JSON 源码双模式请求体编辑，内置 OpenCode Go 等一键预设
  - 获取上游模型列表与一键实测上游对话
  - 自动生成 Linux / macOS (Bash)、Windows (PowerShell)、Windows (CMD) 的 `curl` 测试命令（支持 `127.0.0.1` 与劫持域名切换）
  - 实时覆写模拟预览、系统提示词覆盖管理与最近 100 条请求快照查看
- SSE 流式 / 非流式响应透传与自动转换
- 自动 CA 证书生成与多平台系统信任库安装（Arch Linux / Debian / Ubuntu / RHEL / Fedora / macOS / Windows）

## 构建

```bash
go build -o openhijack ./cmd/openhijack/
```

前端静态资源通过 Go `embed` 直接编译进单一可执行文件，运行时无需额外资源目录。

## 使用

### 方式一：通过 Web 控制台初始化与配置（推荐）

```bash
./openhijack web
```

首次运行会自动创建默认配置文件并在 `http://127.0.0.1:18080` 打开图形化配置界面，可直接在浏览器中完成劫持域名、上游地址、OpenCode Go 预设、请求体/请求头覆写配置及上游连通性测试。

也可以仅生成配置模板后手动编辑：

```bash
./openhijack init
```

### 方式二：权限提升启动（HTTPS 劫持模式）

```bash
./openhijack elevate
```

自动完成权限提升、证书生成、CA 安装、`hosts` 修改，并同时启动本地 HTTPS 代理与内嵌 Web 控制台（`http://127.0.0.1:18080`）。在 Web 控制台修改配置后点击“保存并生效”会即时热重载（修改 `hijack_host` 需重启以重新写入 `hosts` 并签发证书）。

### 方式三：手动 sudo 启动

```bash
sudo ./openhijack serve
```

如需指定配置文件，可传 `--config` 或保留环境变量 `OPENHIJACK_CONFIG`。

### 方式四：纯 HTTP 调试模式

```bash
./openhijack serve --http --port 8787
```

不需要 root 权限，不修改 `hosts` 与系统证书，同时启动代理（`127.0.0.1:8787`）与 Web 控制台（`127.0.0.1:18080`）。

### 查看路径与清理安装痕迹

```bash
./openhijack paths
./openhijack cleanup
```

`cleanup`（同义命令 `uninstall`）会移除 `hosts` 条目、系统 CA 信任、本地证书文件及 `hosts` 备份。

## 命令行选项

```
openhijack init [选项]
  --config string              配置文件路径
  --force                      覆盖已存在的配置文件

openhijack web [选项]
  --addr string                Web 控制台监听地址 (默认: 127.0.0.1:18080)
  --config string              配置文件路径

openhijack serve [选项]
  --host string                监听地址 (默认: 所有接口)
  --port int                   监听端口 (默认: 443)
  --config string              配置文件路径
  --web-addr string            内嵌 Web 控制台监听地址 (默认: 127.0.0.1:18080)
  --no-web                     禁用伴随启动的 Web 控制台
  --http                       使用纯 HTTP 模式 (不使用 TLS)
  --no-manage                  不自动管理证书和 hosts
  --debug                      调试模式 (打印请求头/请求体)
  --disable-ssl-strict-mode    禁用上游 TLS 证书校验
  --force-stream               强制使用流模式

openhijack cleanup
  移除 hosts、系统 CA 和本地证书文件
```

## 配置文件

默认路径：`~/.config/openhijack/config.toml`

可通过 `--config` 参数或 `OPENHIJACK_CONFIG` 环境变量指定。

### 示例：OpenCode Go 订阅直连（最小侵入透明模式）

```toml
hijack_host = "api.openai.com"
mapped_model_id = "my-model"
auth_key = "your-auth-key"
current_config_index = 0

[[config_groups]]
name = "opencode-go"
provider = "openai_chat_completion"
api_url = "https://opencode.ai/inference/go/openai"
middle_route = "/v1"
transparent_model = true
passthrough_auth = true
disable_prompt_capture = true

[config_groups.body_overrides]
prompt_cache_key = "{{session_id}}"

[config_groups.body_overrides.stream_options]
include_usage = true

[config_groups.header_overrides]
x-opencode-session = "{{session_id}}"
x-opencode-client = "openhijack-agent"
User-Agent = "openhijack-coding-agent/1.0"
```

### 示例：多上游模型映射模式

```toml
hijack_host = "api.openai.com"
mapped_model_id = "my-model"
auth_key = "your-auth-key"
current_config_index = 0

[[config_groups]]
name = "provider-a"
provider = "openai_chat_completion"
api_url = "https://provider-a.example.com/api"
model_id = "model-a"
api_key = "your-provider-a-api-key"
middle_route = "/v1"
body_delete_fields = ["temperature"]

[config_groups.body_overrides]
reasoning_effort = "high"
```

目前支持 `openai_chat_completion`（别名 `openai`）。`openai_response`、`anthropic`、`gemini` 暂未实现。

| 字段 | 说明 |
|------|------|
| `hijack_host` | 本地 `hosts` 与证书劫持域名，默认 `api.openai.com`（支持填 URL 自动提取主机名） |
| `mapped_model_id` | 映射模式下对客户端暴露的模型 ID |
| `auth_key` | 本地代理鉴权密钥（留空或启用 `passthrough_auth` 时不拦截） |
| `current_config_index` | 当前生效的配置组索引（从 0 开始） |
| `prompt_cache_bucket_id` | 可选会话哈希桶标识，用于隔离 `{{session_id}}` 命名空间 |
| `config_groups[].name` | 配置组名称 |
| `config_groups[].provider` | 上游服务商类型（当前支持 `openai_chat_completion`） |
| `config_groups[].api_url` | 上游 API 基础地址 |
| `config_groups[].model_id` | 上游实际模型 ID（透明模式下可留空） |
| `config_groups[].api_key` | 上游 API 密钥（留空或启用 `passthrough_auth` 时透传客户端密钥） |
| `config_groups[].middle_route` | 中间路由路径（通常为 `/v1`） |
| `config_groups[].transparent_model` | 为 `true` 时保留客户端原始 `model` 并透明透传 `/v1/models` |
| `config_groups[].passthrough_auth` | 为 `true` 时跳过本地鉴权并将客户端 `Authorization` 原样透传上游 |
| `config_groups[].disable_prompt_capture` | 为 `true` 时关闭系统提示词捕获与覆盖 |
| `config_groups[].body_overrides` | 请求体 JSON 深度合并覆写表，支持 `{{session_id}}` 占位符 |
| `config_groups[].body_delete_fields` | 转发前剥离的字段路径列表（支持点分嵌套路径如 `reasoning.effort`） |
| `config_groups[].body_override_disabled` | 为 `true` 时临时停用当前组的请求体覆写 |
| `config_groups[].header_overrides` | 发往上游的自定义请求头覆写表，支持 `{{session_id}}` 占位符 |
| `config_groups[].header_override_disabled` | 为 `true` 时临时停用当前组的请求头覆写 |

## 文件路径

| 路径 | 说明 |
|------|------|
| `~/.config/openhijack/config.toml` | 配置文件 |
| `~/.local/share/openhijack/ca/ca.crt` | CA 证书 |
| `~/.local/share/openhijack/ca/ca.key` | CA 私钥 |
| `~/.local/share/openhijack/ca/<hijack_host>.crt` | 服务器证书 |
| `~/.local/share/openhijack/ca/<hijack_host>.key` | 服务器私钥 |
| `~/.local/share/openhijack/hosts.backup` | hosts 文件备份 |

## Trae 配置

在 Trae 中选择 OpenAI 服务商，填入：

- API Key：配置文件中的 `auth_key`（透传鉴权模式下填上游真实 API Key）
- Model：配置文件中的 `mapped_model_id`（透明模式下直接填上游模型名）

Trae 发出的请求会被本地代理拦截，应用配置好的覆写规则后转发到实际上游。

## 依赖

- Go 1.26+
- `github.com/BurntSushi/toml`
- 运行时证书工具：`trust` (Arch Linux) / `update-ca-certificates` (Debian) / `security` (macOS) / `certutil` (Windows)

## Friendly Links

- [linux.do](https://linux.do)
