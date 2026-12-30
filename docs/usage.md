# 马仔使用手册

## 安装与配置

使用同一版本的 CLI、服务和 Skill。替换 CLI 前，先用当前版本运行 `mazai stop`。服务按需启动。运行 `mazai init` 创建并检查核心数据目录。使用 `mazai channels` 和 `mazai agents` 查看支持的渠道与宿主。选择 `mazai agents init codex`、`mazai agents init dsh` 或 `mazai agents init codex dsh` 安装所需组件。使用 `mazai config` 查看脱敏配置。

`~/.mazai/config.json` 是唯一的账号绑定来源。配置仅支持[示例](../examples/config.example.json)中的字段。若已有文件包含 `timeout`，移除该字段并保留 `channels`。缺少绑定时运行 `mazai channels init feishu`。

## 发送已有内容

```sh
mazai send --agent codex --to me --stdin < review.md
mazai send --to me --one-way "仅通知"
mazai send --agent codex --to 张三 --department 研发 --stdin < review.md
mazai send --agent codex --to user@example.com --file report.pdf
mazai send --agent codex --group 研发群 --file screenshot.png
mazai send --group 研发群 --at 张三 --at 李四 "构建完成，请验证"
mazai send --group 研发群 --at 张三 --stdin < review.md
```

- 只指定一个收件人或内部群。使用完整姓名、企业邮箱、群全名或群 ID。马仔负责查找并验证，重名时先确认部门或准确群 ID。
- 给本人默认可回复，包括测试消息、文件、图片和通过姓名或邮箱匹配到本人的消息。在正在执行的 Codex 或 DSH 原会话中运行，由 CLI 自动识别。首次使用时批准本机会话授权并启动监听，再由机器人发送。缺少会话、未接入的 Agent、已有连接、拒绝授权或监听失败时，不会自动降级或重复发送。
- 明确要求单向时才用 `--one-way`，无需会话或授权。给同事和群聊始终以本人身份单向发送。单向消息不绑定回复。
- 飞书群里每个 `--at` 指定一位成员。马仔用本人身份读取群成员（需群成员读取权限，如 `im:chat.members:read`），按群内完整姓名或当前应用的 `open_id` 精确匹配。重名时请改用 `open_id`。名单不完整、找不到成员或无法消歧时，整条消息都不发送。
- 提醒按指定顺序去重，放在同一条消息的首行，正文保留原文。直接写 `@张三` 不会自动匹配成员。使用 `--at` 时只支持不超过 16 KiB 的纯文本或 Markdown，不支持附件、内嵌 `<at>` 标签或 @所有人。
- 已有内容直接调用 `send`，无需先 `connect`。只发送指定原文一次，当前轮的最终回答不会再发。收到的引用回复会暂存到当前轮结束，随后按顺序接续，后续远程回答自动发送。排队和执行期间不计空闲时间。
- 飞书发送时自动识别常见 Markdown 标记，包括标题、列表、引用、加粗、链接、表格和代码。命中时将完整原文放入富文本消息（`post`）的单个 `md` 段落，其余正文按普通文本发送。实际样式取决于飞书客户端。本人可以引用最新富文本消息回复文字。
- 大于 16 KiB 的文本原样转为 `message.md`，文件上限 30,000,000 字节。常见图片直接显示。用 `--stdin` 保留评审原文及末尾换行。文件须为本机普通文件，不能使用软链接。
- 自动化使用 `--json`。仅 `sent` 和 `delivery=confirmed` 且没有 `demo=true` 表示渠道确认。本人消息还需 `connected=true` 才可引用回复。状态不明或连接中断时先核对实际消息，不自动重发。

## 完成后通知与连续对话

提交「由马仔接管」「完成后用马仔通知我」等明确请求时，原生插件可提前请求本机授权。Codex 首次使用或插件变更后，请在 `/hooks` 或设置 → Hooks 中审核马仔的 `UserPromptSubmit`。DSH 安装后重启桌面端。插件未触发时沿用原有的连接授权流程。拒绝或超时后不会自动重试。

需要完成后通知时，让 Skill 在当前任务开始时运行 `connect`。两个宿主都能自动识别。显式指定宿主时，Codex 使用 `--agent codex`，DSH 使用 `--agent deepseek`（也接受 `dsh`）。只有 Codex 支持从另一终端用 `--session` 指定执行中的线程 UUID。

```sh
mazai connect --json
mazai sessions
mazai status
mazai disconnect
```

1. Codex 从 `CODEX_THREAD_ID` 识别原会话，DSH 从 `DSH_SESSION_ID` 识别本机活动会话。两者同时存在时不自动选择。DSH 需要[安装插件](../README.md)，`mazai agents --json` 中 `deepseek` 的 `bridge_ready` 应为 `true`。重启 DSH 或替换活动会话实例后，旧授权不能复用。不支持其他机器、无稳定 ID 或尚未实现适配器的 Agent。
2. 服务读取线程和队列，拒绝已完成的历史轮次或已有排队输入。首次授权时核对本机弹窗的线程、目录、渠道和期限。同一服务、账号、Agent、会话和工作目录在授权期内再次明确请求完成通知或给本人发送可回复消息时，复用授权，JSON 返回 `reused=true`。每次都要调用对应的 `connect` 或 `send`，仅授权不会自动转发本地对话。其他 Agent 给本人发送时须明确选择 `--one-way`。
3. 可以在宿主中途提问前或回答后连接。通过问题卡片提交的匹配答复会保留连接，从聊天框追加指令会结束旧连接。如果追加时明确要求通知，马仔会按更新后的输入重新连接。若上一条通知仍在发送，马仔会等回执返回，核对任务仍在进行且输入未变后再连接。当前轮次完成后，服务将最终回答发给本人。引用最新通知或附件回复文本，长度不超过 16 KiB。无引用、其他账号、群聊、旧通知或编辑后的消息不触发远控。新通知发送期间，旧通知只接受结束指令。等待发送回执期间，每个正在发送的连接最多暂存 32 条不重复的候选回复，确认后按到达顺序处理匹配的回复。暂存区溢出时立即断开该连接，丢弃未投递的回复。
4. 任务完成后无需回复「结束」。每次渠道确认发出结果后，默认等待 30 分钟。收到有效回复即停止计时，排队、执行和发送结果期间不计空闲时间。若已有待处理回复，直接继续下一轮。超时后自动断开，旧消息的引用回复不再生效。
5. 想撤销授权时，可引用回复「结束」或 `/stop`，也可在本地用 `mazai disconnect --ref 编号`、`mazai disconnect --session 会话ID` 或 `mazai disconnect --all`。用 `mazai status --session 会话ID` 查询连接。查询和断开时，若多个 Agent 使用同一会话 ID，需指定 `--agent`。本地接管或空闲超时后，旧消息失效，`mazai status --json` 显示 `authorized=true` 和 `connected=false`。此时仍可用 `disconnect` 撤销授权。撤销、到期、身份变化或重启后需重新审批。
6. 撤销不会中止本地任务。已开始的任务请在原宿主中停止。服务会尝试撤回尚未领取的消息，异常退出、主机休眠和并发领取可能使撤回失败。不要依赖断开来保证任务没有执行。

| sessions 状态 | 含义 |
| --- | --- |
| authorized | 已保留授权，当前没有转发任务，不能引用旧消息回复 |
| running | 正在观察这一轮 |
| notifying | 正在向本人发送原文或最终回答 |
| listening | 已发送，等待本人引用回复 |
| queued | 已提交到 Agent 队列，尚未确认领取 |
| unknown | 原宿主持久化状态暂时无法确认，继续观察，禁止重复投递 |

### 空闲超时

在 `~/.mazai/config.json` 中设置 `"idle_timeout": "30m"`，也可用 `15m`、`1h` 等正时长。省略时默认 30 分钟。用 `mazai config` 核对，重启服务后生效。重启会清空已有授权。

`authorization_ttl` 从首次授权起计算，默认 24 小时。复用、任务执行和回复都不会延长授权。空闲超时只结束当前连接。`mazai sessions` 和当前会话的 `mazai status` 会在空闲断开早于授权到期时显示空闲断开时间（JSON 字段 `idle_expires_at`）。超时断开会在日志里记录 `idle_timeout`。

## 诊断与管理

- `mazai agents` 显示宿主是否已安装及接入状态。`uninitialized` 表示尚未就绪，Codex 的 `review_required` 表示需审核 Hook，`disabled` 表示 Hook 已停用，`unknown` 表示未能核实。`offline` 表示 DSH 插件已登记但桥接未连接，`ready` 表示所需组件已就绪。实际会话读取及队列能力在连接时验证，排队写入以实际回执为准。
- `mazai channels init feishu` 在本机终端按需安装飞书 CLI，引导登录、绑定并预检权限。重复执行时复用已有授权和匹配的绑定。`mazai doctor` 预检账号及飞书命令，不发消息。真实收发要求本机已有 lark-cli 登录。预检不保证线上权限和消息送达。
- `mazai channels` 查看绑定和订阅。服务停止后用 `channels init feishu`、`channels remove feishu` 或 `channels set-default feishu` 管理。当前只提供飞书。单次指定 `--via` 不会切换运行中的服务。
- `mazai config` 脱敏展示配置。默认目录 `~/.mazai` 为 0700，含绑定的 `config.json` 为 0600。自定义 `serve --live --config` 仅加载偏好。
- `send` 和 `connect` 按需启动服务。可在本机终端运行 `mazai serve --live`。默认 `serve` 等同离线演示。用 `mazai stop` 停止。
- `mazai logs -n 50 -f --agent codex` 跟踪 `~/.mazai/logs/mazai.log`。投递未知、领取超时、身份校验或通知失败时连接关闭，查看日志与原聊天核对。不要自动重试。
