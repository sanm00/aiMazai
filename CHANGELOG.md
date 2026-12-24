# 变更记录

## Unreleased

## v0.2.0 (2026-12-24)

### 提前授权

- 对 Agent 说“做完让马仔告诉我”，Skill 会在任务开始时调用 `mazai authorize`。授权本身不发送消息。稳定会话可复用授权，没有稳定会话 ID 时使用 24 小时内有效的一次性编号。
- 任务完成时 `ask` 不再弹窗。授权有效时，在飞书引用原消息回复即可继续。授权缺失、撤销或服务重启后，马仔仅向本人发送一条标明无法回复的通知，返回 `notification_only: true`。
- 单向通知和向同事分享结果仍用 `send`，无需会话授权。

### 从 v0.1.0 升级

- 下载与 Mac 匹配的 `darwin-arm64`（Apple Silicon）或 `darwin-amd64`（Intel）压缩包，使用 `mazai-v0.2.0-SHA256SUMS` 核对 SHA-256。安装包未使用 Apple Developer ID 签名，也未提交 Apple 公证。
- 让正在等待的请求结束，执行 `mazai stop`。替换 CLI，更新并重新加载随包提供的 Skill。用 `mazai --version` 确认版本。原有账号绑定保留，交互授权需重新确认。

## v0.1.0 (2026-12-23)

首个公开版本。Mazai 让运行在 Mac 上的 Agent 把结果发到飞书，并在原会话接收你对该消息的引用回复。

### 下载与使用

- Apple Silicon 选择 `mazai-v0.1.0-darwin-arm64.tar.gz`，Intel 选择 `mazai-v0.1.0-darwin-amd64.tar.gz`。下载对应压缩包和 `mazai-v0.1.0-SHA256SUMS`，核对 SHA-256 后解压。
- 用 `./mazai --version` 查看版本。运行 `./mazai serve` 可离线演示。接入飞书需要已登录的 lark-cli，首次在本机终端运行 `./mazai init` 确认账号。
- 两种安装包均包含文档、Agent Skill、配置与 Hook 示例。二进制未使用 Apple Developer ID 签名，未提交 Apple 公证。

### 功能

- `send` 可通知本人，也可按姓名或企业邮箱向同事分享结果。重名时返回候选项，等待用户确认。
- `ask` 仅发给绑定的本人。引用原消息回复后，等待中的 Agent 可继续处理。Skill 发给本人时默认用 `ask`，明确不用等待时使用 `send`。
- 后台服务按需启动。稳定会话首次提问在 Mac 上确认，无稳定 ID 时逐次确认。多个 Agent 和多个请求可并行等待，按编号接续或取消。
- CLI 断线后保留 30 秒接续时间，超时清除未交付的回复。支持本地接管及可选 Codex Hook。
- `mazai logs -f` 实时查看服务日志，记录 Agent 标签和事件状态，省略正文、收件人、完整请求编号与凭据。

### 兼容性与使用边界

- 从开发版升级时，先结束需要保留的等待，再停止旧服务。可复用已有账号绑定。旧配置请移除 `feishu` 字段，无需设置 `MAZAI_SESSION`。
- 飞书仅支持企业内单聊文本。服务不创建或唤醒 Agent 会话，Agent 需保持运行。只在可信的 macOS 用户环境下使用，保留宿主对高风险操作的审批。
