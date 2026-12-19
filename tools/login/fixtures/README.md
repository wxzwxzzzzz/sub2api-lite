# 登录接管集成测试

在仓库根目录使用刚构建的本地 Linux 应用镜像。测试项目不发布端口，只使用内部网络、临时数据库和合成资料。模拟登录页会在本机回调后返回 `fixture_complete`，不会兑换真实令牌。请勿将测试脚本挂载到个人实例。

```sh
export LITE_TEST_IMAGE=your-local-image
docker compose -p lite-login-test -f tools/login/fixtures/compose.yaml up -d --pull never --wait
docker compose -p lite-login-test -f tools/login/fixtures/compose.yaml exec -T -u sub2api app node --test tools/login/login.test.mjs
docker compose -p lite-login-test -f tools/login/fixtures/compose.yaml exec -T -u sub2api app node tools/login/fixtures/handoff.e2e.mjs
docker compose -p lite-login-test -f tools/login/fixtures/compose.yaml down
```

端到端脚本需要空白任务表。再次运行时先关闭这个测试项目，再重新启动。使用 PowerShell 时，第一行改为 `$env:LITE_TEST_IMAGE='your-local-image'`。
