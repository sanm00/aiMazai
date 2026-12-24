# AI 马仔 · Mazai

[![GitHub Release](https://img.shields.io/github/v/release/sanm00/aiMazai?logo=github)](https://github.com/sanm00/aiMazai/releases/latest)
[![macOS CI](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/sanm00/aiMazai/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![macOS](https://img.shields.io/badge/platform-macOS-24292F?logo=apple&logoColor=white)](docs/development.md)
[![Feishu](https://img.shields.io/badge/IM-Feishu-3370FF)](docs/usage.md)
[![Agent Skill](https://img.shields.io/badge/Agent-Skill-7957D5)](skills/mazai/SKILL.md)
[![MIT License](https://img.shields.io/badge/license-MIT-248B56)](LICENSE)

[English](README.en.md) · [使用手册](docs/usage.md) · [参与贡献](CONTRIBUTING.md) · [安全说明](SECURITY.md)

在 Mac 上让 Agent 审查 PR，出门后在飞书上看结果。引用机器人的消息回复“继续修复”，原来的 Agent 会话就能接着处理。你也可以让它把审查结论单独发给同事。

**[下载 macOS 正式版](https://github.com/sanm00/aiMazai/releases/latest)** · [安装](#安装正式版) · [接入飞书](#接入飞书) · [离线演示](#离线演示) · [源码安装](#源码安装)

## 前提条件

| 使用场景 | 需要准备 |
| --- | --- |
| 安装正式版、离线演示 | 一台 Apple Silicon 或 Intel Mac。无需 Go、Git 或飞书账号 |
| 真实收发飞书消息 | **安装并登录 [飞书 CLI（lark-cli）](https://github.com/larksuite/cli#installation--quick-start)**。Mazai 不包含它，已验证版本为 1.0.101 |
| 收到回复后继续工作 | 飞书机器人有单聊收发权限，订阅了 `im.message.receive_v1`。原 Agent 会话保持运行并能调用 `mazai` |
| 按姓名或企业邮箱发给同事 | 以你的飞书身份查人并发送，需要通讯录搜索和以用户身份发消息的权限。给自己发消息使用机器人身份 |

v0.3.0 支持飞书企业内部单聊，能发送文本和文件、接收文本回复。Mazai 不创建或唤醒 Agent 会话，也不会自动执行收到的文本。

## 安装正式版

下载与你的 Mac 匹配的 **一个压缩包** 和 [SHA-256 校验文件](https://github.com/sanm00/aiMazai/releases/download/v0.3.0/mazai-v0.3.0-SHA256SUMS)，保存在同一目录。可以在苹果菜单的“关于本机”查看芯片型号。

| Mac 芯片 | v0.3.0 下载 |
| --- | --- |
| Apple Silicon（M 系列） | [mazai-v0.3.0-darwin-arm64.tar.gz](https://github.com/sanm00/aiMazai/releases/download/v0.3.0/mazai-v0.3.0-darwin-arm64.tar.gz) |
| Intel | [mazai-v0.3.0-darwin-amd64.tar.gz](https://github.com/sanm00/aiMazai/releases/download/v0.3.0/mazai-v0.3.0-darwin-amd64.tar.gz) |

在两份文件所在目录打开终端。下面的命令按当前终端架构选择压缩包，校验通过后安装到 `~/.local/bin`。Apple Silicon 请使用原生终端。v0.3.0 未使用 Apple Developer ID 签名，也未提交 Apple 公证。

```sh
(
  set -eu
  arch=$(uname -m)
  if [ "$arch" = x86_64 ]; then arch=amd64; fi
  pkg="mazai-v0.3.0-darwin-$arch"
  awk -v file="$pkg.tar.gz" '$2 == file' mazai-v0.3.0-SHA256SUMS | shasum -a 256 -c -
  tar -xzf "$pkg.tar.gz"
  mkdir -p "$HOME/.local/bin"
  install -m 755 "$pkg/mazai" "$HOME/.local/bin/mazai"
)
```

看到压缩包校验结果为 `OK` 且安装无报错后，检查命令路径和版本。预期输出包含 `mazai v0.3.0`。

```sh
export PATH="$HOME/.local/bin:$PATH"
command -v mazai
mazai --version
```

`export` 只对当前终端生效。使用 zsh 时，可将这行配置加入 `~/.zshrc`。如果使用桌面 Agent，请在宿主中确认它也能找到 `mazai` 和 `lark-cli`。想先试用，可直接跳到[离线演示](#离线演示)。

## 接入飞书

1. 按[飞书 CLI 官方指南](https://github.com/larksuite/cli#installation--quick-start)完成安装、应用配置和登录。已有配置可复用。凭据由飞书 CLI 管理，不要在聊天或 Mazai 配置中填写密钥。
2. 如果正在运行离线演示，在演示终端输入 `quit`。首次绑定时，在本机终端执行以下命令，核对应用和本人账号后输入 `yes`。

   ```sh
   lark-cli --version
   mazai init
   ```

3. `init` 会自动预检。已绑定时可单独运行 `mazai doctor` 检查登录、查人、发送和订阅的前置条件。预检不会发送消息，也不能保证真实消息送达。

### 让 Agent 调用马仔

> **从旧版升级** 请等现有等待结束，再执行 `mazai stop`。用 v0.3.0 的 CLI 和 Skill 替换旧副本，重新加载 Skill。账号绑定会保留，服务将在下次使用时自动启动。

发行包已包含 [Mazai Skill](skills/mazai/SKILL.md)。以 Codex 为例，在**解压后的目录**或源码根目录执行下列命令，复制后重新加载 Skill。已有同名目录时命令会跳过复制，升级时请核对并更新已有副本。

```sh
mkdir -p "$HOME/.agents/skills"
test ! -e "$HOME/.agents/skills/mazai" && cp -R skills/mazai "$HOME/.agents/skills/"
```

| 你对 Agent 说 | 接下来会发生什么 |
| --- | --- |
| 做完让马仔告诉我 | 开始前在 Mac 授权，完成时自动通知。对原消息选择“回复”，输入下一步指令 |
| 只通知我，不用等回复 | `send --to me` 单向发送，Agent 不等待 |
| 把审查结果发给张三 | `send` 查找同事并单向发送。遇到重名时先让你选择 |
| 我回到电脑前了 | Skill 收到本地指令后优先取消对应等待。可选用 [Codex Hook](docs/usage.md#可选的-codex-hook) |

**v0.4.0 开发版** 的 Skill 默认和本人[多轮沟通](docs/usage.md#本人多轮沟通)。每轮引用最新提问回复，发“结束”收尾。没有稳定会话 ID 的 Agent 也能使用。给其他人始终单向发送。请同步更新 CLI、服务和 Skill。

### 直接使用 CLI

以下示例适用于 v0.3.0。CLI 和 Skill 请使用同一版本。

需要在手机上继续任务时，在同一个 Codex 会话中先执行以下命令。它只申请交互权限，不发消息。

```sh
mazai auth --agent codex --via feishu --json
```

确认返回 `authorized` 后再离开电脑。若返回 `grant_id`，请在完成时给 `ask` 加上 `--grant 实际编号`。单向发送可直接跳过授权。

**下列命令会真实发送消息。** 完成任务后按需选一条。将 `codex` 换成实际发起方名称。

```sh
mazai ask --agent codex --via feishu "检查完成。"
mazai send --agent codex --via feishu --to me "检查完成，无需回复。"
mazai send --agent codex --via feishu --to 张三 --stdin < review.txt
```

**文件与长正文** 需要同时更新 CLI、服务和 Skill。飞书应用需有上传文件权限。运行 `mazai channels --json` 可查看 `file` 能力和 `max_file_bytes`。这些值表示适配器能力，实际上传权限需单独确认。

```sh
mazai send --to 张三 --file review.pdf
mazai send --to 张三 --stdin < review.md
mazai ask --agent codex --file review.md
```

以上命令会真实发送。正文超过 16 KiB 会原样转成 `message.md`。`--file` 会把符合条件的 PNG、JPEG、GIF、WebP、BMP 和 ICO 作为图片消息直接展示。其他文件保留原名作为附件发送。图片上限为 10 MB，附件上限为 30 MB。使用文件提问时，请引用文件后面的**文字提示**回复。[发送限制和失败处理](docs/usage.md#文件与长正文)

- `auth`、`send` 和 `ask` 按需启动后台服务。直接调用 `send --to me` 只发一次。Skill 根据用户意图选择命令。
- `ask` 只发给绑定的本人，不接受 `--to` 或 `--department`。只有 `auth` 会申请交互授权。稳定会话复用授权。没有稳定 ID 时，v0.3.0 使用一次性编号，开发版使用限时对话编号，无需配置 `MAZAI_SESSION`。
- **完成时不会弹窗。** 未传 `--grant` 且缺少有效授权时，`ask` 只发送单向通知或文件，返回 `sent` 和 `notification_only: true`。无需补发。
- 每个问题都有独立编号。意外断线或分段等待结束后，30 秒内可用 `mazai wait --agent codex req_...` 接续。用 `mazai cancel --agent codex req_...` 取消指定问题。请替换实际编号，并沿用原来的 Agent 和会话标识。
- 只有本人在原单聊中**引用原消息**的文本才会交给等待中的 Agent。直接另发一条消息不会生效。

**[安全边界](SECURITY.md)** 绑定后，同一 macOS 用户下可调用 Mazai 的进程都能单向发送消息，也可能冒用 Agent 和会话标识。回复可能进入云端模型。请保留宿主对敏感操作的本地审批。

## 离线演示

无需登录飞书。打开两个能运行 `mazai` 的终端。演示和真实服务不能同时运行。若已有服务，先确认没有需要保留的等待，再运行 `mazai stop`。

**终端 A** 启动演示并保持运行。

```sh
mazai demo
```

**终端 B** 发起模拟提问。`--via demo` 可防止误发到飞书。

```sh
mazai ask --json --agent terminal --via demo --wait 2m "审查完成，是否继续修复？"
```

在**终端 A** 用屏幕上的实际编号替换 `req_...`，输入整行。

```text
reply req_... 继续修复
```

终端 B 返回含有 `"demo":true`、`"status":"replied"` 和 `"content":"继续修复"` 的 JSON。在终端 A 输入 `quit` 退出。演示会打印正文，请只用测试内容。

## 服务与日志

**v0.4.0 开发版** 新增 `mazai status --agent cursor req_...`，可以在原会话[查看提问进度](docs/usage.md#查询提问进度)，不会取走回复。请替换为实际 Agent 和请求编号。v0.3.0 安装包尚不包含此功能。

升级前请先让需要保留的等待结束，用 `mazai stop` 停止旧服务，再更新 CLI 和 Skill。

```sh
mazai channels
mazai sessions
```

两条命令都支持 `--json`，不会启动服务或发送消息。`channels` 中的 `idle` 表示已绑定但未监听，`listening` 表示订阅已经就绪。登录和权限请用 `mazai doctor --via feishu` 预检。

运行 `mazai init` 自动生成 `~/.mazai/config.json` 并迁移旧绑定。`mazai config` 显示脱敏配置。终端默认显示中文结果，管道默认输出 JSON。Agent 请显式传 `--json`，通过 `--stdin` 传正文。当前仅支持飞书，单次指定渠道可用 `--via feishu`。

授权默认 **24 小时**，可在 [配置文件](examples/config.example.json) 中设置 `authorization_ttl`。普通调用不续期。等待以问题和授权中较早的截止时间为准，到期后不会交付迟到的回复。

| 命令 | 作用 |
| --- | --- |
| `mazai channels add feishu` | 绑定或更换飞书账号 |
| `mazai channels set-default feishu` | 设置默认渠道 |
| `mazai channels remove feishu` | 移除本地绑定 |
| `mazai revoke --ref abc123` | 按 sessions 中的唯一短编号撤销 |
| `mazai logs --agent codex` | 按 Agent 筛选日志 |
| `mazai auth --agent codex` | 在任务开始时申请或复用授权 |
| `mazai status --agent codex` | 查看当前会话授权、到期时间及剩余秒数 |
| `mazai auth --agent codex --renew` | 在 Mac 上确认续期，已有等待的截止时间不变 |
| `mazai revoke --all` | 撤销全部授权并取消所有等待 |
| `mazai logs` / `mazai logs -n 100` | 查看最近 50 行或指定行数 |
| `mazai logs -f` | 持续跟踪服务日志 |
| `mazai revoke --agent codex` | 撤销当前稳定会话授权，同时取消其等待 |
| `mazai stop` | 停止服务，清空等待和内存授权，保留账号绑定 |

本地数据位于 `~/.mazai/`。日志记录 Agent 标签、操作、结果和短编号。飞书失败日志还可包含错误码、脱敏描述、追踪 ID 和回执异常原因。日志省略正文、收件人、完整本地请求编号及凭据。Skill 应显式传入 `--agent`。直接调用 CLI 时未识别的来源显示为 `unknown`。[参数、日志与故障排查](docs/usage.md)

## 源码安装

仅在需要从源码构建时使用。安装 Git 和 Go 1.23+ 后执行以下命令。

```sh
git clone https://github.com/sanm00/aiMazai.git
cd aiMazai
go install .
gobin="$(go env GOBIN)"
export PATH="${gobin:-$(go env GOPATH)/bin}:$PATH"
mazai --version
```

`make install` 在源码根目录调用 `go install -trimpath .`。源码构建默认显示 `mazai dev`。当前模块名为 `mazai`，不支持用 GitHub 仓库路径执行远程 `go install …@latest`。需要正式版时请使用上方的[发行包](#安装正式版)。

开发检查使用 `make check`，另需 Make、Python 3 和 macOS C 工具链。测试使用模拟飞书。[开发指南](docs/development.md) · [变更记录](CHANGELOG.md) · [MIT 许可证](LICENSE)
