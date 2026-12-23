# 变更记录

## Unreleased

### 功能

- 提供 macOS 本地 CLI、离线演示和可选的 Agent Skill。
- 飞书适配器支持识别当前账号、按姓名或企业邮箱查人、发送单聊文本和接收引用回复。
- 支持本地按会话授权、分段等待、取消、超时和消息去重，可选 Codex Hook 处理本地接管。
- 提供 `mazai doctor` 预检、`mazai init` 本机绑定和 `mazai --version` 版本查询。

### 开发与兼容性

- 示例文件移至 `examples/`。配置文件可选，原有 `feishu` 配置段需移除，身份改由本机确认绑定。
- 增加 macOS 离线测试流程，以及 Apple Silicon 和 Intel 的本地打包与校验命令。
