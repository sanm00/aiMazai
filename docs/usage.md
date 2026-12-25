# 马仔使用手册

## 安装与配置

使用同一版本的 CLI、服务和 Skill。替换 CLI 前，先用当前版本运行 `mazai stop`。服务按需启动。运行 `mazai init` 在本机确认绑定，`mazai config` 查看脱敏配置。

`~/.mazai/config.json` 是唯一的账号绑定来源。配置仅支持[示例](../examples/config.example.json)中的字段。若已有文件包含 `timeout`，移除该字段并保留 `channels`。缺少绑定时需要重新运行 `mazai init`。

## 发送已有内容

```sh
mazai send --agent codex --to me --stdin < review.md
mazai send --to me --one-way "仅通知"
mazai send --agent codex --to 张三 --department 研发 --stdin < review.md
mazai send --agent codex --to user@example.com --file report.pdf
mazai send --agent codex --group 研发群 --file screenshot.png
```

- 只指定一个收件人或内部群。使用完整姓名、企业邮箱、群全名或群 ID。马仔负责查找并验证，重名时先确认部门或准确群 ID。
- 给本人默认可回复，包括测试消息、文件、图片和通过姓名或邮箱匹配到本人的消息。在正在执行的 Codex 原会话中运行，由 CLI 自动识别。先批准本机连接并启动监听，再由机器人发送。缺少会话、未接入的 Agent、已有连接、拒绝授权或监听失败时，不会自动降级或重复发送。
- 明确要求单向时才用 `--one-way`，无需会话或授权。给同事和群聊始终以本人身份单向发送。单向消息不绑定回复。
- 已有内容直接调用 `send`，无需先 `connect`。只发送指定原文一次，当前轮的最终回答不会再发。收到的引用回复会暂存到当前轮结束，随后按顺序接续，后续远程回答自动发送。排队和执行期间不计空闲时间。
- 大于 16 KiB 的文本原样转为 `message.md`，文件上限 30,000,000 字节。常见图片直接显示。用 `--stdin` 保留评审原文及末尾换行。文件须为本机普通文件，不能使用软链接。
- 自动化使用 `--json`。仅 `sent` 和 `delivery=confirmed` 且没有 `demo=true` 表示渠道确认。本人消息还需 `connected=true` 才可引用回复。状态不明或连接中断时先核对实际消息，不自动重发。

## 完成后通知与连续对话

需要完成后通知时，在本机已创建的 Codex 任务开始时让 Skill 运行以下命令。也可以在本机另一个终端用 `--session` 显式指定正在执行的线程 UUID。

```sh
mazai connect --agent codex --json
mazai sessions
mazai status --agent codex
mazai disconnect --agent codex
```

1. 默认从 `CODEX_THREAD_ID` 识别原会话，不选择最近的聊天。默认使用当前 macOS 用户的 Codex 数据目录。不支持其他机器、无稳定 ID 或尚未实现适配器的 Agent。
2. 服务读取线程和队列，拒绝已完成的历史轮次或已有排队输入。核对本机弹窗的线程、目录、渠道和期限。授权成功并启动订阅后返回 `connected`。不会延长已有授权。其他 Agent 给本人发送时须明确选择 `--one-way`。
3. 当前轮次完成后，服务将最终回答发给本人。引用最新通知或附件回复文本，长度不超过 16 KiB。无引用、其他账号、群聊、旧通知或编辑后的消息不触发远控。新通知发送期间，旧通知只接受结束指令。等待发送回执期间，每个正在发送的连接最多暂存 32 条不重复的候选回复，确认后按到达顺序处理匹配的回复。暂存区溢出时立即断开该连接，丢弃未投递的回复。
4. 任务完成后无需回复「结束」。每次渠道确认发出结果后，默认等待 30 分钟。收到有效回复即停止计时，排队、执行和发送结果期间不计空闲时间。若已有待处理回复，直接继续下一轮。超时后自动断开，旧消息的引用回复不再生效。
5. 想提前断开时，可引用回复「结束」或 `/stop`，也可在本地用 `mazai disconnect --ref 编号`、`mazai disconnect --session 会话ID` 或 `mazai disconnect --all`。用 `mazai status --session 会话ID` 查询连接。查询和断开时，若多个 Agent 使用同一会话 ID，需指定 `--agent`。未找到连接时，查询显示未连接，断开会报错。本地输入新指令、检测到其他队列项、身份变化、过期或服务重启都会使原连接失效。下次需重新授权。
6. 断开仅结束消息接续。已开始的任务请在原宿主中停止。服务会尝试撤回尚未领取的消息，异常退出、主机休眠和并发领取可能使撤回失败。不要依赖断开来保证任务没有执行。

| sessions 状态 | 含义 |
| --- | --- |
| running | 正在观察这一轮 |
| notifying | 正在向本人发送原文或最终回答 |
| listening | 已发送，等待本人引用回复 |
| queued | 已提交到 Agent 队列，尚未确认领取 |
| unknown | 原宿主持久化状态暂时无法确认，继续观察，禁止重复投递 |

### 空闲超时

在 `~/.mazai/config.json` 中设置 `"idle_timeout": "30m"`，也可用 `15m`、`1h` 等正时长。省略时默认 30 分钟。用 `mazai config` 核对，重启服务后生效。重启会清空已有授权。

`authorization_ttl` 限制整个连接的授权时长，默认 24 小时，任务执行和回复都不会延长授权。两个期限以先到者为准。`mazai sessions` 和当前会话的 `mazai status` 会在空闲断开早于授权到期时显示空闲断开时间（JSON 字段 `idle_expires_at`）。超时断开会在日志里记录 `idle_timeout`。

## 诊断与管理

- `mazai agents` 只检查适配器和 CLI 路径。实际会话读取及队列能力在连接时验证，排队写入以实际回执为准。
- `mazai init` 在本机终端完成绑定，`mazai doctor` 预检账号及飞书命令，不发消息。真实收发要求本机已有 lark-cli 登录。预检不保证线上权限和消息送达。
- `mazai channels` 查看绑定和订阅。服务停止后用 `channels add feishu`、`channels remove feishu` 或 `channels set-default feishu` 管理。当前只提供飞书。单次指定 `--via` 不会切换运行中的服务。
- `mazai config` 脱敏展示配置。默认目录 `~/.mazai` 为 0700，含绑定的 `config.json` 为 0600。自定义 `serve --live --config` 仅加载偏好。
- `send` 和 `connect` 按需启动服务。可在本机终端运行 `mazai serve --live`。默认 `serve` 等同离线演示。用 `mazai stop` 停止。
- `mazai logs -n 50 -f --agent codex` 跟踪 `~/.mazai/logs/mazai.log`。投递未知、领取超时、身份校验或通知失败时连接关闭，查看日志与原聊天核对。不要自动重试。
