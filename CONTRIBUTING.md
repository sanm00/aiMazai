# 参与贡献

欢迎改进文档、复现问题或实现新的 IM 渠道。请先阅读[使用手册](docs/usage.md)与[模块说明](docs/development.md)。

本仓库只维护通用 CLI、本地服务、共享 Skill 和 IM 渠道适配器。宿主原生插件及其专用会话接续逻辑放在独立项目中。详见[项目范围](docs/development.md#项目范围)。

## 报告问题

- 请附上 macOS、芯片架构、Go 和 Mazai 版本。涉及飞书时再附 lark-cli 版本。
- 尽量用 `mazai serve` 和 `--via demo` 复现，写出最少步骤、预期行为和实际结果。
- 去掉真实消息、身份标识、仓库私有路径、个人邮箱和凭据。安全问题请参照 [SECURITY.md](SECURITY.md) 私下报告。

## 提交变更

1. 在独立分支上完成一个目标。新增依赖、改变授权边界或修改命令输出前，请先说明用例和兼容性影响。
2. 修复行为时添加能复现问题的测试。使用模拟渠道、合成事件和临时目录，禁止在测试中要求真实飞书登录或向真实用户发消息。
3. 修改公开命令、配置或状态时同步更新文档、示例和 [CHANGELOG](CHANGELOG.md) 的 Unreleased 部分。
4. 在 macOS 上执行 `make fmt` 与 `make check`。提交前检查差异，确认未带入构建产物、身份记录或本机配置。
5. 在 PR 中写清变更动机、验证命令和未覆盖的场景。无法运行某项测试时，请说明原因。

项目使用 [MIT 许可证](LICENSE)。请仅提交你有权贡献的内容。

## English

This repository maintains the shared CLI, local service, Skill and IM adapters. Develop native agent plugins and host-specific session resumption in separate projects.

Use the offline demo and synthetic messages to reproduce problems. Remove personal data, credentials and private repository details. For sensitive reports see [SECURITY.md](SECURITY.md). Keep each PR focused, include a regression test for behavior changes, and update the docs and changelog as needed. Run `make fmt` and `make check` on macOS and describe any untested paths. Tests must work without live Feishu credentials.
