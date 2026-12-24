# 向日葵控控 A2 硬件拓扑与信号说明

> 版本：随本次二次开发代码提交整理。证据等级：**A = 直接证据**，**B = 高置信推断**，**C = 待核/弱证据**。

## 总体信号图

```mermaid
flowchart LR
    HOST[被控电脑\nUSB HID + HDMI 输出]
    SPLIT[U502 PI3HDX414\nHDMI 1 入 4 出分配器]
    RX[U602 ADV7611\nHDMI 接收器]
    VI[HiSilicon VI\nBT.1120]
    VPSS[VPSS]
    VENC[VENC\nH.264/JPEG]
    AP[Hi3516D V100 / hi3516a\nLinux 3.4.35]
    MCU[U603 STM32F103C8T6\nMCU 1.5.7]
    USB[被控电脑 USB Host\nHID 键盘/鼠标]
    WIFI[U604 RTL8723BS\nSDIO / wlan0]
    NOR[MX25L128XX\nSPI NOR 16 MiB]
    ETH[GMAC + RGMII PHY\neth0]
    OUT[HDMI 环出/本地显示]

    HOST -->|HDMI| SPLIT
    SPLIT -->|一路| RX
    SPLIT -->|其他输出，端口待核| OUT
    RX -->|BT.1120| VI --> VPSS --> VENC --> AP
    AP -->|UART1 / ttyAMA1\n115200 8N1| MCU -->|USB FS HID| USB
    AP --- WIFI
    AP --- NOR
    AP --- ETH
    AP -->|GPIO9_2 / GPIO9_4\n板级控制，具体语义待核| SPLIT
    AP -->|GPIO9_0/9_1 软件 I²C| RX
```

矢量版拓扑图见 [`hardware-topology.svg`](hardware-topology.svg)，完整结构化条目见 [`hardware-topology-data.js`](hardware-topology-data.js)。图中箭头表示逻辑信号方向，不代表芯片引脚方向；分配器输出端口编号和板级走线没有被软件日志完全证明。

## 1. AP、内存与启动存储

| 模块 | 当前判断 | 关键证据 | 等级 |
|---|---|---|---|
| 应用处理器 | HiSilicon Hi3516D V100，Linux 报 `hi3516a`，单核 Cortex-A7 | 板上丝印、`/proc/cpuinfo`、MPP 版本和 `load3516d` 脚本 | B |
| 运行环境 | Linux 3.4.35 / ARMv7l / OrayKVM A2 | `/etc/version`：CPU 1.4.2、MCU 1.5.7、kernel 1.1.2、u-boot 1.1.0 | A |
| DDR | Linux 128 MiB：`0x80000000–0x87FFFFFF`；MMZ 384 MiB：`0x88000000–0x9FFFFFFF` | `/proc/cmdline`、`/proc/iomem`、`/proc/media-mem`、`load3516d` 一致 | A |
| 启动 NOR | MX25L128XX，16 MiB，JEDEC `C2 20 18`，HiSFC350 CS1 | dmesg、`/proc/mtd`、SFC 寄存器 `0x10010000` | A |

## 2. HDMI 采集、本地环出与音频

### 2.1 视频主路径

```text
HDMI IN
  → U502 PI3HDX414（有源 1 入 4 出分配器）
  → U602 ADV7611（HDMI 接收器）
  → BT.1120 并行总线
  → HiSilicon VI
  → VPSS（自研路径）
  → VENC
  → sunlogin_client / Web KVM
```

已在实机观察到的 1080p 输入是逐行约 60 Hz。原厂活动时曾观察到 VI 0 直连 VENC 1；自研采集路径为 VI 0 → VPSS 组 0 输出 1 → VENC 0。自研高清流曾成功解码出非黑画面，但长期动态验收仍受失锁/缺帧影响，不能把合成回放结果当作硬件持续吞吐证明。

### 2.2 HDMI 控制信号

| 信号 | 用途判断 | 证据与限制 |
|---|---|---|
| `GPIO9_0` / `GPIO9_1` | 软件 I²C SDA/SCL，控制 ADV7611 | `gpioi2c.ko`、`0x201D0000` GPIO9 基址、adv7611 初始化；不是 Linux `/dev/i2c-2` 总线 |
| `GPIO0_0` | ADV7611 RESET，低约 1 秒后拉高 | `S15insmod` 复用/方向/数据寄存器操作 |
| `GPIO10_6` | HDMI OUT/环出检测输入 | `oray_edid_daemon` 每约 2 秒轮询，状态变化时触发 ioctl 3 |
| `GPIO9_2` + `GPIO9_4` | HDMI 板级控制组合 | `adv7611.ko` 写 `0xFE2D0050 = 0x14` 后清零，`htxgpio.ko` 也控制两位；**不能单独定名为 HPD、DDC 或分配器 EN** |

### 2.3 EDID 和本地显示

原厂守护支持内部 EDID / 外部 EDID 与输出开关。`adv7611_ioctl` 的 cmd 3 会改变 `0x64:74` 的 `03/00` 状态；cmd 0 读取 `0x98:6F` bit 0。板上具备 HDMI 分配能力，因此本地显示路径大概率是 `HDMI IN → PI3HDX414 → HDMI OUT`，不需要经过 AP 的编码器；输出编号、每路使能和 `GPIO9_2/9_4` 的逐位映射仍需实物追线或示波器/逻辑分析仪确认。

音频候选路径为 `ADV7611 → I²S → AIO/AI → 音频编码`。驱动配置了 `0x200F01AC/01BC/01C0/01C4`，pinmux 脚本对应 I²S2 MCLK、BCLK_RX、WS_RX、SD_RX；主从模式和采样率未确认。

## 3. MCU、UART 与 USB HID

### 3.1 物理连接

```text
AP UART1 TX → STM32 PA10 (USART1 RX)
AP UART1 RX ← STM32 PA9  (USART1 TX)
STM32 USB FS D−/D+ → 被控电脑 USB Host
AP GPIO0_6 → MCU NRST
AP GPIO0_7 → MCU BOOT0
```

AP 端实际串口是 `/dev/ttyAMA1`（PL011，基址 `0x20090000`，IRQ 41），配置为 115200 8N1。固件静态分析显示 STM32F103C8T6 的 USART1 基址为 `0x40013800`。`oraymcu_helper` 会操作 GPIO0_6/0_7 进行复位和启动选择；信号是否经过反相器需要实测电平。

### 3.2 MCU 身份与 HID

MCU 随包版本为 1.5.7，固件覆盖 `0x08000000–0x080055D7`。USB 设备侧由 MCU 提供 HID 键盘/鼠标，PA11/PA12 是预期 USB D−/D+，但连接器、串联电阻、Hub 或 USB 开关尚未从完整 PCB 追线确认。

固件还暴露了设备身份配置入口：命令 `TYPE 0x0A` 经过 `0x08004990 → 0x08005358`，复制 36 字节到 `0x20000AE0`。其中 `+00`、`+10` 为两段 16 字节字符串，`+20` 为 PID、`+22` 为 VID（小端）。只有两个 ID 均非零时才更新 USB 描述符。该布局对应已分析的 1.5.7/相关固件版本，不能套用到别的版本。

### 3.3 AP → MCU UART 帧

未转义的应用帧：

```text
AA | length:u16le | sequence:u16le | checksum:u16le | command:u8 | payload | BB
```

- `length = payload_length + 6`。
- `checksum = (command + sum(payload) + 0xBB) & 0xffff`。
- 帧体中的 `AA` 转义为 `CC 02`，`CC` 转义为 `CC 01`。
- 已知 command：`1` 握手，`2` 绝对鼠标，`3` 键盘，`4` 相对鼠标。
- 当前实机 ACK 由 `internal/mcu` 解码：`AA 07 00 seq_lo seq_hi checksum 00 03 00 BB`；键盘 command 3、鼠标 command 2 的 payload status 为 `00`。

这证明的是 AP 与 MCU 的本地 UART 边界；它不等于完整的 Sunlogin 远程会话载体。完整桌面记录、H.264 记录和管理 UDP 隧道见 [通信协议分析](COMMUNICATION_ANALYSIS.md)。

## 4. 网络、无线、USB Host 与扩展

| 模块 | 观察结果 | 等级 |
|---|---|---|
| Wi-Fi U604 | RTL8723BS，SDIO 50 MHz，USB/SDIO 设备 ID `024C:B723`，`wlan0` 在线 | A |
| 以太网 | GMAC v200 + RGMII PHY，MDIO `0:01`，`eth0` 曾为 down；PHY 料号疑似 Realtek | A/B |
| AP USB Host | EHCI `0x100B0000` IRQ53、OHCI `0x100A0000` IRQ54；只看到根集线器 | A |
| TF/OTG | 左缘疑似卡座；MCI1 `0x206F0000` IRQ52 disconnected；软件具备 TF→USB 大容量存储分支 | C |
| 板载 RGB | PWM2/0/1 对应红/绿/蓝，相关 GPIO14_0/1/2 | A |
| 复位键 | GPIO14_3 下降沿 IRQ82，经 `/dev/reset_key` 和 `orayreset_daemon` | A |
| 调试 UART | UART0 `/dev/ttyAMA0`，115200；焊盘和电平待核 | A/C |

## 5. 当前未决问题

1. `GPIO9_2` 与 `GPIO9_4` 的逐位物理去向、有效电平和上电时序。
2. PI3HDX414 四路输出中哪一路连接 ADV7611、哪一路连接外部 HDMI OUT，以及是否存在独立的输出使能/HPD 线。
3. ADV7611 并行总线的位宽、位序、像素时钟和同步线的实际走线。
4. MCU USB D−/D+、VBUS、串联电阻和 ESD/Hub 拓扑；PA15 脉冲与 PB3 输入的确切板级含义。
5. 有线 PHY 的精确型号、RJ45/磁性器件连接，以及 U604 的蓝牙接线状态。
6. 板上五孔焊位、J1 三针连接器、TF 卡座和电源开关芯片的完整原理图对应关系。

## 6. 推荐的下一步实测

在不修改固件和不永久改变启动配置的前提下，优先做以下低风险验证：

1. 断开原厂服务后，用逻辑分析仪同时观察 GPIO9_2、GPIO9_4、GPIO10_6 和 ADV7611 的 DDC/HPD 线，分别执行内部/外部 EDID 与环出开关。
2. 对 PI3HDX414 的输入、四路输出和 ADV7611 输入做连续性追线，记录每路在不同 GPIO 组合下的 TMDS/HPD 状态。
3. 仅在被控电脑允许且可回滚时，测量 MCU NRST/BOOT0/PA15/PB3 与 USB VBUS 的相关时序；不要使用可能触发 MCU 刷写的原厂 helper 作为普通探针。
4. 将测量结果按本文 A/B/C 等级回填到 `hardware-topology-data.js`，再重新导出 SVG/PNG 拓扑图。
