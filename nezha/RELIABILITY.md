# 0.2 稳定性验证与部署

## 板上复测

按 [构建说明](README.md) 编译后，确保测试端口 4399 空闲，分开执行：

```powershell
./check-board.ps1 -Serial <设备号> -Reliability
./check-board.ps1 -Serial <设备号> -IdleMinutes 60
```

两种模式先做配对和两轮基础测试，再在哪吒 `/tmp` 启动受守护的服务和同源 RISC-V 客户端。模拟客户端 `-lab` 仅允许回环地址，用本地脚本代替固件播放。故障注入只针对临时目录下的子进程。待机模式每分钟读取子进程 PID、RSS、峰值 RSS、线程及文件描述符，检查没有重启、重连，最后再验证首句。结果保存在本地忽略的 `reliability-分钟数.log`。ADB 需一直连通以回收测试输出。`-IdleMinutes 10080` 仅用于七天静置观察，不能替代带真实请求、断网及重启的七天验收。

## 运行机制

- 在含配对材料的工作目录中运行 `./chat-d1 -guard -bind <哪吒IPv4>`，音箱侧为 `./oh2p-client -guard -host <哪吒IPv4>`。前台守护用文件锁限制同一临时目录下每种角色一个实例；用 TERM 停止守护，子进程一并退出。
- 客户端每 20 秒、服务端每 25 秒发心跳，等待上限 5 秒。客户端失败后按 1、2、4、8、15 秒间隔重试，单次拨号另限 8 秒。连接期间留下的历史指令不会在重连时补播。
- 子进程出错按 5、15、60 秒重启；连续第四次短时退出进入 `MAINTENANCE`，检查证书、端口和启动参数后重启守护。运行满一分钟后重置失败计数。
- 默认 `/tmp/nezha-chat`、`/tmp/nezha-speaker` 各保存 `child.pid`、锁和 `service.log`、`service.log.1`，每份日志最多 256 KiB。仅限制本项目守护进程捕获的输出，不管理固件自身日志。

## 哪吒开机恢复（待 TF 卡验收）

1. 将可信 ext4 分区按 UUID 自动挂载到 `/mnt/nezha`，为 `br-lan` 保留固定 DHCP 地址。确认已挂载再将程序和 `pair/` 放入仅 root 可写的 `assistant/` 目录，私钥权限 600。保留上个版本和对应校验值。
2. 在板端 `/etc/nezha-chat.sha256` 保存可信构建输出的一行 `实际的64位十六进制SHA256  chat-d1`。把 `nezha-chat-start.sh` 放到 `/etc/nezha-chat-start.sh`，`nezha-chat.init` 放到 `/etc/init.d/nezha-chat`，两者 root 所有、权限 700。
3. 先 `/etc/init.d/nezha-chat start`，验证配对和首句后再 `/etc/init.d/nezha-chat enable`。启动器每 10 秒检查挂载、年份及 IPv4，验证文件和二进制摘要后进入守护。年份检查仅排除明显的时钟复位，证书有效期仍需 NTP 正常。卡缺失时不会向挂载点写数据。
4. 冷启动、延迟插卡、网络延迟、时钟复位、断电恢复均需单独实测。回退先 `disable`、`stop`，恢复上一套程序与摘要，再按步骤 3 验证。OH2P 自启动方式须按实际固件确认。
