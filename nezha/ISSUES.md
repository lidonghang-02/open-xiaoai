# OH2P 基础版：上游问题与本地处理清单

核对日期：2026-12-18。范围：[原版开放问题](https://github.com/idootop/open-xiaoai/issues)、[Go 分支开放问题](https://github.com/cxjava/open-xiaoai/issues)、部分已关闭问题，及本地 0.1（基于 `52a2ac04`，精简客户端和定制 Chat）。这里是评估记录，不是修复或真机验收记录。

## 先在板端复现

1. **停止和播放的先后顺序**。`apps/chat/engine.go` 的 `OnMessage` 对非固定匹配的前缀请求异步 `stop_tts`，同时启动回答；`build.cjs` 的离线兜底又立即播报。两者可能反序，导致新回答刚开始就被停止。现有 `-check` 只测试两条精确匹配的固定回复。补测普通前缀、快速追问、回答刚开始就喊停；人为延迟停止回执，核对新答不被旧停止取消、旧答不复播。若复现，先串行停止再提交新播报，并丢弃已取消的旧请求。
2. **识别日志半行丢失**。`client.go` 复用 `apps/client/services/monitor/file.go`。`ReadBytes` 在遇到 EOF 时也会提交未完成行并推进偏移，`parse` 会忽略无效 JSON。用同一条 JSON 分两次写入，间隔超过 100 ms，核对只触发一次；补测截断、轮转。若复现，保留未完成行，限制缓冲大小，文件切换时清空残片。

## 上游报告怎么处理

| 来源 | 范围与决策 |
|---|---|
| [原版 #101 收到文本却不播放](https://github.com/idootop/open-xiaoai/issues/101) | 报告针对 MiGPT 示例。当前客户端将文字作为独立参数交给固件脚本，且检查退出码；不能证明真实出声。OH2P 测中文、引号、换行、音乐中插播、实际停止及恢复。 |
| [原版 #94 闲置后不响应](https://github.com/idootop/open-xiaoai/issues/94) | 原帖使用小智示例，作者提到旧 `arecord` 管道为可能原因。本版监听文字日志，不用该录音路径。已有心跳和重连；仍要测待机 30/60 分钟、Wi-Fi 中断重连、服务端重启后首句。两次独立连接不等于自动恢复。 |
| [原版 #93 唤醒慢](https://github.com/idootop/open-xiaoai/issues/93) | LX06 小智自定义唤醒。留到 OH2P 双唤醒阶段再测。 |
| [Go #14 固件 1.62.2](https://github.com/cxjava/open-xiaoai/issues/14) | 维护者答复未测试。按到货固件查同版支持与恢复资料，不能推断一定兼容或不兼容。 |
| [Go #10 多设备互踢](https://github.com/cxjava/open-xiaoai/issues/10) | 维护者只处理第一部分。当前单连接，验收期间不并行连接第二客户端；多音箱前再隔离连接和会话。 |
| [Go #9 工具调用](https://github.com/cxjava/open-xiaoai/issues/9) · [#11 指示灯](https://github.com/cxjava/open-xiaoai/issues/11) | 功能建议。后续让 PicoClaw 管理工具；灯效暂缓。 |
| [Go #15](https://github.com/cxjava/open-xiaoai/issues/15) · [原版 #6](https://github.com/idootop/open-xiaoai/issues/6) | USB 识别或安装环节，不是 Chat 运行缺陷。优先检查数据线、端口、电源与设备识别。 |
| [Go #13 进程管理](https://github.com/cxjava/open-xiaoai/issues/13) | 本版未使用上游启动脚本。正式部署前补单实例、异常退出恢复和版本回退，独立完成 168 小时验收。 |

原版另有交流群和其他机型的开发咨询，不列入修复范围。若用户报告来自其他分支、已关闭条目或特定固件，需另按链接核对。
