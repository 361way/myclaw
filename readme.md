## 产品设计要点

1. 参考 openclaw 小龙虾和 Hermes 小龙虾的架构设计和理念，创建一个新的功能更简洁的龙虾项目，使用 Golang 编写，以便最终交付为单个二进制文件，可放到任意机器上运行。
2. 兼容 OpenClaw 现有 `skillhub` 里的插件，但整体简化；当前默认支持 QQ 通道，并逐步补齐官方 `q.qq.com` 机器人能力，其他 channel 后续通过 plugin 方式扩展。
3. 所有敏感数据信息参考 vault 理念存储，包括模型、key、密码等；写入后默认无法直接查看，只能通过 vault API 搭配额外密码获取原文。
4. 最终目标是多租户模式：每个租户有自己的技能库和模型配置；支持用户级配置和系统级配置，用户级覆盖系统级，但系统桌面可锁定模型、token 和并发；租户间必须 sandbox 隔离。

## 当前实现阶段

当前仓库已经先落地 **单用户模式**，多租户只预留了模式和目录结构，暂未启用。

### 已实现能力

- **单二进制服务**：`cmd/myclaw` 启动一个本地 HTTP 服务，默认工作目录就是当前目录。
- **单用户配置模型**：保留系统级配置与用户级配置，系统级锁定 `defaultProvider`、`defaultModel`、`maxTokens`、`maxConcurrency`、`allowedChannels`、`providers`、`qqOfficial`，用户侧只能覆盖昵称、运行提示词、偏好技能等字段。
- **Provider 配置**：系统配置里正式支持多个模型 provider，包含 provider 名称、类型、Base URL、API Key 对应的 vault secret 名称、可用模型列表、启用状态。
- **Vault 存储**：敏感数据不会直接明文展示，只能通过额外密码解密读取；provider 的真实 key、QQ 机器人 `AppSecret/BotSecret` 建议全部只放在 Vault 中。
- **插件扫描**：默认扫描 `plugins/` 目录下的 `plugin.json`、`manifest.json`、`skill.json`，兼容简化版 skillhub/plugin manifest。
- **QQ 通道**：同时内建一个 `qq` / `onebot-v11` 占位通道，以及一个 `qq-official` / `qq-bot-webhook` 官方通道描述。
- **QQ 官方机器人能力**：支持 `q.qq.com` / `bot.q.qq.com` 官方 webhook 回调验证、Ed25519 验签、Access Token 获取、单聊/群聊文本消息发送测试接口。
- **多租户预留**：`mode` 字段已经支持 `single` / `multi-tenant`，但本阶段 API 只允许 `single` 模式运行。

### 目录说明

- `cmd/myclaw`：程序入口
- `internal/app`：应用服务层
- `internal/httpapi`：HTTP API
- `internal/store`：本地状态持久化
- `internal/vault`：敏感信息加密存储
- `internal/plugin`：插件扫描与通道注册
- `internal/qqofficial`：QQ 官方机器人 webhook / token / OpenAPI 运行时
- `plugins/example-qq-echo`：示例插件 manifest

### 配置文件说明

- `data/state.json`：普通配置，包含默认 provider / 默认模型 / provider 列表 / token 与并发限制 / 插件目录 / `qqOfficial` 等
- `data/vault.json`：敏感信息密文，包含 API Key、密码、QQ 官方机器人 secret 等；默认无法直接查看明文

### Provider 配置结构

`PUT /api/v1/config/system` 支持以下 provider 结构：

```json
{
  "defaultProvider": "openai",
  "defaultModel": "gpt-4.1-mini",
  "providers": [
    {
      "name": "openai",
      "type": "openai",
      "baseURL": "https://api.openai.com/v1",
      "apiKeySecret": "openai.apiKey",
      "models": ["gpt-4.1-mini", "gpt-4.1", "gpt-4o-mini"],
      "enabled": true
    },
    {
      "name": "deepseek",
      "type": "deepseek",
      "baseURL": "https://api.deepseek.com",
      "apiKeySecret": "deepseek.apiKey",
      "models": ["deepseek-chat", "deepseek-reasoner"],
      "enabled": true
    }
  ]
}
```

字段说明：

- `name`：provider 的唯一名称，用于在系统内部引用
- `type`：provider 类型，当前支持 `openai`、`azure-openai`、`anthropic`、`google`、`deepseek`、`custom`
- `baseURL`：该 provider 的访问地址
- `apiKeySecret`：该 provider 的 API Key 在 Vault 中对应的 secret 名称
- `models`：该 provider 对外允许使用的模型列表
- `enabled`：是否启用该 provider

### QQ 官方机器人配置结构

`PUT /api/v1/config/system` 中的 `qqOfficial` 结构如下：

```json
{
  "qqOfficial": {
    "enabled": true,
    "appId": "你的机器人 AppID",
    "appSecretSecret": "qqofficial.appSecret",
    "botSecretSecret": "qqofficial.botSecret",
    "callbackPath": "/api/v1/channels/qq-official/callback",
    "openAPIBaseURL": "https://sandbox.api.sgroup.qq.com",
    "sandbox": true
  }
}
```

字段说明：

- `enabled`：是否启用官方 QQ 机器人能力
- `appId`：`q.qq.com` / `bot.q.qq.com` 后台分配的机器人 AppID
- `appSecretSecret`：用于 `getAppAccessToken` 的 `AppSecret` 在 Vault 里的 secret 名称
- `botSecretSecret`：用于 webhook 验签和回调地址验证的 `BotSecret` 在 Vault 里的 secret 名称；若留空会自动回退到 `appSecretSecret`
- `callbackPath`：固定使用的回调路径，默认 `/api/v1/channels/qq-official/callback`
- `openAPIBaseURL`：官方 OpenAPI 地址；沙箱建议 `https://sandbox.api.sgroup.qq.com`，正式环境建议 `https://api.sgroup.qq.com`
- `sandbox`：是否使用沙箱环境

### 运行方式

先拉取依赖并启动：

```bash
go mod tidy
go run ./cmd/myclaw --addr :8080 --home .
```

启动后可以访问以下接口：

- `GET /healthz`
- `GET /api/v1/mode`
- `GET /api/v1/config/effective`
- `PUT /api/v1/config/system`
- `PUT /api/v1/config/user`
- `GET /api/v1/vault/items`
- `POST /api/v1/vault/items`
- `POST /api/v1/vault/reveal`
- `GET /api/v1/plugins`
- `GET /api/v1/channels`
- `GET /api/v1/channels/qq-official/status`
- `POST /api/v1/channels/qq-official/unlock`
- `POST /api/v1/channels/qq-official/callback`
- `POST /api/v1/channels/qq-official/messages/c2c`
- `POST /api/v1/channels/qq-official/messages/group`

### 官方 QQ 机器人接入步骤

#### 1. 先把 provider key 写入 Vault

```bash
curl -X POST http://127.0.0.1:8080/api/v1/vault/items \
  -H 'Content-Type: application/json' \
  -d '{"name":"openai.apiKey","value":"sk-demo","password":"password123","description":"OpenAI API Key"}'
```

#### 2. 再把 QQ 官方机器人的 `AppSecret` / `BotSecret` 写进 Vault

```bash
curl -X POST http://127.0.0.1:8080/api/v1/vault/items \
  -H 'Content-Type: application/json' \
  -d '{"name":"qqofficial.appSecret","value":"APP_SECRET","password":"password123","description":"QQ Official App Secret"}'

curl -X POST http://127.0.0.1:8080/api/v1/vault/items \
  -H 'Content-Type: application/json' \
  -d '{"name":"qqofficial.botSecret","value":"BOT_SECRET","password":"password123","description":"QQ Official Bot Secret"}'
```

#### 3. 更新系统配置，启用 `qqOfficial`

```bash
curl -X PUT http://127.0.0.1:8080/api/v1/config/system \
  -H 'Content-Type: application/json' \
  -d '{
    "defaultProvider": "openai",
    "defaultModel": "gpt-4.1-mini",
    "maxTokens": 32000,
    "maxConcurrency": 4,
    "providers": [
      {
        "name": "openai",
        "type": "openai",
        "baseURL": "https://api.openai.com/v1",
        "apiKeySecret": "openai.apiKey",
        "models": ["gpt-4.1-mini", "gpt-4.1", "gpt-4o-mini"],
        "enabled": true
      }
    ],
    "qqOfficial": {
      "enabled": true,
      "appId": "你的机器人AppID",
      "appSecretSecret": "qqofficial.appSecret",
      "botSecretSecret": "qqofficial.botSecret",
      "callbackPath": "/api/v1/channels/qq-official/callback",
      "openAPIBaseURL": "https://sandbox.api.sgroup.qq.com",
      "sandbox": true
    }
  }'
```

#### 4. 启动后把 QQ 官方 secret 解锁到内存

> 由于 Vault 设计要求额外口令，服务启动后需要先执行一次解锁，官方 webhook 验签与 Access Token 获取才能正常工作。

```bash
curl -X POST http://127.0.0.1:8080/api/v1/channels/qq-official/unlock \
  -H 'Content-Type: application/json' \
  -d '{"appSecretPassword":"password123","botSecretPassword":"password123"}'
```

#### 5. 在 `q.qq.com` / `bot.q.qq.com` 配置回调地址

- 回调地址使用：`https://你的域名/api/v1/channels/qq-official/callback`
- 官方要求 **HTTPS**，并且端口需要使用 `80`、`443`、`8080`、`8443` 之一
- 推荐先在 **沙箱环境** 配置回调和事件监听

#### 6. 查看当前官方 QQ 状态

```bash
curl http://127.0.0.1:8080/api/v1/channels/qq-official/status
```

#### 7. 手动测试发送单聊 / 群聊消息

单聊：

```bash
curl -X POST http://127.0.0.1:8080/api/v1/channels/qq-official/messages/c2c \
  -H 'Content-Type: application/json' \
  -d '{"openid":"USER_OPENID","content":"hello from myclaw"}'
```

群聊：

```bash
curl -X POST http://127.0.0.1:8080/api/v1/channels/qq-official/messages/group \
  -H 'Content-Type: application/json' \
  -d '{"groupOpenid":"GROUP_OPENID","content":"hello from myclaw"}'
```

如果你是在 webhook 事件里做 **被动回复**，可以额外携带：

- `msgId`
- `eventId`
- `msgSeq`

### 当前限制

- 当前只支持**系统级**管理 provider 和 `qqOfficial`，用户级还不能单独配置它们
- `providers` 和 `qqOfficial` 都是**整体更新**，不是局部 patch
- 自动回复目前采用**单轮无会话历史**模式：收到 `C2C_MESSAGE_CREATE`、`GROUP_AT_MESSAGE_CREATE`、`AT_MESSAGE_CREATE` 后，会异步调用当前默认模型并发送文本回复
- Vault secret 目前是**内存解锁**模式，服务重启后需要重新调用一次 `unlock`
- 官方机器人消息里如果要带 URL，仍需在 `q.qq.com` 后台配置消息 URL 白名单

### 下一步进入多租户时建议扩展

- 为 `tenant` 引入独立的数据目录与 Vault 命名空间
- 把系统级配置拆成平台策略与租户策略
- 为 provider、插件、技能库、会话上下文增加 tenant 级隔离
- 把 `qqOfficial` 的 token 缓存、回调签名状态和事件路由也做成 tenant 级隔离
- 增加租户鉴权与审计日志
