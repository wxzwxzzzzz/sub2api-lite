![Sub2API Lite · 一把密钥，调度整个 OpenAI 账号池。示例中主会话沿用账号 A，两个子代理分别使用 B 和 C。](docs/screenshots/lite-routing.svg)

**Sub2API Lite** 是为单人多账号设计的本机网关。客户端只接一次，Codex 续聊优先复用原账号，新子代理按负载分流。在控制台能看到谁在忙、为什么换号、缓存读了多少。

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
