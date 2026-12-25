# AI 马仔 · Mazai

[![GitHub Release](https://img.shields.io/github/v/release/sanm00/aiMazai?logo=github)](https://github.com/sanm00/aiMazai/releases/latest)
[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[English](README.en.md) · [使用手册](docs/usage.md) · [参与贡献](CONTRIBUTING.md) · [安全说明](SECURITY.md)

在 Mac 上让 Codex 审查 PR，出门后在飞书看结果。引用机器人的最新消息回复「修复第一条」，Codex 就在原会话里继续处理。你也可以让任何能运行 CLI 的 Agent 单独把结果发给同事或内部群。

**v1.0.0** · [使用手册](docs/usage.md) · [开发和测试](docs/development.md) · [安全边界](SECURITY.md) · [已发布版本](https://github.com/sanm00/aiMazai/releases)

## 前提条件

| 用途 | 本机要求 |
| --- | --- |
| 本机运行 | macOS。仅从源码构建时需要 Go 1.23 或更高版本 |
| 真实消息 | 单独安装并登录 [飞书 CLI](https://github.com/larksuite/cli#installation--quick-start)，此前验证版本为 1.0.101。给本人发消息使用机器人，查人和向同事、内部群发送使用本人身份 |
| 远程接续 | Codex CLI、正在执行任务的本地 Codex 原会话、飞书机器人单聊及 `im.message.receive_v1` 事件权限。队列依赖实验接口，实测 CLI 0.180.0，其他版本需验证 |

无需安装 MCP、Hook 或 Agent 插件。其他 Agent 暂不支持远程接续。明确只需单向发送给本人时可用 `send --to me --one-way`。

## 安装与升级

升级前先核实未完成任务，用正在使用的 CLI 运行 `mazai stop`。停止服务会清空授权。CLI 和服务须使用同一协议版本。账号绑定只从 `~/.mazai/config.json` 的 `channels` 读取。配置请对照[示例](examples/config.example.json)，移除 `timeout` 等不支持的字段。

### 使用发行包

从 [v1.0.0 下载页](https://github.com/sanm00/aiMazai/releases/tag/v1.0.0) 下载 `mazai-v1.0.0-SHA256SUMS` 和对应芯片的压缩包。Apple Silicon 选 `darwin-arm64`，Intel 选 `darwin-amd64`。用 `shasum -a 256 压缩包文件名` 对照校验值，解压后把 `mazai` 安装到终端和 Agent 都能访问的 PATH 目录。安装包未经 Apple 公证。首次使用运行 `mazai init`，再用 `mazai doctor` 检查，按下文安装 Skill。

### 从源码安装

在源码根目录运行以下命令。模块名为 `mazai`，使用本地 `go install`。

```sh
go install -trimpath .
bin=$(go env GOBIN)
export PATH="${bin:-$(go env GOPATH)/bin}:$PATH"
mazai --version
lark-cli --version
codex --version
mazai init
mazai doctor
```

如果 `go env GOBIN` 为空，使用 `$(go env GOPATH)/bin`。首次绑定在本地终端确认身份，马仔不要求复制飞书密钥。确保桌面 Agent 的 PATH 也能找到这些命令。

### 安装 Skill

在源码或解压目录复制 [Skill](skills/mazai/SKILL.md)，然后重新加载。已有副本时先核对本地改动，替换为同版本的两个文件。不要写入同名软链接。

```sh
mkdir -p "$HOME/.agents/skills"
test ! -e "$HOME/.agents/skills/mazai" && cp -R skills/mazai "$HOME/.agents/skills/"
```

| 你对 Agent 说 | 马仔怎么做 |
| --- | --- |
| 用马仔把刚刚的回答发给我 | `send --to me --stdin` 本机授权后发送完整原文，可引用回复 |
| 给我发一条测试消息，不用回复 | `send --to me --one-way` 单向发送 |
| 把评审原文发给张三 | 马仔查人，重名时要求确认，长文自动转 Markdown 附件 |
| 把构建报告发到研发群 | `send --group` 单向发送 |
| 审查这个 PR，完成后用马仔告诉我 | Codex 在任务开始时运行 `connect`，你在 Mac 确认一次，服务自动通知并处理本人引用回复 |

给本人发送已有内容时，马仔只发送指定内容一次，当前轮的发送确认留在本机。引用最新消息继续对话，后续回答自动发送。原会话不可用或未获授权时不会降级单向发送。

每次发出结果后，默认 30 分钟没有有效回复就自动断开，无需手动结束。排队和执行任务期间不计空闲时间。可在 `~/.mazai/config.json` 中调整 [`idle_timeout`](docs/usage.md#空闲超时)。

**授权包含外发最终回答和投递后续指令。** 模型和工具沿用原会话权限。只连接适合远程操作的任务。保持 Mac 唤醒、网络连通、原宿主运行。断开不会终止已开始的任务。

## 常用命令

```sh
mazai agents
mazai channels
mazai sessions
mazai status
mazai logs -n 30 --agent codex
mazai disconnect --ref 连接编号
```

## 离线演示

在一个终端启动 `mazai demo`，另一个终端运行 `mazai send --via demo --to me --one-way "测试"`。回到第一个终端输入 `quit`。演示只验证发送流程，不调用飞书或 Codex。
