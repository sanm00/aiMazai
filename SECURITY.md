# 安全说明 · Security

## 私下报告

涉及越权发送、错误交付、凭据暴露或绕过本机授权时，请勿在公开 Issue 或 PR 中粘贴复现细节。优先使用仓库托管平台提供的私密安全报告功能。若该入口尚未启用，可公开请求维护者提供私密联系方式，不要附带漏洞细节。

请通过私密渠道提供版本、影响范围和使用合成数据的最小复现步骤。不要附带真实凭据、完整登录状态、飞书消息、联系人、绑定文件或客户代码。

## 授权边界

- 本机同一用户、马仔进程及 PATH 上的程序属于信任范围。保管好 `~/.mazai` 和本机账号。Unix socket、线程 ID 和 `--agent` 不能认证同一用户下的进程。核对本机弹窗中的会话和目录。不要对不明请求授权。
- 只让本人通过机器人单聊引用最新结果。外部消息不能指定线程、创建会话或自行续期。本地接管或空闲超时后，保留同一账号、Agent、会话和目录的授权至首次批准的期限。旧引用和队列不复用。能以同一本机用户身份调用 CLI 的程序可利用有效授权再次发起通知或可回复发送，不再弹窗。使用 `mazai disconnect` 撤销。重启清除授权和待发送回复，不恢复远控。
- `connect` 会外发当前任务的最终回答，默认的 `send --to me` 只发送指定正文或文件。两者都会自动外发后续匹配轮次的最终回答，包括其中的源码和路径。信息可能进入飞书和云端模型。马仔不自动识别回答内的所有秘密。敏感任务请勿连接。服务不主动外发内部推理、工具日志或整段历史。
- Codex 和 DSH 插件在本机检查用户输入，提前请求授权时只向马仔服务传递标识、目录及摘要。确认结果保留在内存中。只有 `connect` 核对会话和输入后才可开始转发。Codex 的 Hook 信任仍由用户在宿主中审核。
- DSH 插件运行在本机桌面端内。插件与服务检查私有目录、套接字类型、文件归属和访问权限，打开会话时核销绑定会话 ID 的一次性凭证。凭证仅保存在内存中。此机制依赖同一系统用户的进程可信。插件只跟踪指定的本机活动会话，重载后需要重新授权。
- 飞书凭据留在 lark-cli。只向 Codex 子进程转交必要环境变量。马仔不隔离同一用户可访问的钥匙串、文件或其他 CLI。单向发送独立于远控授权，同一用户下能执行命令的程序也能发送。对高敏感环境请使用隔离系统账号和受限工具。
- 远程输入会以原会话的模型、沙箱和审批设置执行。马仔无法逐项拦截工具，也不代批。仅在限制写入、网络及高风险工具，且敏感动作需要本地审批的会话中使用。Skill 只负责引导调用。
- 检测到本地追加指令后停止接续（同轮 Codex 或 DSH 问题卡片的匹配答复除外），但轮询、投递和宿主执行没有原子锁。断开、休眠、网络异常或进程崩溃不能保证已提交的消息被撤回。必要时在原宿主检查队列和正在执行的任务。
- 事件标识在当前连接内去重。投递未知时不会自动重试。日志只记录固定状态、脱敏引用和有限的渠道诊断，分享前仍需检查。

## Security reporting

Report sensitive issues privately. Include versions and synthetic reproduction steps. Do not share credentials, real conversations or private identifiers. A connection can forward full final answers to Feishu and submit replies to your existing agent with its original permissions. Require local approval for risky actions. Disconnecting cannot guarantee cancellation of queued or running work.
