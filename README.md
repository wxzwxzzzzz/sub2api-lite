![Sub2API Lite · 一把密钥，调度整个 OpenAI 账号池。示例中主会话沿用账号 A，两个子代理分别使用 B 和 C。](docs/screenshots/lite-routing.svg)

## GutsAi 开发分支

`codex/lite-v22-1015` 基于 [WildMeowGames/sub2api-lite 1.0.15](https://github.com/WildMeowGames/sub2api-lite/tree/1.0.15)（`7c44970e`）。本分支增加了 New API 站长登录、动态验证码、退出登录和 `/sub/` 下的管理页面、接口与 WebSocket 支持。修改沿用 [LGPL-3.0-or-later](LICENSE)。

本地开发使用 Go 1.27.5、Node.js 24 和 pnpm。在仓库根目录运行 `pnpm --dir frontend install --frozen-lockfile`，然后运行 `pnpm --dir frontend run build`。如需完整的本机实例，安装 Docker Compose 后运行 `python3 lite.py up`。默认控制台位于 `http://127.0.0.1:8081/`。

### 在 New API 中使用多个 Lite 账号池

1. 在 Lite 的「渠道管理 → 新增渠道」填写名称，勾选要调度的账号。选择「全部账号」会自动接收后续新增账号。多个渠道可以共用账号。
2. 在「New API 接入」复制该渠道的地址和独立密钥。在 New API 添加或编辑 `Sub2API` 类型的渠道，填写 Lite 根地址和这把密钥，选好客户分组与模型。原生 Sub2API 适配器会自动添加 `/v1`。
3. New API 按客户分组选择渠道并计费，Lite 按请求密钥选择账号池。更换账号成员时原密钥继续生效，重置密钥后需要在 New API 更新对应渠道。

首次升级自动执行数据库迁移，原密钥和历史记录归入默认 `OpenAI` 渠道。站点使用页面路径白名单时，加入 `/sub/admin/channels` 和管理接口 `/sub/api/v1/admin/channels` 及其子路径。

### 可选的站长登录模式

运行 `python3 lite.py init` 生成本机的 `.env.lite.local`。在该文件中配置以下变量后，使用 Compose 重新构建应用。`LITE_CONSOLE_HOST` 会让 Compose 设置构建参数 `LITE_SITE_BUILD=1`，独立构建前端时也可手动设置此变量。

| 环境变量 | 用途 | 示例值 |
| --- | --- | --- |
| `LITE_CONSOLE_HOST` | 浏览器所用的 HTTPS 主机名 | `console.example.com` |
| `LITE_NEW_API_URL` | 服务端可达的 New API 根地址，用于验证站长身份 | `http://new-api:3000` |
| `LITE_GATEWAY_URL` | 登录后在接入卡片显示的 Lite 内网模型地址 | `http://lite:8080/v1` |

站点模式要求同域的 New API 提供账号密码登录、可选的动态验证码和会话刷新。站长账号须满足 `id=1`、`role=100`、`status=1`。反向代理在 HTTPS 站点上将 `/sub/` 的管理页面、静态资源及 `/sub/api/v1/` 转给 Lite，转发时去掉 `/sub` 前缀，保留站点 Host，设置 `X-Forwarded-Proto` 为 `https`，支持 WebSocket 升级。主站 `/api/user/` 由 New API 处理。模型网关 `/v1/` 供 New API 经私网访问。

## 原版介绍

**Sub2API Lite** 是为单人多账号设计的本机网关。客户端只接一次，Codex 续聊优先复用原账号，开启子代理分流后可按负载分配新子代理。在控制台能看到谁在忙、为什么换号、缓存读了多少。

从卡密入库、批量登录到授权失效自动补登，都能在本机处理。检测到降智时可自动停调，还能按商家和批次追溯，算出每个正常账号的实际成本。

[下载正式版](https://github.com/WildMeowGames/sub2api-lite/releases/latest) · [详细部署](docs/lite-guide.md#安装) · [客户端接入](docs/lite-guide.md#接通第一条请求) · [使用指南](docs/lite-guide.md) · [备份与升级](docs/lite-guide.md#更新与管理)

## 快速启动

准备好 Docker、Compose 和 Python 3.9+。解压正式版源码，在包含 `lite.py` 的目录运行以下命令。macOS 和 Linux 可将 `python` 换成 `python3`。

~~~sh
python lite.py
~~~

打开 [本机主页](http://127.0.0.1:8081/)，添加账号后复制接口地址和密钥。控制台**本机免登录，请勿公开端口**。新装默认开启训练数据共享，需要关闭时请在添加账号前到「系统设置」保存选择。

## 从第一条请求到每个账号的成本

| [主页 · 复制密钥，查看今日用量](docs/lite-guide.md#接通第一条请求) | [账号管理 · 看实时并发和额度重置](docs/lite-guide.md#读懂账号卡片) |
| :--- | :--- |
| [![主页](docs/screenshots/lite-home.png)](docs/screenshots/lite-home.png) | [![账号管理](docs/screenshots/lite-accounts.png)](docs/screenshots/lite-accounts.png) |
| **[运维监控 · 查临时分流和换号原因](docs/lite-guide.md#查换号原因)** | **[使用记录 · 按模型看缓存与花费](docs/lite-guide.md#读懂缓存)** |
| [![账号与上游](docs/screenshots/lite-operations.png)](docs/screenshots/lite-operations.png) | [![用量趋势](docs/screenshots/lite-usage.png)](docs/screenshots/lite-usage.png) |
| **[自动登录 · 批量登录，遇验证接管原窗口](docs/lite-guide.md#接管验证)** | **[商家表现 · 对比降智、封禁与七日成本](docs/lite-guide.md#看懂七日成本)** |
| [![自动登录](docs/screenshots/lite-inventory.png)](docs/screenshots/lite-inventory.png) | [![商家表现](docs/screenshots/lite-merchants.png)](docs/screenshots/lite-merchants.png) |

截图为示例数据，点击可放大。基于 [Sub2API](https://github.com/Wei-Shaw/sub2api) 独立维护，沿用 [LGPL-3.0-or-later](LICENSE)。
