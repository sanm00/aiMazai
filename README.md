# AI 马仔 · Mazai

[![GitHub Release](https://img.shields.io/github/v/release/sanm00/aiMazai?logo=github)](https://github.com/sanm00/aiMazai/releases/latest)
[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[English](README.en.md) · [使用手册](docs/usage.md) · [参与贡献](CONTRIBUTING.md) · [安全说明](SECURITY.md)

在 Mac 上让 Codex 或 DeepSeek Harness（DSH）审查 PR，出门后在飞书看结果。引用机器人的最新消息回复「修复第一条」，Agent 就在原会话里继续处理。你也可以让任何能运行 CLI 的 Agent 单独把结果发给同事或内部群。

**v1.3.0** · [使用手册](docs/usage.md) · [开发和测试](docs/development.md) · [安全边界](SECURITY.md) · [已发布版本](https://github.com/sanm00/aiMazai/releases)

## 按需安装（macOS）

1. 从[下载页](https://github.com/sanm00/aiMazai/releases)选择 Apple Silicon 的 `darwin-arm64` 或 Intel 的 `darwin-amd64`，对照同版 SHA256SUMS 校验后解压。发行包未经 Apple 公证。
2. 双击 **安装马仔.command**。先安装马仔 CLI 并初始化核心环境。菜单里输入 `1` 选 Codex、`2` 选 DSH、`3` 选两者。**直接回车跳过宿主安装**。准备选 DSH 时请先打开过一次桌面端并退出。
3. 选择宿主后，可按提示绑定飞书。已有绑定直接回车跳过。重新打开所选宿主，在新会话中说「完成后用马仔通知我」。首次连接时在 Mac 上确认授权。详见[安装说明](docs/install.txt)。

### 已经安装了新版 CLI

运行 `mazai init` 创建并检查本地数据目录。用 `mazai channels` 查看支持的渠道和绑定状态，用 `mazai agents` 查看支持的宿主和初始化状态。以上步骤均不会安装飞书 CLI、Skill 或插件。

| 需要什么 | 命令 | 安装内容 |
| --- | --- | --- |
| 飞书 | `mazai channels init feishu` | 按需安装飞书 CLI，引导登录、绑定并预检权限 |
| Codex | `mazai agents init codex` | 共享 [Skill](skills/mazai/SKILL.md) 和 Codex 本地插件，需已有 Codex CLI |
| DeepSeek Harness | `mazai agents init dsh` | 共享 Skill 和 DSH 本地插件 |
| 两个宿主 | `mazai agents init codex dsh` | 两个本地插件，共享 Skill 只安装一次 |

**Codex 首次安装**后，如果 `mazai agents` 显示 `review_required`，请在 Codex 的 `/hooks` 或设置 → Hooks 中审核马仔的 `UserPromptSubmit`。Hook 定义变更时可能需要重新审核。审核前仍可由 Skill 按原流程请求授权。

两个宿主都从本机目录登记插件，分别使用 `~/.mazai/plugins/codex/` 和 `~/.mazai/plugins/dsh/`。说「由马仔接管」或「评审改动，完成后用马仔通知我」时，插件会尽早弹出原有的本机会话授权。确认后，Skill 仍须调用 `mazai connect` 核对当前输入才会开始转发。

首次登录或更换飞书账号时运行 `mazai channels init feishu`，核对账号和应用后输入 `yes`。以后可以随时追加安装其他宿主，无需重新绑定。选择宿主只影响本次安装，不卸载其他组件，也不自动连接会话。

全新安装默认写入 `~/.local/bin/mazai`，已有用户目录下的普通文件安装会原位升级。若终端找不到命令，可使用完整路径，或将 `~/.local/bin` 加入 PATH。安装器不会修改 shell 启动文件或安装宿主本体。

初始化飞书渠道时，已有 [飞书 CLI](https://github.com/larksuite/cli) 从 PATH 复用。缺少时下载经 SHA-256 校验的 1.0.101 到 `~/.mazai/bin/lark-cli`。给本人发消息需要机器人单聊和 `im.message.receive_v1` 事件权限。查人、向同事和内部群发送使用本人身份。运行 `mazai doctor` 预检账号，`mazai agents` 检查插件。

### 升级和按需安装

升级前先核实未完成任务，用正在使用的 CLI 执行 `mazai stop`，然后双击新发行包的安装程序。停止服务会清空会话授权，保留飞书绑定。共享 Skill 中有差异的同名文件会先备份到 `~/.mazai/skill-backup-*`。

仅维护 DSH 插件时，退出桌面端，在解压目录运行 `sh scripts/install-dsh.sh` 或 `sh scripts/install-dsh.sh remove`，再重启 DSH。请保留 `~/.mazai/plugins/`，通过安装程序安装后可以删除发行包解压目录。实测 Codex CLI 0.180.0 和 DSH Desktop 0.3.0-rc.5。

### 从源码安装

需要 Go 1.23+。从源码安装 DSH 插件还需 npm 在本地打包。

```sh
go install -trimpath .
bin=$(go env GOBIN)
export PATH="${bin:-$(go env GOPATH)/bin}:$PATH"
mazai init
mazai channels init feishu  # 首次绑定
mazai agents init codex  # 也可选择 dsh 或 codex dsh
```

## 使用

| 你对 Agent 说 | 马仔怎么做 |
| --- | --- |
| 用马仔把刚刚的回答发给我 | `send --to me --stdin` 本机授权后发送完整原文，可引用回复 |
| 给我发一条测试消息，不用回复 | `send --to me --one-way` 单向发送 |
| 把评审原文发给张三 | 马仔查人，重名时要求确认，长文自动转 Markdown 附件 |
| 把构建报告发到研发群 | `send --group` 单向发送 |
| 告诉研发群构建完成了，@ 张三和李四 | `send --group 研发群 --at 张三 --at 李四` 在一条群消息中提醒两人 |
| 审查这个 PR，完成后用马仔告诉我 | Agent 在任务开始时运行 `connect`，首次在 Mac 确认，服务自动通知并处理本人引用回复 |

飞书自动渲染常见 Markdown 格式。普通消息保持纯文本，正文超过 16 KiB 时以 `message.md` 附件发送。群聊 `--at` 仅支持 16 KiB 以内的文本和 Markdown，按群内姓名或 `open_id` 核实成员。

给本人发送已有内容时，马仔只发送指定内容一次，当前轮的发送确认留在本机。引用最新消息继续对话，后续回答自动发送。原会话不可用或未获授权时不会降级单向发送。

同一宿主实例、会话和目录默认授权 24 小时。回到本地聊天会停止转发并使旧引用失效。再次明确要求通知时复用授权，到期时间不变。用 `mazai disconnect` 撤销，重启服务也会清除授权。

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

在一个终端启动 `mazai demo`，另一个终端运行 `mazai send --via demo --to me --one-way "测试"`。回到第一个终端输入 `quit`。演示只验证发送流程，不调用飞书或宿主。
