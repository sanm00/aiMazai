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
| `mazai serve` | 前台离线演示，用 `reply` 模拟回复，输入 `quit` 退出 |
| `mazai doctor` | 读取登录状态与绑定记录，执行三项 dry-run |
| `mazai init` | 本机确认身份或换号，并运行预检 |
| `mazai authorize` / `mazai send` / `mazai ask` | 复用已运行的服务，若无服务则按需启动已绑定的真实渠道 |
| `mazai serve --live` | 可选的前台真实模式，支持交互绑定，需保持终端打开 |
| `mazai session` | 显示客户端当前的会话标识 |
| `mazai status` | 查看服务状态，运行时 `ask_authorized` 表示当前会话是否获准交互，`reconnect_seconds` 表示接续宽限秒数 |
| `mazai cancel req_...` | 仅取消指定请求，保留已有授权 |
| `mazai logs [-n 50] [-f]` | 查看或持续跟踪服务日志，不启动服务 |
| `mazai revoke` | 撤销本会话的交互授权并取消等待 |
| `mazai stop` | 停止整个服务，清除所有会话授权和等待 |

服务一次只运行一个实例。升级时，确认没有需要保留的等待，再用 `mazai stop` 关闭旧后台服务或在前台输入 `quit`。新版客户端使用独立的请求类型，旧服务无法触发首次 ask 弹窗。升级时请同步更新 CLI、服务和 Skill。后台服务启动后保持运行，不随单次调用结束。管理命令、Hook 和 `wait` 都不会启动服务。**离线测试始终指定 `--via demo`**，这样即使演示已退出也不会启动飞书。需要确保真实渠道时指定 `--via feishu`。

## 飞书登录与绑定

适配器按 lark-cli 1.0.101 实现。机器人需要单聊收发权限并能向目标用户投递。接收回复需要订阅 `im.message.receive_v1`。按姓名或企业邮箱搜索需要同一应用下的用户身份和搜索权限。`mazai doctor` 不会启动订阅、实际查人或发送消息。预检通过不能保证真实通讯录可见性和消息送达。

首次在本机终端运行 `mazai init`，核对应用和本人身份后输入 `yes` 绑定。已绑定可跳过。登录和令牌由 lark-cli 管理。后台服务只复用已有绑定，无法替你确认或换号。

启动时、运行中每分钟、发送和交付回复前都会校验身份。发现身份改变或校验失败时，服务会停止。换号前运行 `mazai stop`，切换 lark-cli 登录，再运行 `mazai init` 确认替换。未确认时保留原绑定。身份核对与外部 CLI 调用并非原子操作。

## 本地授权

需要在飞书继续任务时，收到本地请求后先运行 `mazai authorize --agent codex`。确认返回 `authorized` 后再离开电脑。任务完成时，在同一会话运行 `mazai ask --agent codex "检查完成"`。马仔会按实际状态附加回复说明，正文无需重复提示。

- 仅 `authorize` 会申请本机交互授权。弹窗显示 Agent、当前目录名与会话名或一次性请求标识。拒绝、60 秒未确认、无法弹窗或订阅失败均不授予权限。Skill 会停止本次通知流程，继续本地任务。
- `ask` 不弹窗。未提前授权、授权已撤销、编号无效或服务重启时，只向本人发一条标明无法回复的通知。此时返回 `{"status":"sent","notification_only":true}`，没有等待编号，请勿补发。撤销交互授权不会禁止单向发送。
- `send` 无需会话授权，不启动订阅，也不会获得接收回复的权限。绑定后请限制其他进程对 Mazai 的访问。
- 无需设置环境变量。CLI 不再读取 `MAZAI_SESSION`，旧配置可移除。有 `CODEX_THREAD_ID` 时自动识别 Codex。其他宿主可直接使用，或通过 `--agent cursor` 等参数标记来源。名称以英文字母开头，可含数字、短横线和下划线，最长 32 字符，统一转小写。
- `mazai session` 输出 `default` 表示没有稳定的会话 ID。`authorize` 返回一次性 `grant_id`，请在 24 小时内运行 `mazai ask --agent cursor --grant 实际编号 "检查完成"`，沿用申请时的 Agent。编号仅供本地使用，首次有效提问即消耗。用 `mazai revoke --agent cursor --grant 实际编号` 可提前撤销。此时 `ask_authorized` 始终为 false。
- 稳定会话按 Agent 和会话 ID 共同区分。宿主确有独立 ID 时可以传 `--session`，不要在多个会话共用固定名称。首次允许后在服务内存中复用授权，撤销或服务退出后失效。可用 `mazai status --agent codex --session 会话名` 查看，用 `mazai revoke --agent codex --session 会话名` 撤销并取消此范围内的所有请求。
- 本机确认后启动共享订阅。订阅就绪才返回授权成功。授权本身不会发消息，也不会开始计算问题的等待时限。

## 服务日志

```sh
mazai logs
mazai logs -n 100
mazai logs -f
mazai logs -n 0 --follow
```

默认显示当前文件最后 50 行，`-n` 可选 0 到 10000 行。`-f` 持续跟踪，Ctrl+C 仅退出查看。读取日志不会启动服务。升级前的事件无法补录。示例行如下。

```text
2026-12-23T19:00:00+08:00 mode=live agent=codex event=ask state=waiting ref=7c104af390
```

`agent` 为客户端提供的宿主标签。未识别为 `unknown`，服务自身为 `service`。请只填写宿主名称，不要填用户名、路径或敏感信息。`ref` 是请求编号的短摘要，仅用于关联事件。日志记录启动、停止、发送、审批、回复、取消、超时和错误码，不写入原始错误、消息正文、收件人、会话名、完整请求编号或凭据。演示前台仍会打印模拟消息。

## 配置与数据目录

所有运行数据位于 `~/.mazai/`，目录权限为 0700。

| 文件 | 内容 |
| --- | --- |
| `config.json` | 可选的默认渠道与请求有效期 |
| `feishu-binding.json` | 本地确认的应用、账号和 profile 标识，权限 0600 |
| `logs/mazai.log` | 服务日志，目录 0700、文件 0600，单文件约 1 MiB，另保留一份 .1 备份 |
| `resume.key` | 自动生成的本地接续凭证，权限 0600，随服务重启更换，正常退出时删除 |
| `bridge.sock` | 仅本机使用的 Unix 套接字，权限 0600 |
| `serve.lock` / `start.lock` | 单实例与并发启动文件锁 |

仅需自定义时参考 [配置示例](../examples/config.example.json) 创建配置文件。当前默认渠道为 `feishu`，`timeout` 默认 24h，可设为 2h 或 30m 等正值，最大 24h。前台真实服务可以通过 `--config FILE` 指定其他路径。旧版配置需移除整个 `feishu` 字段或移走配置文件，再在本机确认身份。不要写入凭据。

## 日常调用

以下命令在真实模式下会发送消息，只在你明确需要时执行。参数选项放在正文和请求编号之前。每条纯文本最多 16 KiB，长文建议使用标准输入，避免作为命令行参数暴露。

```sh
mazai send --to me "检查完成"
mazai send --via feishu --to 张三 --stdin < review.txt
mazai send --to 张三 --department 研发部 --stdin < review.txt
mazai ask --timeout 24h "修复完成，下一步做什么？"
mazai cancel req_...
mazai cancel
```

- **分享**。Mazai 内部以用户身份排除外部联系人后搜索，只向姓名或企业邮箱精确、唯一匹配的同事以机器人身份发送。可选部门按路径关键词过滤。重名返回 `AMBIGUOUS_RECIPIENT` 和候选姓名、部门，等本人选择。结果未列全时返回 `REFINE_RECIPIENT`。查不到、未授权或无法确认均不猜测。一次性 send 不建立等待。
- **请示**。`ask` 的收件人固定为绑定的本人。不要传 `--to`（包括 `--to me`）或 `--department`。指定收件人或部门会返回 `ASK_SELF_ONLY`，不会弹窗、查人或发送，也不会自动切换到 `send`。给其他人发消息只能用 `send`，不会建立回复等待。必须在原单聊中对那条消息使用飞书的引用回复，直接发送一条新消息不会生效。只接受本人文本，校验 chat_id 和 reply_to，按 message_id 去重。每次获准交互的 ask 都有独立编号，同一个会话也能并发。新提问不会取消旧问题。
- **持续等待**。获准交互时，`mazai ask` 和 `mazai wait` 默认持续阻塞到回复、取消或请求过期。`--timeout` 是请求总有效期，默认及上限 24 小时。接续不会重置它。ask 先把编号写入 stderr，stdout 只输出一次最终 JSON。只有一个等待者能取走回复，此后状态为 `consumed`。取走后客户端断线可能丢失这次回复。
- **分段等待**。工具有执行时限时，可用 `mazai ask --wait 5m "检查完成"`。等待时长不含启动和发送时间。返回 `waiting` 后，在 30 秒内用 `mazai wait req_...` 或 `mazai wait --wait 5m req_...` 接续。仅工具界面返回、进程仍在运行时，继续等待该进程。`ask --wait 0` 立即返回编号，同样需要在 30 秒内接续。`wait --wait 0` 可以取走已有回复，但不会延长宽限期。
- **断线**。最后一个等待进程被强杀或连接意外断开后，服务保留 30 秒。用原编号重新连接，须沿用相同的 Agent 和会话标识。若使用过 `--agent cursor`，则用 `mazai wait --agent cursor req_...` 或 `mazai cancel --agent cursor req_...`。CLI 自动校验本地凭证，期间收到的回复只暂存在内存。无人接续时请求变为 `cancelled`，未取走的回复被清除，后续引用无效。若总有效期更短，请求先变为 `expired`。
- **接管**。Ctrl+C 或 SIGTERM 会尝试立即取消对应请求。用 `mazai cancel req_...` 只取消指定等待或未交付的回复。无编号的 `mazai cancel` 仅适用于稳定会话的单个等待或审批。无稳定 ID 或存在多个等待时返回 `REQUEST_ID_REQUIRED`。未获得编号时可中断原 CLI。已交付的内容无法追回。
- **失败**。`ASK_DENIED`、`ASK_TIMEOUT` 或 `ASK_PROMPT_UNAVAILABLE` 表示未获批准，`SUBSCRIPTION_FAILED` 表示订阅未就绪。`SESSION_NOT_ALLOWED` 表示等待所需的授权已失效。`SEARCH_FAILED` 检查用户登录和权限。`SEND_UNCONFIRMED` 表示投递结果无法确认，先人工核实。每次发送带独立幂等键，重新运行命令属于新发送，不自动重试。
- **重启**。本人身份绑定保留，会话授权、回复、等待编号和去重记录只在内存中。服务退出后一律失效，旧编号无法恢复。重启后若仍需交互，请在下一次本地任务开始时重新授权，之前的消息不会被重放，离线期间不保证接收。只有新的 ask 才能建立新的引用对应关系。

## Agent 与本地接管

把 [skills/mazai](../skills/mazai/SKILL.md) 放到宿主支持的 Skill 目录，并确保服务端能找到受信任的 lark-cli，Agent 能找到 mazai。Codex 可在目标目录尚不存在时执行以下命令，再重新加载 Skill。

```sh
mkdir -p ~/.agents/skills
test ! -e ~/.agents/skills/mazai && cp -R skills/mazai ~/.agents/skills/
```

安装 Skill 后，说“做完让马仔告诉我”即可。Agent 立即调用 `authorize`，完成时调用 `ask`。授权有效时等待一次引用回复。请在飞书中对原消息选择“回复”，发送文本。需要持续多轮时请明确说明。“只通知我，不用等”和“把 PR 审查结果发给张三”都会单向发送。此规则只影响 Skill 如何选择命令，直接运行 `mazai send --to me` 仍然只发送一次。

默认无需 Hook。服务通过本机套接字感知 CLI 退出。Skill 收到本地新指令后先取消原等待，再处理新指令。如果宿主保留 CLI 子进程，并且暂时不把新输入交给 Agent，服务无法仅凭连接判断你已接管。此时可在同一会话手动执行 `mazai cancel req_...`，或按需配置 Hook。

### 可选的 Codex Hook

可选的 [Codex Hook 示例](../examples/hooks.example.json) 在 UserPromptSubmit 和 Interrupt 时调用 `mazai cancel --hook`。参照 [Codex Hooks 文档](https://developers.openai.com/codex/hooks/) 将相应条目合并到本机 hooks.json，建议将命令改成可信绝对路径。不要覆盖已有 Hook。默认不自动安装。新增或修改后，在 Codex CLI 运行 `/hooks`，检查并信任这两个 Hook，未信任时 Codex 会跳过它们。Hook 只提取事件类型和 session_id，不向服务传输本地提示词。Hook 仅针对对应 Codex 会话，多个并行请求时不会批量取消。若宿主不支持、阻塞期间不触发 Hook 或 ID 不一致，请在本机用相同会话名手动 cancel。已验证模拟 Hook 输入，尚未对真实 Agent 注入 Hook 测试。
