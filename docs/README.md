# A2 KVM 文档

这里集中保存本次二次开发使用的硬件、固件协议和实机验证资料。代码入口仍在仓库根目录；文档中的“已确认”“高置信推断”和“待核”分别对应不同证据强度，不应把推断当成原理图或量产资料。

## 文档索引

- [硬件拓扑与证据表](HARDWARE_TOPOLOGY.md)：AP、HDMI 采集、MCU、USB HID、网络、存储和扩展接口。
- [通信协议分析](COMMUNICATION_ANALYSIS.md)：桌面事件、H.264 图像记录、MCU UART 帧和管理 UDP 隧道。
- [Agent 二次开发方案与实机记录](A2_AGENT_DEVELOPMENT.md)：Web 控制台、浏览器侧 Agent、采集链路、实机验收和已知边界。
- [硬件拓扑图（SVG）](hardware-topology.svg)：可直接在 GitHub 中查看的矢量图。
- [硬件拓扑图（PNG）](hardware-topology.png)：便于下载和快速浏览的静态图。
- [板卡照片](hardware-board.jpg)：拓扑判断使用的板卡照片。
- [结构化拓扑数据](hardware-topology-data.js)：拓扑图的完整条目数据，格式为 `window.__data` 数组。

## 证据范围

资料来自以下几类观察：板卡照片、A2 设备 SSH 读取结果、Linux 内核日志和 `/proc`、原厂 AP/MCU 固件静态分析，以及已经运行过的临时采集服务。没有提交原厂二进制、私钥、配对码、模型凭据或设备上的运行日志；文档中的地址和版本号是分析记录，不代表任何未重复测量的量产配置。

## 重要边界

1. `GPIO9_2` 和 `GPIO9_4` 已确认由原厂采集/环出相关代码控制，但尚不能仅凭软件和照片分别命名为 HPD、DDC、分配器使能或输出选择线。
2. `ADV7611` 的 HDMI 输入、`PI3HDX414` 分配器和 HiSilicon VI/VPSS/VENC 路径有较强证据；分配器四个输出的实际板级去向仍需追线。
3. MCU 链路实际使用 `/dev/ttyAMA1`、115200 8N1；文档中的帧格式和键鼠命令是已恢复的应用边界，不等同于完整 Sunlogin P2P/中继加密载体。
4. 拓扑图中的虚线/橙色条目是推断或待核项，不能直接据此改板、改 pinmux 或永久修改启动脚本。
