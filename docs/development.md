# 开发与打包

[首页](../README.md) · [贡献指南](../CONTRIBUTING.md)

## 代码结构

| 路径 | 职责 |
| --- | --- |
| `main.go` | 根命令入口、信号与进程退出码 |
| `internal/cli/` | 参数、初始化、终端授权、本地客户端与服务 |
| `internal/bridge/` | 消息接口、会话授权、请求状态、去重和离线渠道 |
| `internal/feishu/` | lark-cli 调用、身份识别、查人及事件解析 |
| `skills/mazai/` | 可选的 Agent 使用说明与展示信息 |
| `examples/` | 无凭据的配置和 Hook 示例 |
| `tests/` | 模拟 CLI 的多进程测试 |

单个服务进程处理一个渠道账号。客户端通过 Unix 套接字请求服务，Agent 无需读取渠道配置。服务先等待订阅就绪，再对外提供本地命令。演示模式直接从本机终端接收模拟事件。

## 一次 ask 的生命周期

1. 校验本地会话并取消同一会话旧请求，生成随机请求编号，将新请求登记为 waiting。
2. 渠道发送问题并返回消息与单聊标识。回执登记完成前，收到的事件暂缓关联，避免丢掉快速回复。
3. 核对所有者、会话和父消息，按消息 ID 去重。匹配的第一条回复进入 replied，并唤醒等待者。
4. 交付前重新检查账号和状态，允许本地取消。仅一个等待者取走正文，状态随即变成 consumed。

本次命令超时仍可继续 wait。请求过期、取消或被新 ask 替代后，迟到的回复无效。重启清空所有等待和授权。服务不会自动重放请求。

## 新增 IM 渠道

先决定适配器能支持哪些动作，再按能力接入。

1. 在 `internal/<channel>/` 实现 bridge.Channel。将查人和重名处理放在适配器里。发送返回渠道回执，无法确认投递结果时不要自动重发。
2. 实现 `internal/cli/setup.go` 的 account 接口并接入 discover。绑定、诊断和身份变化处理属于渠道。返回给客户端的错误中不得包含原始凭据、通讯录或 CLI 日志。
3. 能稳定关联原消息、发件人和会话时再实现 bridge.Subscriber。订阅确认后调用 ready 一次，收到回复后交给 receive。订阅结束应返回可诊断的错误。只发送的渠道省略此接口，ask 会返回 ASK_UNSUPPORTED。
4. 补充不依赖真实账号的测试，覆盖身份变化、错误发件人、重复投递、撤销、超时和乱序回执。同步更新配置校验、文档与 Skill 中受影响的用法。

## 本地检查

在源码根目录运行。Go 运行时无第三方依赖。竞态检测需要 macOS C 工具链，端到端测试需要 Python 3、伪终端以及 Unix 套接字权限。

| 目标 | 用途 |
| --- | --- |
| `make build` | 在根目录生成 mazai |
| `make install` | 用 go install 安装到本机 Go 二进制目录 |
| `make fmt` | 用 gofmt 整理源码 |
| `make test` | 执行带有竞态检测的 Go 测试 |
| `make smoke` | 编译并跑临时 HOME 下的端到端测试 |
| `make check` | 格式检查、go vet、竞态检测和端到端测试 |
| `make dist` | 生成两种 macOS 架构的离线包和校验文件 |

托管在 GitHub 时，CI 通过 macOS runner 对 Go 1.23 和当前稳定版执行相同检查。无需飞书凭据。其他平台可直接调用 make check。

## 构建分发包

```sh
make check
make dist
(cd dist && shasum -a 256 -c mazai-dev-SHA256SUMS)
```

默认版本是 dev。制作候选版本时使用 `make dist VERSION=vX.Y.Z` 并替换成实际版本号，核对 `./mazai --version`、CHANGELOG 和对应校验文件。打包脚本只收录二进制、许可证、文档、Skill 和示例。arm64 面向 Apple Silicon，amd64 面向 Intel。跨架构编译不代表已在两种实体机器上运行验证。

此流程不会创建 Git 标签、上传制品、使用开发者证书签名或提交 Apple 公证。对外发布前由维护者检查打包内容、来源、签名与实际运行结果。
