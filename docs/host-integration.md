# 马仔多宿主接入设计

**状态**　v1.1.0 已实现 Codex 和 DeepSeek Harness（DSH）双向接续。DSH 以 Desktop 0.3.0-rc.5 的原生会话引擎进行隔离验证。

## 1. 用户如何使用

在任一宿主说“评审代码，完成后用马仔通知我”。中途在本机回答确认问题，完成后在飞书收到完整结果。引用最新通知回复“修复第一条”，任务在原会话中继续。引用回复“结束”可撤销授权。

沿用共享 Skill、现有命令和飞书绑定。日常无需选择宿主、填写会话 ID、端口或 Token。保留本机首次授权及宿主原有工具审批。安装 DSH 支持时需向桌面端登记插件，详见第 5 节。

## 2. 服务与进程

保留一个马仔后台服务。两端共用宿主适配接口，Codex 按需调用官方 App Server，DSH 在桌面端内加载原生插件。

```mermaid
flowchart LR
  S["共享 Skill"] --> C["mazai CLI"]
  C -->|本机请求| H["马仔后台服务"]
  H <-->|通知与引用回复| F["飞书"]
  H <--> A["Codex 适配器"]
  H <--> B["DeepSeek 适配器"]
  A <-->|stdio| P["Codex App Server 子进程"]
  P <--> T["Codex 原会话"]
  B <-->|Unix socket| D["DSH 宿主内插件"]
  D <--> U["DeepSeek 原会话"]
```

| 组件 | 生命周期 | 职责 |
| --- | --- | --- |
| Skill 与 CLI | 按用户请求调用，命令返回即退出 | 选择通知或发送，识别宿主和原会话 |
| `mazai _service` | 首次需要时启动，同一本机用户共享 | 管理授权、连接、回执、飞书监听、去重、Markdown 和附件 |
| `codex app-server` | Codex 适配器打开会话时启动，关闭时回收 | 读取轮次、查询队列、提交和撤回。仅使用 DSH 时不启动 |
| DSH 插件 | 随 DeepSeek Desktop 加载和卸载 | 观察指定的活动会话，提交及撤回输入。无独立常驻进程，不持有飞书凭据 |

### 是否移除 Codex App Server

本期保留[现有实现](../internal/agent/codex/codex.go)。插件可以封装 Skill，但单靠封装不能补齐队列操作。普通插件 Hook 首次运行以及定义变化后需要信任审核。`Stop` 能提供最近的助手消息，`codex queue` 能提交文本，本机 CLI 0.180.0 未提供等价的逐项查询和撤回命令。[Codex Hooks](https://learn.chatgpt.com/docs/hooks) · [CLI 命令](https://learn.chatgpt.com/docs/developer-commands?surface=cli)

如需减少子进程，优先验证能否复用宿主已有的本地 [App Server](https://learn.chatgpt.com/docs/app-server) 连接。必须能核实连接归属及原线程，退出时只释放马仔自己的连接。彻底移除依赖则要先验证完成判定、回复领取关联和精确撤回均可等价实现，且不增加审批。两项优化均不阻塞 DSH 接入。

## 3. 宿主适配契约

沿用 [agent.Adapter 和 agent.Session](../internal/agent/agent.go)。每次只打开明确指定的原会话，禁止按最近活跃时间猜测、创建替代会话或恢复已关闭的会话。

| 操作 | Codex | DeepSeek Harness |
| --- | --- | --- |
| Open | `CODEX_THREAD_ID`，复核线程与工作目录 | `DSH_SESSION_ID`，用 `ctx.agents.get(id)` 核对活动实例和当前目录 |
| Read | 读取最新两轮及待处理队列 | 以已提交事件和收件箱构造快照，返回当前轮、上轮 ID、有效输入、状态、最终回答和队列 |
| Submit | `thread/queue/add`，核对客户端 ID 和回执 | 生成唯一消息 ID，关联马仔客户端 ID，调用 `agent.followup()` 排入下一轮 |
| Withdraw | 查询队列并按 ID 删除匹配项 | 核对归属、消息 ID 和正文后，对仍在队列中的输入调用 `agent.inbox.remove()` |
| Close | 关闭 stdio 并回收对应子进程 | 释放该连接的观察和关联记录，保留用户原会话 |

DSH 插件使用[宿主会话标识](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/shell/shell-env/README.md)和[原生事件及输入接口](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/cookbook/extension-cookbook.md)。不直接写会话文件，不提取桌面端私有凭据。

- 通过用户私有目录中的 Unix socket 连接。限制目录及套接字权限，校验文件归属、一次性会话凭证、协议版本和宿主实例。沿用[本机信任边界](../SECURITY.md)，路径和会话 ID 无法单独认证同一用户下的进程。
- 打开后绑定活动会话对象和连接标识。提交前再次检查目标、轮次和队列。宿主重载、实例替换、目录变化或通信中断时终止旧连接，拒绝旧回执。
- 从当前轮次建立观察基线，按事件序号增量读取已提交事件。插件更新快照，Hub 复用现有读取逻辑。缺口无法核实时停止转发。仅返回关联所需字段，不返回整段会话、推理或工具日志。
- CLI 使用真实宿主名称 `codex` 或 `deepseek`。缺少稳定标识、插件未加载或版本不兼容时，明确报告无法接续。保留用户明确要求的单向发送，不自动降级。`mazai agents` 应分别反映适配支持和宿主就绪状态，不能仅凭 PATH 判定 DSH 是否可用。

## 4. 两端共用的任务规则

1. **明确请求才连接**。完成通知使用 `connect`。按账号、渠道、宿主、会话和目录核对授权。首次批准默认有效 24 小时，复用不续期。仅有授权不会自动转发新本地任务。
2. **中途确认不结束任务**。Codex 沿用同轮问题匹配。DSH 默认阻塞提问等待工具结果，延迟答复只有能关联原问题和当前任务时才保留连接。普通追加输入按本地接管处理。追加时再次明确要求通知，按更新后的输入重新连接。[DSH 问答机制](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/interaction/user-questions/README.md)
3. **只发最终结果**。DSH 需要关联轮次的 `turn/end` 成功结束且有对应最终正文。进度、提问、失败和取消均不触发成功通知。发送前复核身份、任务输入、队列和结果。若前一条通知还在发送，新的连接请求等待回执后再核对目标任务。投递不明时不补发。
4. **发送已有内容**。`send --to me` 只发送指定原文或文件并绑定回执，本轮本地确认不再转发。明确单向发送、同事和群聊无需宿主连接。沿用飞书 Markdown 渲染及超过 16 KiB 自动转附件的规则。
5. **严守回复归属**。仅本人单聊引用最新已确认通知才能继续。新通知发送期间旧引用只接受结束指令。重复事件不重复提交。队列接收与任务领取分别核对，只有紧邻下一轮的唯一输入匹配本次提交，才转发结果。按消息标识关联，兼容领取早于提交回执的情况。
6. **结束与撤回**。本地接管或默认空闲 30 分钟后停止转发，保留未到期授权。`结束`、`/stop`、主动断开、到期或服务重启使对应授权失效。只尽力撤回尚未领取的匹配输入，正在执行的任务由原宿主控制。

## 5. 分发、升级与回退

`mazai init` 只初始化核心环境。执行 `mazai agents init dsh` 或同时选择两个宿主才会安装 DSH 插件。两个架构的发行包使用同一份 `plugins/mazai-<版本>.tgz`。安装脚本将压缩包复制到 DSH desktop 目录，通过 `mazai@file:mazai-<版本>.tgz` 登记。依赖清单和锁文件只需记录相对路径。请保留 desktop 目录中的压缩包，供 DSH 重装依赖时使用。安装 DSH 支持时，使用桌面端自带的插件管理工具，检查桌面环境是否已初始化、版本是否兼容，再登记本地包。保留用户已有飞书绑定和其他插件。只使用 Codex 的用户无需安装 DSH 组件。

无需新增马仔配置项或手工编辑文件。DSH 会保存插件依赖和启用清单，首次安装或升级可能需要退出并重启桌面端。若要求宿主文件完全不变，则不能持久安装原生插件。回退时先停止相关连接，再通过官方工具卸载本插件或恢复兼容版本。[插件打包](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/user/develop/basic/publish.md) · [桌面端 CLI](https://github.com/deepseek-ai/deepseek-harness/blob/master/apps/cli/README.md)

## 6. 验证与发布条件

隔离集成测试使用原生引擎、临时 desktop 环境、正式插件及 Hub，模型、飞书与确认回答使用模拟数据。用两个活动会话验证原文发送、阻塞提问、完成通知、两次引用接续、重复及旧引用过滤、本地接管、授权复用和停止。精确撤回与延迟答复另有单元测试。以下是包含真实飞书在内的验收清单。

| 验收项 | 通过标准 |
| --- | --- |
| 原会话和真实飞书 | 在两端各完成一次中途确认、一次最终通知和两次引用接续。动态识别原会话并保留上下文，Markdown、文件和图片均可引用 |
| 并发与中断 | 同时运行两个宿主及多个会话，覆盖同轮追加、发送中重连、延迟答复、队列编辑、撤销及宿主退出。无串会话、重复提交或误发 |
| 安装及升级 | 验证首次安装、升级、回退、缺少宿主和版本不兼容。无新增马仔配置，原绑定保留，旧引用不能恢复连接 |
| Codex 回归 | 保留现有队列、撤回和审批行为。关闭连接后回收相应子进程，单独使用 DSH 不启动 Codex |
