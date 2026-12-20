# OH2P ＋ Open-XiaoAI 0.2.1 开发版

新增 [守护、故障注入、待机和启动说明](RELIABILITY.md)。固定应答仍沿用 0.1.1 的分轮协议。

2026-12-19。先验证“小米识别 → 哪吒响应 → 小米播报”，不依赖电脑、模型密钥或第三方语音平台。**当前是固定应答联调包，不是通用问答服务。** 在 OH2P 实机完成这条链路后再接 PicoClaw。

**升级：请同时替换 `chat-d1` 和 `oh2p-client`。** 0.1.1 的停止和播报 RPC 携带识别事件 ID，不能与 0.1 混用。原配对证书格式不变。仅在停止成功后才发送本轮回答，客户端丢弃过期指令。

```text
OH2P 原生唤醒和 ASR
    ↓ /tmp/mico_aivs_lab/instruction.log
oh2p-client：仅接收最终识别结果，忽略普通指令，过滤 1.5 秒内相邻重复文本
    ↕ 单设备 WSS，TCP 4399，TLS 1.3 双向证书
哪吒 chat-d1：Open-XiaoAI Chat 固定回答、停止命令
    ↓ speak_text / stop_tts
OH2P：/usr/sbin/tts_play.sh 接收单独文本参数，返回进程退出状态
```

## 版本与产物

使用 [cxjava/open-xiaoai 固定版本](https://github.com/cxjava/open-xiaoai/tree/52a2ac04b6490462d154294eff7e8796df07e8ca)。Chat 基于上游 Go 引擎，用构建覆盖文件替换入口、限制接口并增加离线响应。音箱端是复用上游 `monitor` 与 `connect` 的精简客户端。双方必须配套使用，不与上游原版 `run_shell` 客户端混装。未加入 XiaoAI-Plus、第二唤醒词、麦克风流或自定义音色。

| 文件 | 用途 |
|---|---|
| `dist/oh2p-client` | Linux ARMv7，拟用于 OH2P，尚未在音箱执行 |
| `dist/chat-d1` | Linux riscv64，哪吒服务端，含 D1 计时兼容修正 |
| `dist/test-client-d1` | 同客户端源码交叉编译，供板上模拟测试 |
| `dist/chat`、`dist/test-client` | 未修正计时指令的构建中间产物，不部署 |
| `build.cjs`、`server.go`、`client.go` | 构建入口、配对与服务端、精简客户端 |
| `tail.go`、`check.go` | 日志分行、轮转处理及板端回归用例 |
| `check-board.ps1`、`board.log` | 实机复测及本次结果 |

完整克隆 `nezha-dev` 分支（构建会对比固定版本的源码，不使用浅克隆或 ZIP）。需要 Git、Node.js、Go 1.27.5；板端复测另需 PowerShell 和 ADB。进入 `nezha/` 目录：

```powershell
node build.cjs
adb devices -l
./check-board.ps1 -Serial "替换为哪吒的设备序列号"
```

便携工具链可用 `node build.cjs <包含go子目录的工具目录>`，ADB 不在 PATH 时用 `-Adb <adb可执行文件路径>`。构建在电脑上完成，运行验证在哪吒 `/tmp` 的独立目录进行，脚本退出时清理。`clock.go` 针对该板上 Go `RDTIME` 非法指令，在 RISC-V 副本中将 `runtime.cputicks` 转至单调时钟函数，依赖 Go 内部 ABI，升级编译器须重新验证。

## 本轮验收

后续修复优先级见[上游 Issue 与本地处理清单](ISSUES.md)，含停止与播报时序、识别日志分段、长时间待机和固件兼容性。

2026-12-19 在哪吒上绑定 `127.0.0.1:4399`，拒绝异配证书，两轮配对回归通过。使用临时文件模拟识别事件、注入播放回执，不执行音箱脚本。覆盖中文跨轮询写入、普通命令及非最终结果过滤、相邻去重、延迟停止、显式停止、截断、超长行、轮转和快速追问。每轮预期 3 条 `TTS_OK`，以及各 1 条 `TTS_FAILED`（模拟退出码 1）、`STOP_FAILED`（停止失败后不再播报）、`TTS_SUPERSEDED`（已过期回答）。本版不开放上游管理 API；此结果不能视为修复了原版 HTTP 接口。

**尚未验收：** ARMv7 在具体固件上的可执行性、真实识别日志格式、原生抢答、实际声音、音量、进程打断后播放器是否立即停止及 Wi-Fi 到有线 LAN 的连通性。`TTS_OK` 仅代表脚本退出码 0。测试已退出，没有常驻进程或保留的配对私钥。

## 主线：Open-XiaoAI 原生识别与播报（2026-12-20）

目标设备 OH2P 当前版本为 1.62.41。采用 Open-XiaoAI 原生识别、播报和配对客户端。已取得并静态检查同版 OTA；尚未验证实体机恢复条件和客户端安装入口。以下为客户端适配，不是固件补丁。USB 音频工具仅保留历史测试记录，不参与部署。

### 同版固件核验与客户端适配

从[小米 CDN](https://cdn.cnbj1.fds.api.mi-img.com/xiaoqiang/rom/oh2p/mico_all_3c21565bd_1.62.41.bin) 取得 38,257,560 字节包，SHA-256 与[社区记录](https://github.com/rolazd/xiaoai-doubao/blob/main/setup/firmware.py) 相同。Open-XiaoAI `tools/client-patch/src/extract.py` 核对 CRC32 和文件名摘要后提取到独立工作目录 `stock/`。在该工作目录中保留原名 OTA、`stock/root.squashfs` 和 PyPI 的 `PySquashfsImage-0.9.0-py2.py3-none-any.whl`。构建客户端后从 `nezha/` 运行 `python -B check-stock.py <工作目录>`。只读检查不等于厂商签名验证或设备备份。固件与第三方依赖均不入库。

`STOCK_STATIC_PASS`：版本、ARM ELF 类型、ASR 关键词、TTS 依赖及脚本一致。`instruction.log` 等字符串不能证明运行时会输出日志。原厂 `tts_play.sh` 与仓库 `docs/shells/tts_play.sh` 统一 LF 后逐字节一致。脚本直接把参数插入 JSON，且 EXIT 清理会把播放器非零结果覆盖为 0。客户端只对已确认摘要做 JSON 转义和前导短横线编码，并要求脚本明确报告成功，缺失回执判为失败。

`check-board.ps1` 在哪吒运行上述脚本，用临时 `ubus` 和 `miplayer` 替身注入故障，未调用小米云端或实体播放器。复现退出码误报，验证失败识别、引号、反斜线、换行及 `--loop` 文本往返，随后两轮基础回归通过。实体 OH2P 上的原生识别、出声及打断仍须单独验收。

在具备本机管理权限、能运行 ARMv7 客户端的音箱上，先从受信任的本地工作目录运行 `./oh2p-client -native-check`，在 20 秒内说“小爱同学，问哪吒，连接测试”。只统计启动后的新日志，不连接服务端、不朗读、不输出原文。`final` 为最终识别数，`routed` 为命中前缀或停止词的数量。`tts_executable` 仅说明检测到可执行文件；实际朗读需另验。`lines=0` 时先确认日志路径、读取权限和是否产生了新事件。已有脱敏 JSON 行可在板端用 `./test-client-d1 -native-sample < sample.jsonl` 离线核对。

默认使用上游 `instruction.log` 和 `tts_play.sh`。若实测路径不同，可在客户端工作目录放置本地 `native.json`，例如：

```json
{"instruction_log":"/tmp/mico_aivs_lab/instruction.log","tts_helper":"/usr/sbin/tts_play.sh"}
```

仅接受 `/tmp/` 或 `/var/log/` 下的 `instruction.log`，播报脚本仅允许 `/usr/sbin/tts_play.sh` 或 `/usr/bin/tts_play.sh`。修改后重新启动客户端。识别事件支持直接 JSON 或一层 Open-XiaoAI `NewLine` 字符串封装；兼容事件名称大小写、`is_final` 与 `isFinal`。标志必须为布尔真，缺失或相互冲突时丢弃。这些变体已用构造样本测试，尚未确认 1.62.41 的实际格式。

哪吒板端 `check-board.ps1` 验证 6 条模拟日志（2 条最终识别、1 条命中）、只读观察、非法脚本拒绝及两轮带配对通信的回归，结果 `BOARD_PASS`。实机原生验证按下文“Open-XiaoAI 临时联调”继续。

## 备用：OH2P 1.62.41 原厂 USB 验证（2026-12-20）

新机配网后显示 1.62.41。Windows 枚举出 USB 音频输入和输出，哪吒内核启用 `CONFIG_SND_USB_AUDIO`，具备 `aplay`、`arecord`。板端合成 PCM、声卡筛选自检通过；针对该音箱的单播 MediaRenderer 查询未收到声明，不能据此排除所有投放协议。原生 Open-XiaoAI 客户端仍需验证同版本的识别日志与播放脚本，不能据此判定旧固件能通用。

保留音箱原装电源，将音箱 Type-C 数据线接哪吒 USB-A 主机口，保留开发板调试线。构建后运行 `./check-audio.ps1 -Serial <哪吒序列号>`，默认只读声卡能力；可加 `-Speaker <音箱IPv4>` 检查投放声明。`-Tone` 输出两个轻音，`-Meter` 仅在板端计算 6 秒音量，前 3 秒安静、后 3 秒说话，比较变化，不保存录音。单独使用 `-Duplex` 在 4 秒采集期间播放两声并核对 USB 流是否同时运行。工具仅选唯一匹配 `2717:d002` 的 USB 声卡，临时目录用后清理。

**D1-H 与实体 OH2P 联调结果**：原厂 1.62.41 下双向均为 48 kHz 双声道 S16_LE。`-Tone -Meter` 写入成功，ALSA `plughw` 输出 16 kHz 单声道采集数据，6 秒 RMS 为 −53.9、−51.6、−51.1、−30.6、−27.8、−38.2 dBFS。`-Duplex` 读满 40 帧（每帧 100 ms），11 次检查同时看到播放和采集处于 Running，采集峰值帧 RMS −49.0 dBFS，`DUPLEX_IO_PASS`。结束后两个流均回到 Stop。麦克风中没有检测到明显增强的 440/660 Hz 分量，不能据此判断外放是否出声或回声消除效果；实际听感、原生唤醒共存及中文识别另验。

USB 音频不提供小米的识别文字。公开 [OH2P MIoT v2](https://miot-spec.org/miot-spec-v2/instance?type=urn:miot-spec-v2:device:speaker:0000A015:xiaomi-oh2p:2) 定义了播放文本（服务 7、动作 3），文本内容属性没有读取或通知权限。需区分音频通路和原生识别事件。

## Open-XiaoAI 临时联调

1. 先核实国行 OH2P 型号、完整固件、原厂拾音与播报、同版恢复条件。以下操作以已取得相应设备管理权限为前提，不含刷机。不覆盖音箱现有启动文件。核对两端日期正确、音箱系统可执行 ARMv7 程序，且有 `instruction.log` 和可执行的 `tts_play.sh`。
2. 哪吒接路由器 LAN，OH2P 接同一局域网 Wi-Fi。通过 `ip addr show br-lan` 查看当前 IP，下文的 `192.168.1.6` 仅为示例。为哪吒保留 DHCP 地址或使用每次核实的地址。两端各新建只允许当前用户访问的工作目录，例如 `/tmp/oh2p-lab`，不要复用旧测试目录。
3. 仅将 `dist/chat-d1` 放在哪吒工作目录。进入该目录执行：

   ```sh
   umask 077
   chmod 700 chat-d1
   ./chat-d1 -pair
   ./chat-d1 -bind 192.168.1.6
   ```

   `-pair` 只执行一次，已有 `pair/` 时拒绝覆盖。服务默认仅监听回环；显式指定板端 LAN 地址才允许音箱访问。只在家庭内网使用，不做公网映射。
4. 将 `dist/oh2p-client` 和哪吒 `pair/` 下的 **`ca.pem`、`speaker.pem`、`speaker.key`** 通过可信设备管理通道送至音箱，三个配对文件保持 `pair/` 子目录结构。`server.key` 始终留在哪吒。配对文件不归档到项目。音箱工作目录执行：

   ```sh
   chmod 700 oh2p-client pair
   chmod 600 pair/speaker.key
   ./oh2p-client -host 192.168.1.6 -check
   ./oh2p-client -host 192.168.1.6
   ```

   `-check` 只测配对、消息与模拟失败，预期计数见上；去掉 `-check` 才监听实际识别日志并朗读。测试客户端会替换原连接，因此不要在已接入真实音箱时并行启动第二客户端。
5. 依次验证下表。记录同一句话是否有小米和哪吒双重应答。完成后两端前台进程用 Ctrl+C 停止；临时目录重启后失效，重新配对时两端需使用同一批证书。

| 说给音箱的内容 | 目标 |
|---|---|
| 小爱同学，打开客厅灯 | 哪吒不接管 |
| 小爱同学，问哪吒，连接测试 | “哪吒已连接，语音测试成功。”仅一次 |
| 小爱同学，问哪吒，播报测试 | 朗读一段测试语音；期间用“小爱同学，停止”测试中断 |
| 小爱同学，问哪吒，今天几号 | 固定答“哪吒已连接，当前是语音测试模式。” |

## 进入下一阶段的条件

原生识别、朗读、停止、无重复应答全部确认，再把离线固定应答切换为常驻 PicoClaw 适配器，随后验证真实 DeepSeek 和主动提醒。双唤醒作为单独实验，避免把唤醒、识别转交和模型响应问题混在一起。
