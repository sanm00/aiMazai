# 变更记录

## 未发布

## v1.3.0 (2026-12-30)

### 原生插件提前请求授权

- 修复 DSH 追加时间、运行环境和技能目录等上下文时，同一条接管指令可能触发两次本机授权的问题。
- 两端插件和共享 Skill 安装后统一显示 Mazai，使用相同图标、功能说明和发行版本号。

- 在 Codex 或 DSH 中明确要求「由马仔接管」或「完成后用马仔通知我」时，插件在输入提交阶段请求原有的本机会话授权。Skill 继续执行 `mazai connect`，核对通过后才开始转发。已有授权的范围、有效期和引用回复方式保持不变。
- `mazai agents init codex dsh` 按宿主登记 `~/.mazai/plugins/` 下的本地插件，也可单选。Codex 首次安装后若显示 `review_required`，请在 `/hooks` 或设置 → Hooks 中审核马仔。DSH 仍随包提供 .tgz，安装时解压并登记目录。
- 升级前结束转发任务并运行 `mazai stop`，退出 DSH，更新 CLI 并重新初始化所选宿主，再打开宿主。沿用现有飞书绑定，无需新增配置。

## v1.2.0 (2026-12-30)

### 飞书群聊原生 @ 成员

- 在 Codex 或 DSH 中说「用马仔发到研发群，@ 张三和李四，请他们确认构建结果」，也可以直接运行 `mazai send --group 研发群 --at 张三 --at 李四 "请确认构建结果"`。
- 在目标内部群中按完整姓名或当前应用的 `open_id` 匹配成员。多次指定同一人只提醒一次。遇到重名、成员不存在或名单不完整时，整条消息停止发送。
- 提醒与正文在同一条消息中，保留 Markdown 格式。`--at` 支持不超过 16 KiB 的文本或 Markdown，不支持附件或 @所有人。使用前需具备飞书群成员读取权限，无需新增马仔配置。

### 从 v1.1.0 升级

先结束转发任务并运行 `mazai stop`。解压对应芯片的安装包，双击「安装马仔.command」并选择要更新的宿主。使用 DSH 时，安装前退出桌面端，安装后重新打开。重启会清除会话授权，保留飞书绑定。旧服务会拒绝带 `--at` 的请求，避免只发正文。

## v1.1.0 (2026-12-29)

### 双宿主和按需安装

- 新增 DeepSeek Harness Desktop 原生桥接插件，复用 Codex 的通知、本人引用接续、原文发送、Markdown 和附件流程。支持中途确认、本地接管和待领取回复撤回。
- 同一份 Skill、飞书绑定和本机服务支持两个宿主。CLI 自动识别当前会话，`mazai agents` 可检查 DSH 桥接状态。
- DSH 插件以本地 `.tgz` 随发行包提供。`mazai init` 仅检查并安装核心依赖。通过安装菜单或 `mazai agents init codex`、`mazai agents init dsh`、`mazai agents init codex dsh` 按需安装组件。运行 `mazai channels init feishu` 按需安装飞书 CLI、登录、绑定并预检。

- 修复 DSH 重复连接导致引用回复 `/stop` 失效的问题。插件文件缺失时，重新运行 `mazai agents init dsh` 可修复安装。
- 修复 DSH 先启动后台服务时，因两个宿主的 PATH 不同而找不到 Codex CLI 的问题。

### 通知和授权

- 修复同轮追加指令后明确要求通知、上一条通知尚未收到回执时请求下一次通知可能漏发的问题。
- 修复撤销单个会话时可能导致服务退出、快速连续任务漏发通知、发送前校验期间本地接管导致重复审批的问题。
- 同一会话和工作目录默认授权 24 小时。本地接管或空闲超时后停止转发，保留授权。新的明确请求复用原期限，`disconnect` 可主动撤销。
- 飞书对含常见 Markdown 标记的正文使用 `post` 消息和 `md` 标签。保留纯文本、超长附件和引用最新消息回复的行为。
- 修复 Codex 中途提问或进度消息导致连接被拒的问题。回答同轮确认卡片后保留连接，只发送任务完成时的最终答复。

### 从 v1.0.0 升级

先结束转发任务并运行 `mazai stop`，再解压对应芯片的发行包，双击「安装马仔.command」并选择宿主。安装 DSH 插件前请先退出桌面端，安装后重新打开。重启服务会清除会话授权，保留飞书绑定。

首次绑定飞书或更换账号请使用 `mazai channels init feishu`，原有的 `mazai channels add feishu` 命令已移除。已有有效绑定可直接复用。

## v1.0.0 (2026-12-25)

### 破坏性变更

- 新增 `connect`、`disconnect` 和 `agents`。Codex 本地授权后由服务发送当前轮次最终回答，接收本人引用回复，向原线程排队并关联后续结果。支持多会话、期限、本地接管和尽力撤回。
- 移除 `ask`、`wait`、`cancel`、`auth`、`authorize`、`revoke`、`session`、临时对话、等待参数、卡片回调及 Hook 接续。本地协议升至 6，替换 CLI 前先用当前版本停止服务。
- 绑定只从 `config.json` 的 `channels` 读取，取消旧绑定文件的自动迁移和归档。移除配置项 `timeout`，含未知字段的配置会被拒绝。
- 新增 `idle_timeout`，每次通知发送成功后默认等待回复 30 分钟。排队和执行期间不计空闲时间，也不延长授权。
- `send --to me` 默认经本机授权后发送原文并接收引用回复，当前轮不重复通知。明确单向时使用 `--one-way`。同事和群聊仅支持单向发送。
- 保留其他 Agent 的单向发送。新增 `send --group`，向内部群发送文字、图片和附件。身份验证、文件限制和联系人消歧统一在 IM 侧处理。
- Skill 仅负责选择命令，已连接的最终回答由后台发送一次。未接入原生适配器的 Agent 不提供远程接续。

### 安装与升级

- Apple Silicon 选择 `darwin-arm64`，Intel 选择 `darwin-amd64`。用 `mazai-v1.0.0-SHA256SUMS` 核对下载文件。安装包未使用 Apple Developer ID 签名，未提交 Apple 公证。
- 用旧版 `mazai stop` 停止服务，再替换 CLI 和随包的 Skill。保留 `channels` 中的绑定，删除旧配置项 `timeout`，运行 `mazai doctor` 检查。重新加载 Skill 后，在原会话中重新授权。
- 远程接续依赖 Codex CLI 的实验性队列接口。请保持 Mac 唤醒及原宿主运行，仅对可信任务授权。

## v0.3.0 (2026-12-24)

### 飞书消息与文件

- 飞书 `send --file` 和 `ask --file` 自动识别常见图片并在聊天中直接展示。图片消息确认后增加 `image_sent: true`，保留 `file_sent: true`。其他文件继续作为附件发送。
- 飞书向同事发送消息和文件时自动使用本人身份，给自己发送及接收引用回复仍使用机器人身份。请同步更新后台服务，并检查用户发送权限。`doctor` 新增 `send_user` 预检。
- 飞书查人、上传和发送失败时，服务日志增加失败阶段、回执异常原因及可用的 API 错误码、脱敏描述与追踪 ID。命令返回格式和重试行为保持不变。
- 新增 `send --file` 和 `ask --file`，超过 16 KiB 的正文自动按原文发送 Markdown 附件。飞书附件上限为 30 MB。授权有效时引用文件后的文字提示即可接续。
- `channels --json` 增加文件能力和大小上限。文件投递确认后返回 `file_sent: true`，提示发送失败时不要重复发文件。请同步更新客户端、服务和 Skill。

### 会话授权与渠道管理

- `mazai init` 将本机绑定和偏好保存至 `~/.mazai/config.json`，兼容旧飞书绑定。用 `mazai config` 查看脱敏配置。
- `mazai channels add|remove|set-default` 管理本地渠道，当前支持飞书。新增 `auth` 和 `demo`，保留 `authorize` 和离线 `serve`。
- 终端默认显示中文结果，Agent 可显式使用 `--json`。增加状态统计、`revoke --ref` 和 `logs --agent`。请将仅用于会话的 `--session` 从 send 和 stop 调用中移除。
- 会话授权和一次性授权默认 24 小时有效，支持配置 `authorization_ttl`。普通调用不续期。用 `mazai auth --renew` 在本机确认续期，或用 `mazai revoke --all` 撤销全部授权并停止等待。
- `ask` 标明实际回复截止时间。授权过期后只通知本人。等待途中授权到期会返回 `AUTH_EXPIRED`，清除未交付的回复。
- `mazai sessions` 列出有效授权和到期时间，`mazai channels` 列出已实现的 IM、绑定状态、监听状态和能力。两者支持 `--json`，均不会启动服务。
- 配套 Skill 在处理 `ask` 回复前先在原会话展示飞书回复原文。

### 升级说明

- 从 v0.2.0 升级时，等现有任务结束再运行 `mazai stop`，替换 CLI 和 Skill，已有账号绑定可复用。
- 下载适合本机的 Apple Silicon 或 Intel 压缩包，使用 `mazai-v0.3.0-SHA256SUMS` 校验。安装包未使用 Apple Developer ID 签名，未提交 Apple 公证。

## v0.2.0 (2026-12-24)

### 提前授权

- 对 Agent 说“做完让马仔告诉我”，Skill 会在任务开始时调用 `mazai authorize`。授权本身不发送消息。稳定会话可复用授权，没有稳定会话 ID 时使用 24 小时内有效的一次性编号。
- 任务完成时 `ask` 不再弹窗。授权有效时，在飞书引用原消息回复即可继续。授权缺失、撤销或服务重启后，马仔仅向本人发送一条标明无法回复的通知，返回 `notification_only: true`。
- 单向通知和向同事分享结果仍用 `send`，无需会话授权。

### 从 v0.1.0 升级

- 下载与 Mac 匹配的 `darwin-arm64`（Apple Silicon）或 `darwin-amd64`（Intel）压缩包，使用 `mazai-v0.2.0-SHA256SUMS` 核对 SHA-256。安装包未使用 Apple Developer ID 签名，也未提交 Apple 公证。
- 让正在等待的请求结束，执行 `mazai stop`。替换 CLI，更新并重新加载随包提供的 Skill。用 `mazai --version` 确认版本。原有账号绑定保留，交互授权需重新确认。

## v0.1.0 (2026-12-23)

首个公开版本。Mazai 让运行在 Mac 上的 Agent 把结果发到飞书，并在原会话接收你对该消息的引用回复。

### 下载与使用

- Apple Silicon 选择 `mazai-v0.1.0-darwin-arm64.tar.gz`，Intel 选择 `mazai-v0.1.0-darwin-amd64.tar.gz`。下载对应压缩包和 `mazai-v0.1.0-SHA256SUMS`，核对 SHA-256 后解压。
- 用 `./mazai --version` 查看版本。运行 `./mazai serve` 可离线演示。接入飞书需要已登录的 lark-cli，首次在本机终端运行 `./mazai init` 确认账号。
- 两种安装包均包含文档、Agent Skill、配置与 Hook 示例。二进制未使用 Apple Developer ID 签名，未提交 Apple 公证。

### 功能

- `send` 可通知本人，也可按姓名或企业邮箱向同事分享结果。重名时返回候选项，等待用户确认。
- `ask` 仅发给绑定的本人。引用原消息回复后，等待中的 Agent 可继续处理。Skill 发给本人时默认用 `ask`，明确不用等待时使用 `send`。
- 后台服务按需启动。稳定会话首次提问在 Mac 上确认，无稳定 ID 时逐次确认。多个 Agent 和多个请求可并行等待，按编号接续或取消。
- CLI 断线后保留 30 秒接续时间，超时清除未交付的回复。支持本地接管及可选 Codex Hook。
- `mazai logs -f` 实时查看服务日志，记录 Agent 标签和事件状态，省略正文、收件人、完整请求编号与凭据。

### 兼容性与使用边界

- 从开发版升级时，先结束需要保留的等待，再停止旧服务。可复用已有账号绑定。旧配置请移除 `feishu` 字段，无需设置 `MAZAI_SESSION`。
- 飞书仅支持企业内单聊文本。服务不创建或唤醒 Agent 会话，Agent 需保持运行。只在可信的 macOS 用户环境下使用，保留宿主对高风险操作的审批。
