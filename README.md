# Sub2API Lite

## GutsAi 开发分支

`codex/gutsai` 基于 [WildMeowGames/sub2api-lite 1.0.7](https://github.com/WildMeowGames/sub2api-lite/tree/1.0.7)（`8db7ce85`）。2026-12-20 的修改增加了 New API 站长登录、动态验证码、退出登录和 `/sub/` 下的管理页面、接口与 WebSocket 支持。修改沿用 [LGPL-3.0-or-later](LICENSE)。

本地开发使用 Go 1.27.5、Node.js 24 和 pnpm。在仓库根目录运行 `pnpm --dir frontend install --frozen-lockfile`，然后运行 `pnpm --dir frontend run build`。如需完整的本机实例，安装 Docker Compose 后运行 `python3 lite.py up`。默认控制台位于 `http://127.0.0.1:8081/`。

### 可选的站长登录模式

运行 `python3 lite.py init` 生成本机的 `.env.lite.local`。在该文件中配置以下变量后，使用 Compose 重新构建应用。`LITE_CONSOLE_HOST` 会让 Compose 设置构建参数 `LITE_SITE_BUILD=1`，独立构建前端时也可手动设置此变量。

| 环境变量 | 用途 | 示例值 |
| --- | --- | --- |
| `LITE_CONSOLE_HOST` | 浏览器所用的 HTTPS 主机名 | `console.example.com` |
| `LITE_NEW_API_URL` | 服务端可达的 New API 根地址，用于验证站长身份 | `http://new-api:3000` |
| `LITE_GATEWAY_URL` | 登录后在接入卡片显示的 Lite 内网模型地址 | `http://lite:8080/v1` |

站点模式要求同域的 New API 提供账号密码登录、可选的动态验证码和会话刷新。站长账号须满足 `id=1`、`role=100`、`status=1`。反向代理在 HTTPS 站点上将 `/sub/` 的管理页面、静态资源及 `/sub/api/v1/` 转给 Lite，转发时去掉 `/sub` 前缀，保留站点 Host，设置 `X-Forwarded-Proto` 为 `https`，支持 WebSocket 升级。主站 `/api/user/` 由 New API 处理。模型网关 `/v1/` 供 New API 经私网访问。

## 原版介绍

原版 [Sub2API](https://github.com/Wei-Shaw/sub2api) 面向多人中转站。Lite 专为单人多账号优化，**一把 API Key，用好整个 OpenAI 账号池**。

- **账号托管**　采购后粘贴卡密入库，一键批量登录。需要验证时手动接管，授权失效自动补登，降智自动停调。
- **高缓存命中**　Codex 续聊优先回到原账号，复用上下文缓存。
- **降低降智风险**　新会话自动分流，避免并发集中在一个账号上。
- **成本追踪**　按商家和批次回看降智、封禁，算清每个正常账号的实际成本。

![卡密入库后批量登录，展开账号可查看自动补登记录（示例数据）](docs/screenshots/lite-inventory.png)

![账号管理高亮正在处理请求的账号，显示额度和降智停调状态（示例数据）](docs/screenshots/lite-accounts.png)

本机免登录，请勿公开端口 · 新装默认开启训练数据共享 · [使用指南](docs/lite-guide.md) · [LGPL-3.0-or-later](LICENSE)
