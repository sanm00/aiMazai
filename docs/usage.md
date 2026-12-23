# 使用手册

[回到首页](../README.md) · [安全说明](../SECURITY.md)

## 安装

源码安装需要 macOS 和 Go 1.23+。在项目根目录运行以下命令。若拿到已解压的二进制包，直接运行包中的 `./mazai --version`，并将该文件放入可信的 PATH。

```sh
go install .
gobin="$(go env GOBIN)"
export PATH="${gobin:-$(go env GOPATH)/bin}:$PATH"
mazai --version
```

如果未设置 GOBIN，Go 默认将可执行文件放在 GOPATH 的 bin 目录。修改 PATH 后，确保 Agent 宿主也使用相同的 PATH。

## 运行模式

| 命令 | 效果 |
| --- | --- |
| `mazai --version` | 显示构建版本，本地源码构建默认为 dev |
| `mazai serve` | 仅演示，接受任意测试姓名和本地输入的 reply |
| `mazai doctor` | 读取登录状态与绑定记录，执行三项 dry-run |
| `mazai init` | 确认绑定或换号，并运行预检 |
| `mazai serve --live` | 首次使用时确认绑定，然后启动真实飞书订阅 |
| `mazai session` | 显示客户端当前的会话标识 |

服务在前台运行，需要保留标准输入。输入 `quit` 或关闭终端将结束服务。一次只运行一个实例。演示和真实模式不可同时运行。建议显式传入 `--via demo` 或 `--via feishu` 校验渠道，避免误投。

## 飞书登录与绑定

适配器按 lark-cli 1.0.101 实现。机器人需要单聊收发权限和 `im.message.receive_v1` 订阅，并能向目标用户投递。按姓名或企业邮箱搜索还需要同一应用下的用户身份和搜索权限。运行 `mazai doctor` 可检查当前身份与命令前置条件，不会启动订阅、实际查人或发送消息。预检通过不能保证真实通讯录可见性和消息送达。

首次运行 `mazai serve --live` 时核对应用和本人身份，输入 `yes` 绑定。登录和令牌由 lark-cli 管理。提示令牌待刷新且查人失败时，请先检查 lark-cli 登录。服务只在订阅就绪后开始接受本地请求。订阅中断将结束服务。

启动时、运行中每分钟、发送和交付回复前都会校验身份。发现应用、配置身份或用户变化，或者无法校验时，服务会停止。换号前先退出服务，切换 lark-cli 登录，运行 `mazai init` 确认替换，然后重启服务并重新授权。未确认时保留原绑定。身份核对与外部 CLI 调用并非原子操作。

## 本地授权

1. 在要使用的 Agent 会话里运行 `mazai session`。会话标识依次采用 `--session`、`MAZAI_SESSION`、`CODEX_THREAD_ID`，缺省为 `default`。真实模式拒绝 `default`。缺少宿主 ID 时可在启动 Agent 前单独设置 `export MAZAI_SESSION=review-01`。不要让多个会话共用标识。
2. 在服务终端输入 `allow review-01`，替换为实际会话名。授权覆盖向同事发送消息和向本人提问。不要通过飞书进行授权。
3. 输入 `revoke review-01` 撤销。未交付的回复会被清除，在途请求会尝试中止，已经投递的消息无法撤回。

## 配置与数据目录

所有运行数据位于 `~/.mazai/`，目录权限为 0700。

| 文件 | 内容 |
| --- | --- |
| `config.json` | 可选的默认渠道与请求有效期 |
| `feishu-binding.json` | 本地确认的应用、账号和 profile 标识，权限 0600 |
| `bridge.sock` | 仅本机使用的 Unix 套接字，权限 0600 |
| `serve.lock` | 单实例文件锁 |

仅需自定义时参考 [配置示例](../examples/config.example.json) 创建配置文件。当前默认渠道为 `feishu`，`timeout` 默认 24h，可设为 2h 或 30m 等正值，最大 24h。真实服务可以通过 `--config FILE` 指定其他路径。旧版配置需移除整个 `feishu` 字段或移走配置文件，再在本机确认身份。不要写入凭据。

## 日常调用

以下命令在真实模式下会发送消息，只在你明确需要时执行。参数选项放在正文和请求编号之前。每条纯文本最多 16 KiB，长文建议使用标准输入，避免作为命令行参数暴露。

```sh
mazai send --to me "检查完成"
mazai send --via feishu --to 张三 --stdin < review.txt
mazai send --to 张三 --department 研发部 --stdin < review.txt
mazai ask --timeout 24h --wait 30s "修复完成，下一步做什么？请引用本条回复。"
mazai wait --wait 5m req_...
mazai cancel req_...
mazai cancel
```

- **分享**。Mazai 内部以用户身份排除外部联系人后搜索，只向姓名或企业邮箱精确、唯一匹配的同事以机器人身份发送。可选部门按路径关键词过滤。重名返回 `AMBIGUOUS_RECIPIENT` 和候选姓名、部门，等本人选择。结果未列全时返回 `REFINE_RECIPIENT`。查不到、未授权或无法确认均不猜测。一次性 send 不建立等待。
- **请示**。ask 只发给本人。必须在原单聊中对那条消息使用飞书的引用回复，直接发送一条新消息不会生效。只接受本人文本，校验 chat_id 和 reply_to，按 message_id 去重。每个会话仅保留一个有效等待。发起新 ask 会先取消旧等待，即使新发送失败。
- **等待**。`--timeout` 表示请求总有效期，默认及上限 24 小时。`--wait` 是本次命令阻塞时长，默认 30 秒，设为 0 可立即返回。阻塞前 ask 会先把编号写入 stderr，stdout 只输出一次最终 JSON。`waiting` 后用同一编号 wait，期间回复保存在服务内存里。使用宿主支持的长等待，避免模型反复轮询。一次只有一个等待者能拿到 `replied` 正文。取走后状态为 `consumed`。客户端在取走后断开可能丢失这次回复。
- **接管**。不带编号的 cancel 取消本会话当前请求，包括收到但尚未交付的回复。Ctrl+C 或 SIGTERM 会尝试取消正在阻塞的客户端请求。强杀客户端、宿主静默结束工具或普通等待超时均可能留下待处理请求。已经交付的回复不能追回。`cancelled` 或 `expired` 后不接受旧引用。
- **失败**。`SESSION_NOT_ALLOWED` 需要本机授权。`SEARCH_FAILED` 检查用户登录和权限。`SEND_UNCONFIRMED` 表示投递结果无法确认，先人工核实。每次发送带独立幂等键，重新运行命令属于新发送，不自动重试。
- **重启**。本人身份绑定保留，会话授权、回复、等待编号和去重记录只在内存中。服务退出后一律失效，旧编号返回 `UNKNOWN_REQUEST`。重启后需重新授权和提问，之前的消息不会被重放，离线期间不保证接收。只有新的 ask 才能建立新的引用对应关系。

## Agent 与本地接管

把 [skills/mazai](../skills/mazai/SKILL.md) 放到宿主支持的 Skill 目录，并确保服务端能找到受信任的 lark-cli，Agent 能找到 mazai。Codex 可在目标目录尚不存在时执行以下命令，再重新加载 Skill。

```sh
mkdir -p ~/.agents/skills
test ! -e ~/.agents/skills/mazai && cp -R skills/mazai ~/.agents/skills/
```

可直接说“把刚才的 PR 审查结果通过飞书发给张三”或“做完通过飞书问我下一步，等我回复”。

可选的 [Codex Hook 示例](../examples/hooks.example.json) 在 UserPromptSubmit 和 Interrupt 时调用 `mazai cancel --hook`。参照 [Codex Hooks 文档](https://developers.openai.com/codex/hooks/) 将相应条目合并到本机 hooks.json，建议将命令改成可信绝对路径。不要覆盖已有 Hook。默认不自动安装。Hook 只提取事件类型和 session_id，不向服务传输本地提示词。需保证 Hook 和客户端使用同一会话名，使用 `--session` 临时覆盖时尤其注意。若宿主不支持、阻塞期间不触发 Hook 或 ID 不一致，请在本机用相同会话名手动 cancel。已验证模拟 Hook 输入，尚未对真实 Agent 注入 Hook 测试。
