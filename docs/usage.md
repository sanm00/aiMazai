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

## 终端与 Agent

以下命令适用于 v0.3.0 源码版。用 `mazai --help` 查看分组，用 `mazai ask --help` 查看参数。旧命令 `authorize` 仍等同于 `auth`，`serve` 仍可启动离线演示。

日常命令在终端显示中文提示和表格，重定向或管道默认输出 JSON。Agent 应始终显式传 `--json`，用 `--agent` 标明调用方，用 `--stdin` 传正文。需要保留终端文本时可用 `--json=false`。前台服务、演示、帮助、版本和旧版 `session` 保留文本输出。绑定与移除仍需本机交互终端。

```sh
mazai auth --agent codex --via feishu --json
# 完成任务时使用上一步返回的 channel。若返回 grant_id，再加 --grant 实际编号。
mazai ask --agent codex --via feishu --json --stdin < result.txt
```

上面的 ask 会实际发送消息。成功退出码为 0，操作失败为 1，日常命令参数错误为 2。JSON 模式下错误包含 `status`、`code` 和 `message`，例如 `ASK_SELF_ONLY`。请按状态处理 `expired`、`cancelled` 或 `notification_only`，退出码 0 不代表有回复。等待回执和本机确认提示写入 stderr。只有 stdout 中的 `replied` 才包含后续指令。

## 运行模式

| 命令 | 效果 |
| --- | --- |
| `mazai demo` | 前台离线演示，用 `reply` 模拟回复，输入 `quit` 退出 |
| `mazai doctor` | 读取登录状态与绑定记录，执行三项 dry-run |
| `mazai init` | 本机确认身份或换号，并运行预检 |
| `mazai auth` / `mazai send` / `mazai ask` | 复用已运行的服务，若无服务则按需启动已绑定的真实渠道 |
| `mazai serve --live` | 可选的前台真实模式，支持交互绑定，需保持终端打开 |
| `mazai channels [--json]` | 查看已实现的 IM、默认渠道、绑定和订阅状态 |
| `mazai config` | 查看配置路径、超时和脱敏后的绑定 |
| `mazai channels add feishu` | 在本机添加或重新确认飞书账号 |
| `mazai channels set-default feishu` | 将已绑定的渠道设为默认 |
| `mazai channels remove feishu` | 在本机确认解除绑定，保留 lark-cli 登录 |
| `mazai revoke --ref 短编号` | 撤销 sessions 中指定的授权并取消对应等待 |
| `mazai sessions [--json]` | 查看仍然有效的授权及剩余时间 |
| `mazai auth --agent codex --renew` | 在 Mac 上确认续期，拒绝时保留原有期限 |
| `mazai revoke --all` | 清空所有会话和一次性授权，取消进行中的授权与等待 |
| `mazai session` | 显示客户端当前的会话标识 |
| `mazai status` | 查看运行时长、配置路径、渠道和会话统计。运行时 `ask_authorized` 表示当前会话是否获准交互，`reconnect_seconds` 表示接续宽限秒数 |
| `mazai cancel req_...` | 仅取消指定请求，保留已有授权 |
| `mazai logs [-n 50] [-f]` | 查看或持续跟踪服务日志，不启动服务 |
| `mazai revoke` | 撤销本会话的交互授权并取消等待 |
| `mazai stop` | 停止整个服务，清除所有会话授权和等待 |

服务一次只运行一个实例。升级时，确认没有需要保留的等待，再用 `mazai stop` 关闭旧后台服务或在前台输入 `quit`。新版客户端使用独立的请求类型，旧服务无法触发首次 ask 弹窗。升级时请同步更新 CLI、服务和 Skill。后台服务启动后保持运行，不随单次调用结束。管理命令、Hook 和 `wait` 都不会启动服务。**离线测试始终指定 `--via demo`**，这样即使演示已退出也不会启动飞书。需要确保真实渠道时指定 `--via feishu`。

## 查询渠道与会话

当前仅支持飞书。配置变更前请等任务结束并停止服务。用 `channels set-default` 保存默认渠道，临时选择用 `--via feishu`。指定渠道不可用时直接报错。当前服务一次运行一个渠道。跟进任务时沿用 `auth` 返回的渠道，不迁移等待或授权。

列表查询只读，在终端输出表格。指定 `--json` 时返回数组，空列表为 `[]`。查询不会启动服务、调用飞书 CLI、弹窗或发送消息。

- `mazai channels` 只展示当前版本实际支持的 IM。星号标记默认渠道。能力列的 `send`、`ask`、`search` 分别代表发送、交互和查人。离线演示不属于 IM。
- `unbound` 表示本地未绑定，`idle` 表示已有绑定、未监听，`listening` 表示服务的共享订阅已就绪，`error` 表示本地记录读取失败或格式异常。共享监听可能在授权到期后继续运行，回复仍需匹配有效请求。列表无法判断登录是否过期。用 `mazai doctor --via feishu` 预检当前登录，首次绑定用 `mazai init --via feishu`。
- `mazai sessions` 只展示服务内存中的稳定会话授权（`session`）及未使用的一次性授权（`once`）。使用过的一次性授权不再列出。服务停止时列表为空。使用 `status` 中的 `ref` 对照当前会话。它是随机显示编号，可以用 `mazai revoke --ref 短编号` 撤销。可输入至少六位的唯一前缀，重名时拒绝操作。编号不能用于接续或授权。WAITING 包含尚未交付的回复。表格和 JSON 均不含原会话名、授权凭证、请求编号或消息正文。

## 飞书登录与绑定

适配器按 lark-cli 1.0.101 实现。马仔根据收件人的飞书账号自动选择发送身份，无需传入身份参数。

- **给同事**。使用本机绑定的用户身份搜索并发送。需要通讯录搜索权限，以及 [飞书 CLI 用户发送权限](https://github.com/larksuite/cli/blob/v1.0.101/skills/lark-im/references/lark-im-messages-send.md) `im:message.send_as_user` 和 `im:message`。
- **给自己**。`send --to me`、姓名或企业邮箱匹配到本人，以及所有 `ask` 都由机器人发送。机器人需要能向本人发送单聊消息，接收回复还需订阅 `im.message.receive_v1`。
- **文件和长正文**。上传和发送使用同一身份。缺少权限或发送失败时不会换身份重试。

`mazai doctor` 的 `send` 检查机器人发送，`send_user` 检查用户发送。预检不会启动订阅、实际查人或发送消息，不能保证授权范围和真实投递结果。

首次在本机终端运行 `mazai init`，核对应用和本人身份后输入 `yes` 绑定。已绑定可跳过。登录和令牌由 lark-cli 管理。后台服务只复用已有绑定，无法替你确认或换号。

启动时、运行中每分钟、发送和交付回复前都会校验身份。发现身份改变或校验失败时，服务会停止。换号前运行 `mazai stop`，切换 lark-cli 登录，再运行 `mazai init` 确认替换。未确认时保留原绑定。身份核对与外部 CLI 调用并非原子操作。

### 给同事写消息

使用马仔 Skill 时，Agent 会在发送前把日常消息润色成聊天口吻。三字中文姓名取后两个字，如“家建，下午三点方便开个会吗？”两字姓名取末字加“哥”，如“明哥，今天下班前记得交一下周报。”有指定称呼时优先使用，只有邮箱或无法确定姓名时省略称呼。收件人仍按完整姓名或企业邮箱匹配。

直接运行 `mazai send` 按传入的正文发送。要求原样转发时，Skill 也不加称呼或改写。评审默认逐字转发，单独发送图片或文件不会附加问候。

## 本地授权

稳定会话和一次性授权都从本机确认、订阅就绪时起算，默认 24 小时。授权成功返回 `authorized_at`、`expires_at` 和 `remaining_seconds`。复用授权、接收回复、调用 `wait` 都不延长有效期。稳定会话可在开始长任务前通过 `mazai auth --agent codex --renew` 主动续期。续期需本机确认，拒绝或超时不改变尚未到期的旧授权。飞书消息不能触发续期。

`ask` 发送时会附上实际回复截止时间，取当时的授权到期时间和问题到期时间中较早的一项。后续续期不会延长已有等待。授权在任务完成前失效时只通知本人。在等待或交付回复时到期则返回 `AUTH_EXPIRED`，丢弃未交付的内容，不重新提问。

需要在飞书继续任务时，收到本地请求后先运行 `mazai auth --agent codex`。确认已授权（JSON 返回 `authorized`） 后再离开电脑。任务完成时，在同一会话运行 `mazai ask --agent codex "检查完成"`。马仔会按实际状态附加回复说明，正文无需重复提示。

- 仅 `auth` 会申请本机交互授权。弹窗显示 Agent、当前目录名与会话名或一次性请求标识。拒绝、60 秒未确认、无法弹窗或订阅失败均不授予权限。Skill 会停止本次通知流程，继续本地任务。
- `ask` 不弹窗。未提前授权、授权已撤销、编号无效或服务重启时，只向本人发送单向通知或文件。此时 JSON 包含 `{"status":"sent","notification_only":true}`，没有等待编号，请勿补发。撤销交互授权不会禁止单向发送。
- `send` 无需会话授权，不启动订阅，也不会获得接收回复的权限。绑定后请限制其他进程对 Mazai 的访问。
- 无需设置环境变量。CLI 不再读取 `MAZAI_SESSION`，旧配置可移除。有 `CODEX_THREAD_ID` 时自动识别 Codex。其他宿主可直接使用，或通过 `--agent cursor` 等参数标记来源。名称以英文字母开头，可含数字、短横线和下划线，最长 32 字符，统一转小写。
- `mazai session` 输出 `default` 表示没有稳定的会话 ID。`auth` 返回一次性 `grant_id`，请在授权有效期内运行 `mazai ask --agent cursor --grant 实际编号 "检查完成"`，沿用申请时的 Agent。编号仅供本地使用，首次有效提问即消耗。用 `mazai revoke --agent cursor --grant 实际编号` 可提前撤销。此时 `ask_authorized` 始终为 false。
- 稳定会话按 Agent 和会话 ID 共同区分。宿主确有独立 ID 时可以传 `--session`，不要在多个会话共用固定名称。首次允许后在服务内存中复用授权，到期、撤销或服务退出后失效。可用 `mazai status --agent codex --session 会话名` 查看，用 `mazai revoke --agent codex --session 会话名` 撤销并取消此范围内的所有请求。
- 本机确认后启动共享订阅。订阅就绪才返回授权成功。授权本身不会发消息，也不会开始计算问题的等待时限。

## 文件与长正文

需要支持文件的客户端和服务。升级前先等已有任务结束，再停止旧服务。用 `mazai channels --json` 检查 `file` 和 `max_file_bytes`。本机 lark-cli 1.0.101 的文件上传接口列出 `im:resource:upload`、`im:resource` 权限。请检查对应身份的上传权限。`doctor` 不验证上传或实际投递。

以下示例会真实发送，请按需选择一条。交互式提问需先按上节完成授权。

```sh
mazai send --to 张三 --file "小猫挥爪.png"
mazai send --to 张三 --file "评审报告 1.pdf"
mazai send --to 张三 --stdin < review.md
mazai ask --agent codex --file review.md
```

- `--file`、正文参数、`--stdin` 三选一。马仔读取文件头判断是否发送图片消息。只能指定一个非空本地普通文件，不接受目录、符号链接或 URL。
- `send` 和 `ask` 自动将识别出的 PNG、JPEG、GIF、WebP、BMP、ICO 作为飞书图片消息展示，无需更改参数。马仔不重新编码图片。用户身份上传图片需有 [`im:resource` 权限](https://github.com/larksuite/cli/blob/v1.0.101/skills/lark-im/SKILL.md#images)。
- 图片上限为 10,000,000 字节。按[飞书图片限制](https://open.feishu.cn/document/uAjLw4CM/ukTMukTMukTM/reference/im-v1/guide/faq)，GIF 每边最多 2,000 像素，其他格式每边最多 12,000 像素。马仔会预检 JPEG、PNG、GIF 的尺寸，其他格式由飞书校验。超出本地预检限制或未识别的文件按原名作为附件发送。图片上传或发送失败时不会改发附件。
- 确认图片消息发出后，JSON 同时返回 `image_sent: true` 和 `file_sent: true`。后者兼容已有文件处理流程，只有一条图片消息。普通附件只返回 `file_sent: true`。已授权的 `ask` 仍另发文字提示，引用该提示回复即可。
- UTF-8 正文按原始字节计数，恰好 16 KiB 仍发文本，超过后自动发送 `message.md`。保留换行、缩进和所有评审内容。显式文件与自动附件上限均为 30,000,000 字节，不会自动拆分。
- 授权有效的文件 `ask` 会先发文件，再发一条文字提示。请在原单聊引用**文字提示**回复。直接回复文件无法接续。上传时间计入本次请求的总时限。未授权时只发文件，返回 `notification_only: true`。
- `file_sent: true` 表示马仔已取得文件消息回执。如果后续提示发送失败，原文件可能已被对方读取，勿重发。取消或过期不会撤回已送达的文件。
- `INVALID_FILE` 表示本地文件无效，`FILE_TOO_LARGE` 表示超限，`FILE_UNSUPPORTED` 表示当前渠道或旧服务不支持文件。`FILE_UPLOAD_FAILED` 表示上传未确认，未发出文件消息。`SEND_UNCONFIRMED` 或连接中断时请先人工核实。

## 服务日志

```sh
mazai logs
mazai logs --agent codex -n 100
mazai logs -f
mazai logs -n 0 --follow
```

默认显示当前文件最后 50 行，`-n` 可选 0 到 10000 行。`-f` 持续跟踪，Ctrl+C 仅退出查看。读取日志不会启动服务。升级前的事件无法补录。示例行如下。

```text
2026-12-23T19:00:00+08:00 mode=live agent=codex event=ask state=waiting ref=7c104af390
```

`agent` 为客户端提供的宿主标签。未识别为 `unknown`，服务自身为 `service`。请只填写宿主名称，不要填用户名、路径或敏感信息。按 Agent 过滤后再取最后 N 条。JSON 模式返回日志字符串数组，跟踪时每行是一个 JSON 字符串。日志中的 `ref` 是请求或授权编号的短摘要，仅用于关联事件。日志记录启动、停止、发送、审批、回复、取消、超时和错误码，不写入原始错误、消息正文、收件人、会话名、完整请求编号或凭据。演示前台仍会打印模拟消息。

### 飞书发送诊断

用 `mazai logs --agent codex -n 50` 查看最近的事件。按同一个 `ref` 找到开始与结束两行。以下是两个独立的模拟失败。

```text
2026-12-24T15:01:47+08:00 mode=live agent=codex event=send state=SEND_UNCONFIRMED ref=19c6a27d0b stage=send_file reason=api_error api_code=230001 api_message="Invalid parameter" trace_id=20261224150147ABCDEF
2026-12-24T15:02:19+08:00 mode=live agent=codex event=send state=SEND_UNCONFIRMED ref=17cdb232aa stage=send_text reason=missing_chat_id
```

- `stage` 区分查人 `search`、上传附件 `upload`、上传图片 `upload_image`、发送图片 `send_image`、发送附件 `send_file` 和发送文字 `send_text`。文件提问的第二条提示属于 `send_text`。
- `reason=api_error` 时查看飞书 `api_code`。错误描述 `api_message` 只保留可识别的常见诊断短语，其他内容省略，完全无法识别时显示 `[redacted]`。仅在上游提供且格式通过校验时记录 `trace_id`，来源为 `log_id`、`trace_id` 或 `request_id`。向飞书排查时可提供该值，公开分享日志前请将它遮盖。
- `cli_exec`、`cli_exit`、`cli_error` 分别表示命令执行异常、异常退出且无可解析的错误、收到未带有效 API 码的错误。超时和取消分别记为 `timeout` 和 `cancelled`。
- `empty_output`、`invalid_json`、`invalid_envelope`、`invalid_data`、`dry_run` 分别表示输出为空、JSON 无效、外层格式异常、数据格式异常和试运行。回执中缺少或格式异常的 `message_id`、`chat_id`、`file_key` 和 `image_key` 分别带有 `missing_` 或 `invalid_` 前缀，不记录实际值。

诊断只写入本地服务日志，`send` 和 `ask` 的返回格式保持不变。看到 `SEND_UNCONFIRMED` 时先核实是否收到，再决定是否重发。升级后需要由新版服务处理请求，历史日志无法补录。

## 配置与数据目录

所有运行数据位于 `~/.mazai/`，目录权限为 0700。

| 文件 | 内容 |
| --- | --- |
| `config.json` | init 生成的偏好与非密钥绑定标识，权限 0600 |
| `feishu-binding.json.bak` | 从旧版迁移完成后的绑定备份，仅供本地保管 |
| `logs/mazai.log` | 服务日志，目录 0700、文件 0600，单文件约 1 MiB，另保留一份 .1 备份 |
| `resume.key` | 自动生成的本地接续凭证，权限 0600，随服务重启更换，正常退出时删除 |
| `bridge.sock` | 仅本机使用的 Unix 套接字，权限 0600 |
| `serve.lock` / `start.lock` | 单实例与并发启动文件锁 |

`mazai init` 自动生成统一配置，保留已有时限。登录信息由 lark-cli 维护。马仔只保存渠道的 profile、应用 ID 和本人标识，`mazai config` 会遮盖应用 ID 和本人标识。不要把令牌或密钥写入配置。

升级时，缺少 channels 字段才会兼容读取旧版 `feishu-binding.json`。只读查询不会迁移文件。运行 `mazai init` 核验账号，成功写入新配置后旧文件改名为 .bak。显式的空 channels 表示无绑定。请按 [配置示例](../examples/config.example.json) 修改偏好，避免覆盖已生成的 channels。

当前默认渠道为 `feishu`，`timeout` 默认 24h，可设为 2h 或 30m 等正值，最大 24h。`authorization_ttl` 独立控制授权期限，默认 `24h`，可设置为 `8h`、`90m` 等正时长。服务启动时加载配置，更改后需重启。前台真实服务可以通过 `--config FILE` 临时指定偏好文件，身份绑定始终来自本机默认配置。

## 日常调用

以下命令在真实模式下会发送消息，只在你明确需要时执行。参数选项放在正文和请求编号之前。长文请用标准输入，避免作为命令行参数暴露。

```sh
mazai send --to me "检查完成"
mazai send --via feishu --to 张三 --stdin < review.txt
mazai send --to 张三 --department 研发部 --stdin < review.txt
mazai ask --timeout 24h "修复完成，下一步做什么？"
mazai cancel req_...
mazai cancel
```

- **分享**。Mazai 搜索时排除外部联系人，只有姓名或企业邮箱精确、唯一匹配才发送。可选部门按路径关键词过滤。交互终端重名时可选择序号。非交互或 JSON 模式重名返回 `AMBIGUOUS_RECIPIENT` 和候选姓名、部门，等本人选择。结果未列全时返回 `REFINE_RECIPIENT`。查不到、未授权或无法确认均不猜测。一次性 send 不建立等待。
- **请示**。`ask` 的收件人固定为绑定的本人。不要传 `--to`（包括 `--to me`）或 `--department`。指定收件人或部门会返回 `ASK_SELF_ONLY`，不会弹窗、查人或发送，也不会自动切换到 `send`。给其他人发消息只能用 `send`，不会建立回复等待。必须在原单聊中对那条消息使用飞书的引用回复，直接发送一条新消息不会生效。只接受本人文本，校验 chat_id 和 reply_to，按 message_id 去重。每次获准交互的 ask 都有独立编号，同一个会话也能并发。新提问不会取消旧问题。
- **持续等待**。获准交互时，`mazai ask` 和 `mazai wait` 默认持续阻塞到回复、取消、授权到期或请求过期。`--timeout` 是请求总有效期，默认及上限 24 小时。接续不会重置它。ask 先把编号写入 stderr，JSON 模式下 stdout 只输出一次最终结果。只有一个等待者能取走回复，此后状态为 `consumed`。取走后客户端断线可能丢失这次回复。
- **分段等待**。工具有执行时限时，可用 `mazai ask --wait 5m "检查完成"`。等待时长不含启动和发送时间。返回 `waiting` 后，在 30 秒内用 `mazai wait req_...` 或 `mazai wait --wait 5m req_...` 接续。仅工具界面返回、进程仍在运行时，继续等待该进程。`ask --wait 0` 立即返回编号，同样需要在 30 秒内接续。`wait --wait 0` 可以取走已有回复，但不会延长宽限期。
- **断线**。最后一个等待进程被强杀或连接意外断开后，服务保留 30 秒。用原编号重新连接，须沿用相同的 Agent 和会话标识。若使用过 `--agent cursor`，则用 `mazai wait --agent cursor req_...` 或 `mazai cancel --agent cursor req_...`。CLI 自动校验本地凭证，期间收到的回复只暂存在内存。无人接续时请求变为 `cancelled`，未取走的回复被清除，后续引用无效。若总有效期更短，请求先变为 `expired`。
- **接管**。Ctrl+C 或 SIGTERM 会尝试立即取消对应请求。用 `mazai cancel req_...` 只取消指定等待或未交付的回复。无编号的 `mazai cancel` 仅适用于稳定会话的单个等待或审批。无稳定 ID 或存在多个等待时返回 `REQUEST_ID_REQUIRED`。未获得编号时可中断原 CLI。已交付的内容无法追回。
- **失败**。`ASK_DENIED`、`ASK_TIMEOUT` 或 `ASK_PROMPT_UNAVAILABLE` 表示未获批准，`SUBSCRIPTION_FAILED` 表示订阅未就绪。`SESSION_NOT_ALLOWED` 表示等待所需的授权已失效。`SEARCH_FAILED` 检查用户登录和权限。`SEND_UNCONFIRMED` 表示投递结果无法确认，先人工核实。每次发送带独立幂等键，重新运行命令属于新发送，不自动重试。
- **重启**。本人身份绑定保留，会话授权、回复、等待编号和去重记录只在内存中。服务退出后一律失效，旧编号无法恢复。重启后若仍需交互，请在下一次本地任务开始时重新授权，之前的消息不会被重放，离线期间不保证接收。只有新的 ask 才能建立新的引用对应关系。

## Agent 与本地接管

使用马仔 Skill 时，`ask` 和 `wait` 得到有效回复后，Agent 会在发起请求的会话里先展示「飞书回复」和引用原文，再处理后续任务。文件提问也适用。该引用由 Agent 作为助手消息发出。若宿主只支持最终答复，引用会放在答复开头。CLI 本身不向宿主插入用户消息，也不把引用回发飞书。

把 [skills/mazai](../skills/mazai/SKILL.md) 放到宿主支持的 Skill 目录，并确保服务端能找到受信任的 lark-cli，Agent 能找到 mazai。Codex 可在目标目录尚不存在时执行以下命令，再重新加载 Skill。

```sh
mkdir -p ~/.agents/skills
test ! -e ~/.agents/skills/mazai && cp -R skills/mazai ~/.agents/skills/
```

安装 Skill 后，说“做完让马仔告诉我”即可。Agent 立即调用 `auth`，完成时调用 `ask`。授权有效时等待一次引用回复。请在飞书中对原消息选择“回复”，发送文本。需要持续多轮时请明确说明。“只通知我，不用等”和“把 PR 审查结果发给张三”都会单向发送。此规则只影响 Skill 如何选择命令，直接运行 `mazai send --to me` 仍然只发送一次。

默认无需 Hook。服务通过本机套接字感知 CLI 退出。Skill 收到本地新指令后先取消原等待，再处理新指令。如果宿主保留 CLI 子进程，并且暂时不把新输入交给 Agent，服务无法仅凭连接判断你已接管。此时可在同一会话手动执行 `mazai cancel req_...`，或按需配置 Hook。

### 可选的 Codex Hook

可选的 [Codex Hook 示例](../examples/hooks.example.json) 在 UserPromptSubmit 和 Interrupt 时调用 `mazai cancel --hook`。参照 [Codex Hooks 文档](https://developers.openai.com/codex/hooks/) 将相应条目合并到本机 hooks.json，建议将命令改成可信绝对路径。不要覆盖已有 Hook。默认不自动安装。新增或修改后，在 Codex CLI 运行 `/hooks`，检查并信任这两个 Hook，未信任时 Codex 会跳过它们。Hook 只提取事件类型和 session_id，不向服务传输本地提示词。Hook 仅针对对应 Codex 会话，多个并行请求时不会批量取消。若宿主不支持、阻塞期间不触发 Hook 或 ID 不一致，请在本机用相同会话名手动 cancel。已验证模拟 Hook 输入，尚未对真实 Agent 注入 Hook 测试。
