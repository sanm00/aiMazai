# AI 马仔 · Mazai

[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[English](README.en.md) · [使用手册](docs/usage.md) · [参与贡献](CONTRIBUTING.md) · [安全说明](SECURITY.md)

Mazai 让本地 Agent 把工作结果发到飞书，也能把你在手机上的引用回复交回正在等待的会话。它在 Mac 上运行，包括一个 Go 命令行程序和一份可选的 [Agent Skill](skills/mazai/SKILL.md)。

| 你对 Agent 说 | Mazai 做什么 |
| --- | --- |
| 把这次 PR 审查结果发给张三 | `send` 查询收件人并发送，遇到重名先让你选择 |
| 做完让马仔告诉我 | Skill 默认用 `ask` 通知本人，等待你在飞书引用原消息回复 |
| 只通知我，不用等回复 | `send --to me` 单向发送后结束 |
| 我回到电脑前了 | `cancel` 取消等待。默认由 CLI 和 Skill 处理接管，无需 Hook |

当前支持 macOS 和飞书企业内单聊纯文本。Agent 需要保持运行并能调用命令。Mazai 不创建会话、不唤醒已退出的 Agent，也不执行收到的文本。

## 先试一次离线对话

从源码构建需要 Go 1.23 或更高版本。运行时只用 Go 标准库。离线模式无需飞书账号或 lark-cli。

在项目根目录打开两个终端。**终端 A** 启动服务，保持前台运行。

```sh
go build -o mazai .
./mazai serve
```

**终端 B** 模拟 Agent。显式指定 `demo` 可以防止示例误发到真实渠道。

```sh
./mazai send --via demo --to 张三 "PR #123 建议补充异常测试"
./mazai ask --via demo --wait 2m "审查完成，是否继续修复？"
```

在 **终端 A** 找到问题对应的 `req_...` 编号，替换下面的示例编号并输入整行。

```text
reply req_... 继续修复
```

终端 B 将收到以下形式的结果。演示会在本机打印正文，请只用测试内容。

```json
{"demo":true,"status":"replied","request_id":"req_...","content":"继续修复"}
```

如果两分钟后终端 B 返回 `waiting`，请在 30 秒内用 `./mazai wait --via demo req_...` 接续，无需重发。在终端 A 输入 `quit` 退出。

## 接入飞书

1. 退出演示或旧版前台服务（输入 `quit`）。本机安装并登录 lark-cli，准备机器人单聊和消息订阅权限。
2. 运行 `make install`，确保 Agent 能找到 `mazai`。首次在本机终端运行 `mazai init`，核对应用与本人账号后输入 `yes`。已有绑定可跳过初始化。
3. 将 [Skill](docs/usage.md#agent-与本地接管) 复制到 Agent 的技能目录。之后直接告诉 Agent “把审查结果发给张三”或“做完让马仔告诉我”。

`send` 和 `ask` 按需启动后台服务。**单向发送无需会话授权**。`ask` 只发给绑定的本人，不接受收件人或部门参数。给他人发消息请用 `send`。Codex 自动提供会话 ID，首次 `ask` 在 Mac 弹窗确认。没有稳定 ID 的 Agent 也能直接使用，每次提问单独确认。拒绝或 60 秒未确认都不会发送。无需配置 `MAZAI_SESSION`。

默认情况下，CLI 持续等待回复。Ctrl+C 会尝试立即取消。CLI 意外断线或分段等待结束后，有 30 秒可用原编号接续。Skill 收到本地新指令时会先取消等待。若宿主仍让 CLI 运行且暂未把新指令交给 Agent，可选用 [Hook](examples/hooks.example.json) 及时接管。

同一会话可以同时等待多个问题。每次提问都有独立编号，用 `mazai wait req_...` 接续，用 `mazai cancel req_...` 取消指定请求。使用 `--agent` 时，后续命令沿用相同名称。用 `mazai status` 查看授权，`mazai revoke` 撤销稳定会话的授权。`mazai stop` 退出服务并清空所有授权。只有账号绑定会保留。

**[安全边界](SECURITY.md)** 绑定后，同一 macOS 用户下能调用 Mazai 的进程都可发送正文，也可能冒用会话名。请保留宿主对敏感操作的审批。

## 查看服务日志

```sh
mazai logs           # 最近 50 行
mazai logs -n 100    # 最近 100 行
mazai logs -f        # 持续跟踪
```

日志包含发起请求的 Agent、操作、结果与短编号。Codex 自动识别，其他宿主可在子命令后加 `--agent cursor` 等名称。未识别时显示 `unknown`。日志不记录消息正文、收件人、完整请求编号或凭据。详见[使用手册](docs/usage.md#服务日志)。

## 开发

```sh
make check
```

执行格式检查、静态检查、竞态测试和基于模拟 lark-cli 的端到端测试。后者还需要 Python 3 和本机 Unix 套接字权限，无需真实飞书凭据。

- [使用手册](docs/usage.md) 包含参数、配置目录、超时、错误处理与重启行为。
- [开发指南](docs/development.md) 介绍模块边界、新增 IM 适配器和本地打包。
- [贡献指南](CONTRIBUTING.md) · [变更记录](CHANGELOG.md) · [MIT 许可证](LICENSE)
