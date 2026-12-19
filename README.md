# Sub2API Lite

原版 [Sub2API](https://github.com/Wei-Shaw/sub2api) 面向多人中转站。Lite 专为单人多账号优化，**一把 API Key，用好整个 OpenAI 账号池**。

- **账号托管**　采购后粘贴卡密入库，一键批量登录。需要验证时手动接管，授权失效自动补登，降智自动停调。
- **高缓存命中**　Codex 续聊优先回到原账号，复用上下文缓存。
- **降低降智风险**　新会话自动分流，避免并发集中在一个账号上。
- **成本追踪**　按商家和批次回看降智、封禁，算清每个正常账号的实际成本。

![卡密入库后批量登录，展开账号可查看自动补登记录（示例数据）](docs/screenshots/lite-inventory.png)

![账号管理高亮正在处理请求的账号，显示额度和降智停调状态（示例数据）](docs/screenshots/lite-accounts.png)

本机免登录，请勿公开端口 · 新装默认开启训练数据共享 · [使用指南](docs/lite-guide.md) · [LGPL-3.0-or-later](LICENSE)
