# 0.2.1 稳定性验证与部署

## 板上复测

按 [构建说明](README.md) 编译后，确保测试端口 4399 空闲，分开执行：

```powershell
./check-board.ps1 -Serial <设备号> -Reliability
./check-board.ps1 -Serial <设备号> -CrashLoop -Loopback 6
./check-board.ps1 -Serial <设备号> -Turns 100 -Loopback 8
./check-board.ps1 -Serial <设备号> -IdleMinutes 60
```

各模式先做临时配对、时钟边界、等长覆盖、启动脚本选版及两轮基础测试。需 `br-lan` 已获得私网 IPv4。`-Loopback` 指定 127.0.0.x 的尾号，默认 2；故障注入会另用 3，不要与其他测试冲突。`-CrashLoop` 用临时密钥缺失模拟连续启动失败，约需七分钟。模拟客户端 `-lab` 仅允许回环地址，用本地脚本代替固件播放。故障注入只针对临时目录下的子进程。待机模式每分钟读取子进程 PID、RSS、峰值 RSS、线程及文件描述符，检查没有重启、重连，最后再验证首句。结果保存在本地忽略的 `reliability-分钟数.log`。ADB 需一直连通以回收测试输出。`-IdleMinutes 10080` 仅用于七天静置观察，不能替代带真实请求、断网及重启的七天验收。

`-Turns N` 每轮交替注入非零退出和正常脚本回执，在每 25 轮采集资源快照；保持同一连接、同一对 PID，最终结果见 `reliability-turns-N.log`。不同模式分开运行。测试用单独回环地址不会更改路由器或板端网络配置。

## 运行机制

- 在含配对材料的工作目录中运行 `./chat-d1 -guard -bind <哪吒IPv4>`，音箱侧为 `./oh2p-client -guard -host <哪吒IPv4>`。前台守护用文件锁限制同一临时目录下每种角色一个实例；用 TERM 停止守护，子进程一并退出。
- 客户端每 20 秒、服务端每 25 秒发心跳，等待上限 5 秒。客户端失败后按 1、2、4、8、15 秒间隔重试，单次拨号另限 8 秒。连接期间留下的历史指令不会在重连时补播。
- 子进程出错按 5、15、60、300 秒重启，随后每 300 秒尝试一次，运行满一分钟后重置失败计数。守护每 3 秒检查进程心跳，服务端另检查 TCP 端口，连续逾 36 秒无进展就结束子进程并重启。这能发现整体冻结，不能覆盖单个业务协程死锁。
- `./chat-d1 -guard -bind auto` 跟随 `br-lan` 私网 IPv4；`./oh2p-client -guard -host nezha.lan` 需要路由器 DNS 持续将该名称解析到哪吒。固定 IP 不会自行发现新地址。也可用 `@address` 读取工作目录的 `address` 文件。检测到地址变化时重启子进程；TLS 始终验证配对的 CA 和 `nezha.local`。
- 断线重试时，收到“问哪吒”最多每分钟调用一次固件脚本提示离线；若固件合成依赖网络，可能无声。播放时利用 Linux 子进程收养机制跟踪脱离进程组的后代，依赖 `PR_SET_CHILD_SUBREAPER` 和 `/proc/self/task/*/children`。不会停止无关的小米播放器。
- 默认 `/tmp/nezha-chat`、`/tmp/nezha-speaker` 各保存 `child.pid`、锁和 `service.log`、`service.log.1`，每份日志最多 256 KiB。仅限制本项目守护进程捕获的输出，不管理固件自身日志。

## 诊断与换证

在对应工作目录中执行 `./chat-d1 -health` 或 `./oh2p-client -health`，查看进程、连接数、CPU、负载、温度、RSS、线程和证书状态。`WAIT_CLOCK`、`EXPIRED_OR_CLOCK`、`INVALID_PAIR` 时守护每 5 秒重检，依赖系统 NTP 校时，不绕过 TLS。`RENEW_SOON` 表示剩余约 30 天以内。

执行 `./chat-d1 -renew` 生成 `pair.next/`，不覆盖已有目录。仅将 `ca.pem`、`speaker.pem`、`speaker.key` 安全传到音箱新目录。停止双方守护，保留原配对目录作回退，双方同时换用新目录 `pair/` 并重启，确认握手和首句成功后清理旧密钥。新旧 CA 不互信。

## 哪吒开机恢复（待 TF 卡验收）

1. 将可信 ext4 分区按 UUID 自动挂载到 `/mnt/nezha`，为 `br-lan` 保留固定 DHCP 地址。确认已挂载再将程序和 `pair/` 放入仅 root 可写的 `assistant/` 目录，私钥权限 600。保留上个版本和对应校验值。
2. 在板端 `/etc/nezha-chat.sha256` 保存可信构建输出的一行 `实际的64位十六进制SHA256  chat-d1`。把 `nezha-chat-start.sh` 放到 `/etc/nezha-chat-start.sh`，`nezha-chat.init` 放到 `/etc/init.d/nezha-chat`，两者 root 所有、权限 700。
3. 可选：保留兼容当前协议的 `chat-d1.previous`，在 `/etc/nezha-chat.previous.sha256` 放一行 `可信摘要  chat-d1.previous`（两个空格）。当前程序缺失或校验失败时启动器校验备用程序后启动它；当前守护观察到连续三次短时失败也会校验后切换。运行时回退仅限本次守护会话，重启前应修复主版本。旧版无心跳时仅探测端口。
4. 先 `/etc/init.d/nezha-chat start`，验证配对和首句后再 `/etc/init.d/nezha-chat enable`。启动器每 10 秒检查挂载及 IPv4，验证文件和二进制摘要后进入守护。卡缺失时不会向挂载点写数据。
5. 冷启动、延迟插卡、网络延迟、时钟复位、断电恢复均需单独实测。手动回退先 `disable`、`stop`，恢复上一套程序与摘要，再按步骤 4 验证。OH2P 自启动方式须按实际固件确认。
