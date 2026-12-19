# OH2P 基础版：上游问题与本地处理清单

核对日期：2026-12-18，更新：2026-12-19。范围：[原版开放问题](https://github.com/idootop/open-xiaoai/issues)、[Go 分支开放问题](https://github.com/cxjava/open-xiaoai/issues)、部分已关闭问题，及定制客户端和 Chat（基于 `52a2ac04`）。

## 0.1.1 已修复：哪吒实机＋模拟音箱

1. **停止和播放反序**。0.1 上普通前缀命令复现 `FAIL ordinary reply before stop`。定制离线分支改为等待停止成功，播报异步等待回执以允许后续打断。按事件 ID 拒绝迟到的旧指令。两轮验证了停止回执延迟 350 ms 时不会提前发声、停止失败后不会继续播报、快速追问仅接收最新答案。实际播放器能否停止仍待 OH2P 验证。
2. **识别日志半行丢失**。0.1 在一个汉字的 UTF-8 字节中间切开 JSON，分两次相隔 350 ms 写入，复现 `FAIL split line lost`。定制端 `tail.go` 遇到临时 EOF 只缓存，到换行才解析；超过 64 KiB 的单行丢弃至下一换行。轮转和检测到的截断清除残片。两轮验证完整句只触发一次，轮转后首条指令可用。

## 0.2 开发版：2026-12-19 哪吒实测

使用 [稳定性脚本](RELIABILITY.md) 在 D1-H 回环连接上复测，`BOARD_PASS`、`RELIABILITY_PASS`。受控模拟播放脚本可以被打断，非零退出被识别；预填 256 KiB 日志后轮转，重复启动被拒绝。暂停服务端 28 秒触发心跳断线和重连；分别强杀两端子进程，守护重新拉起，三次恢复后的首句均成功。

初始 Chat / 模拟客户端 RSS 为 12720 / 7292 KiB，重启后为 12804 / 7300 KiB，各有 7 个文件描述符。两次是不同 PID，不用于判断长期泄漏。启动脚本在板端通过 `sh -n`，校验工具支持 `sha256sum -c`。待验收：长时间待机、真实 Wi-Fi 断网、OH2P 声音及打断、TF 自启动和断电恢复、168 小时运行。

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
| [Go #13 进程管理](https://github.com/cxjava/open-xiaoai/issues/13) | 定制守护已验证单实例和异常退出恢复。正式部署前验证版本回退，独立完成 168 小时验收。 |

原版另有交流群和其他机型的开发咨询，不列入修复范围。若用户报告来自其他分支、已关闭条目或特定固件，需另按链接核对。
