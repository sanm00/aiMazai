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
| 修完通过飞书问我下一步 | `ask` 只向你本人提问，`wait` 获取你对原消息的引用回复 |
| 我回到电脑前了 | `cancel` 取消等待。可为 Codex 配置本地接管 Hook |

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

如果两分钟已过，在终端 B 用 `./mazai wait --via demo req_...` 取回回复，无需重发。在终端 A 输入 `quit` 退出。

## 接入飞书

1. 本机安装并登录 lark-cli。准备好机器人单聊收发权限和消息订阅。运行 `./mazai doctor` 检查身份与命令预检结果。
2. 退出演示，在自己的终端运行 `./mazai serve --live`。首次使用时核对当前应用与账号，输入 `yes` 确认。无需手填凭据、用户 ID 或配置文件。
3. 将 `mazai` 放入 Agent 能找到的 PATH。在原会话内运行 `mazai session`，在服务终端输入 `allow 会话名`。授权只持续到撤销或服务退出。
4. 按需安装 [Skill 和本地接管 Hook](docs/usage.md#agent-与本地接管)。想结束授权时，在服务终端输入 `revoke 会话名`。

**授权前请阅读[安全边界](SECURITY.md)**。获授权的会话可以向同事外发正文。同一 macOS 账号中的其他进程可能冒用会话名。高风险操作仍须由 Agent 宿主执行权限检查和本地审批。

## 开发

```sh
make check
```

执行格式检查、静态检查、竞态测试和基于模拟 lark-cli 的端到端测试。后者还需要 Python 3 和本机 Unix 套接字权限，无需真实飞书凭据。

- [使用手册](docs/usage.md) 包含参数、配置目录、超时、错误处理与重启行为。
- [开发指南](docs/development.md) 介绍模块边界、新增 IM 适配器和本地打包。
- [贡献指南](CONTRIBUTING.md) · [变更记录](CHANGELOG.md) · [MIT 许可证](LICENSE)
