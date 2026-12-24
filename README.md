# A2 Web · 浏览器视觉助手

## 文档

硬件拓扑、MCU/桌面通信协议、GPIO 证据和实机验收记录集中在 [docs/README.md](docs/README.md)。

默认源 `USB / SIMULATED` 是合成图。普通 VENC 预览、问答和演练均不发真实 HID。独立的 Mac 实测会话会把真实桌面截图发送给配置的模型，并执行受限键盘操作。未刷机或安装开机服务。维护期间保留原厂客户端与守护暂停状态。

## Mac 实机 Agent

在已准备好 `/tmp/status-arm`、`/tmp/capture-arm` 的 A2 上使用。要求原厂客户端已退出、MPP 空闲、1080p HDMI 有效、USB 键盘已接被控端、`/dev/ttyAMA1` 已配置 115200 8N1 原始模式。使用英文输入源。不要同时操作被控电脑。

### 网页自定义任务

在 Windows 交互终端运行：

```powershell
.\build.ps1
python -X utf8 -B deploy.py 192.168.10.249 start --source venc --allow-provider-in-board-ram --real-mac-agent --seconds 900 --browser
```

将终端临时配对码填入打开的 Edge。网页填写任务并点击「启动实机 Agent」。域名留空只观察当前画面，不能发键；填写 `go.dev` 等英文域名（最多 40 个字符，不带协议、端口、路径）时允许浏览器在新标签访问该首页。示例任务：「用可用的浏览器在新标签访问指定网站，核对域名，然后根据首页内容告诉我它介绍的编程语言和一个用途。」可连续提交任务，每次历史从空开始，单任务最多 11 次观察，单会话共 33 次。紧急停止、页面隐藏或心跳失效时停止后续动作。保留之前打开的标签页。

临时 HTTPS 服务和模型代理在 A2 上，浏览器负责解码、截图、任务循环和复核。`--browser` 仅用于打开固定证书公钥的隔离窗口；不带它时部署命令返回后服务仍运行，终端显示地址、公钥指纹、配对码和提前停止命令。关闭窗口不会立即卸载服务，超时后板端自行退出。当前支持 Chrome / Safari 键盘导航与读图问答，不是任意桌面操作；域名核对仅基于模型对 HDMI 画面的读数，不控制浏览器重定向或验证网络来源。

**2026-12-24 实机验收**：测试器只提交目标和收集界面日志。`gpt-6.3-astra` 在 Safari 已位于前台的 Mac mini 上，从空历史连续完成 `go.dev` 任务。5 次模型观察、9 次 HDMI 快照：

| 模型选择 | 实机结果 |
|---|---|
| `safari_browser → newtab` | MCU 确认 2 帧，下一画面是新标签 |
| `omnibox → url` | MCU 确认 28 帧 |
| `exact_url → navigate` | 模型读出 `https://go.dev` 后提议回车，MCU 确认 2 帧 |
| `browser_page → inspect` | 识别 The Go Programming Language 和正文，提议查看地址，MCU 确认 2 帧 |
| `verified → finish` | 新图读出 `https://go.dev`，回答首页介绍 Go 及其用途；服务退出后 MPP 空闲 |

另一次 `example.org` 导航经模型自主修正为短域名、回车，活动标签与正文可见，最终地址只露出 `https://exampl…`，结果为 `partial`。同一控制台先只读问答再启动导航也已实测。以上不证明 Chrome 已安装或所有站点均可核验。

```powershell
python -X utf8 -B check_browser_ui.py
python -X utf8 -B check_browser_tasks.py 192.168.10.249 --real-mac-agent --read-first --domain go.dev --goal '用可用的浏览器在新标签访问指定网站，核对域名，然后根据首页内容告诉我它介绍的编程语言和一个用途。'
```

第一条是离线表单和取消测试。第二条会上传真实截图并允许实际键盘输入；省略 `--domain` 为只读任务。`--read-first` 额外先提交一次独立只读任务。部分通过返回非零。

### 跨屏阅读实测

自定义任务可在首页加载后按需向下翻页（最多三次）或跳到页尾（一次）。模型根据新图决定是否继续，查看地址后不可再翻页。网页在 MCU 确认后比较操作前复核帧和下一次 HDMI 快照：忽略顶端 100 行，正文区域明显变化不足 1800 像素时停止。这个差异只用于检测无进展，不能证明滚动方向、到达页尾或文字内容。页面观察摘要只在本任务内、收到回执后传给下一轮；验收地址须从新图重新读取。

2026-12-24，以下每轮从空历史启动，测试器只填写域名和目标，动作由配置模型根据 HDMI 截图选择。三次均在 Mac mini Safari 中完成，最终读到 `https://go.dev`。临时会话结束时均确认 MPP 空闲。

| 用户目标（域名 go.dev） | 模型选择及观察 | 观察 / 快照 / MCU 确认帧 |
|---|---|---|
| 首屏语言特点和页脚两个链接 | 新建标签，完整网址被遮挡后自行改用短域名，核对并提交，选择 `page_end`，正文差异 326322 像素。保留首屏的内置并发特性，读出 Release Notes、Code of Conduct，复核地址后完成 | 7 / 13 / 50 |
| 找到使用该语言的公司 | 新建标签，完整网址直接核对通过。首屏可见 Companies using Go 和 Google、PayPal 等标识，没有翻页，复核地址后完成 | 5 / 9 / 34 |
| 读取中部代码首行和按钮文字，不运行 | 模型选两次 `page_down`，正文差异分别为 324825、77526 像素。第一屏翻页后读到 `// You can edit this code!`，第二次翻页后读到 Run、Share、Tour；核对地址后完成 | 7 / 13 / 38 |

复现第三轮（会在 Mac 上新建标签并调用真实模型）：

```powershell
python -X utf8 -B check_browser_tasks.py 192.168.10.249 --real-mac-agent --domain go.dev --goal '访问指定网站的新标签，核对域名。请读出首页中部在线代码示例的第一行代码及示例旁的按钮文字，不运行代码、不点击任何链接。必须根据画面回答。'
```

离线 `check_browser_ui.py` 另模拟一次回执成功但只有工具栏变化的翻页，验证网页在下一幅图后停止，不再请求决策或执行。

### 固定 Chrome 回归任务

```powershell
.\build.ps1
python -X utf8 -B check_mac_agent.py 192.168.10.249 --real-mac-chrome --visible
```

保持 Edge 窗口前台，点击「启动实机 Agent」。去掉 `--visible` 时，测试器自动配对并点击启动，只读页面日志，不选择 Mac 动作。任务固定为打开 Chrome 新标签访问 `https://example.com`，Spotlight 应用筛选未命中时允许改用 Safari。不会安装软件。桌面上有不宜上传的内容时不要启动。

`Board.start` 临时部署 HTTPS 服务，读取本机 Codex Responses 配置，经 SSH stdin 交给板端；不把密钥交给 JS。浏览器按步请求 100 帧独占试采，取最后一个独立关键帧，WebCodecs 解码，拼接 1280×720 全景与 1280×480 工具栏放大图，发送 JPEG 给板端模型代理。每次动作前再采一轮，由浏览器检查像素变化。该检查不是系统级焦点证明。独立模式不用持续直播，不能替代动态 WSS 验收。

**2026-12-24 实机结果（多次会话，非一次连续完成）**：由配置模型 `gpt-6.3-astra` 选择唤醒、Spotlight、搜索和应用过滤。搜索 `google chrome` 未找到 Chrome 应用，没有打开文档；改用 Safari，启动并开新标签。长 URL 受遮挡，短域名修正获 24 帧确认，模型读到 `example.com` 再回车（2 帧确认）。[实机窗口截图](mac-safari-result.png) 显示 Example Domain 活动标签及多语言正文，麦克风浮层遮挡了最终地址栏。独立核验得到 `content_only/partial`，不是 `finish`。MPP 已空闲。Chrome 是否安装、最终完整 URL、完整流程一次通过均未验证。

已有已确认的 Safari 新标签时才可加 `--resume-safari-tab`，它声明先前阶段已完成，不会还原之前的浏览器上下文。只核验当前页面可加 `--verify-page`，最多一次 ⌘L，无文本输入或提交。两选项互斥。CLI 只有完整验证才返回 0，部分验证也返回非零。

模型给出场景、动作和依据；板端只接受匹配当前阶段的枚举，不执行任意文本。每次提交只带租约和一次性令牌；每对 HID 报文检查 MCU ACK，未确认不重发。最多 11 次模型观察、2 次等待，3 秒心跳失效即停止，任务单次使用。结束后释放临时服务。页面隐藏或紧急停止会取消后续动作，已发出的按键无法撤销。最终成功须由模型从后续截图确认域名、标题和正文，非网络层证明。

单独验证演练：`python -B check_board.py 192.168.10.249 --agent-stub` 使用合成视频与板上回环模型；`python -B check_hdmi.py 192.168.10.249 --quality balanced --rehearse` 使用真实输入、手动标点。两者不送真实模型、不写 UART。

## 实机画质与验收

输入与编码输出独立。实测输入逐行 1920×1080，驱动估值 61，VI 中断间隔约 16665 μs，编码源按 60 fps 配置。VPSS 组 0 的输出通道 1 维持输入节奏，仅省流档缩放，VENC 0 负责降帧。1080p 不经过 720p 中间图。网页画布保持解码尺寸，选区仍映射到 960×540 的逻辑坐标。

| 网页选项 | `-quality` | H.264 输出 | 目标码率 | GOP |
|---|---|---|---:|---:|
| 省流（默认） | `eco` | 1280×720 / 10 fps | 1.8 Mbps | 10 |
| 均衡 | `balanced` | 1920×1080 / 15 fps | 3.5 Mbps | 15 |
| 高清 | `high` | 1920×1080 / 30 fps | 6 Mbps | 15 |

仅连接支持调档的本机采集程序后显示画质栏。选择后点击应用，影响全部观看者，中断当前问答；需等新关键帧。720p 输入仅提供省流，1080p 低于 30 Hz 不提供高清。不承诺 1080p60 编码。每次试采结束，选择不持久化。

实测每档各解码 100 帧，分别为 10、15、30 fps。最初黑场时高清档约 361 kbps，灰度 14–16，VI 平均 Y=16。接收器锁定时 `98:6a=53`，未见 AVMUTE、加密、自由运行或像素总线三态标记。锁定不代表实际内容非黑，黑场也不等同于无信号。

### 原厂对照与两帧唤醒复测

`/tmp/capture-arm --observe-vi` 仅读 VI 0 状态、CSC 和亮度统计，不初始化 SYS/VB，不取原厂图像或码流。查询失败（如 MPP 已退出时的 `0xa0108010`）不能解读为黑场。原厂运行时禁止并行启动独占采集。

- 原厂空闲时 GPIO9=0x47，接收器失锁，MPP 已退出；活动时 GPIO9=0x43、VI 0 为 BT.1120 逐行 1920×1080、60 fps，直连 VENC 1，CSC 亮度/对比度/色调/饱和度为 11/62/48/53，平均 Y 约 109。原厂活动时收到 TERM 退出后，内核仍有绑定、VI/VENC 与音频输入；确认无持有者并完成 SDK 清理后才重新试采。不能只检查 PID。
- 自研仍用 VPSS 和默认 CSC 50/50/50/50。发键前已非黑：高清 100 帧、30.00 fps、6004.1 kbps、灰度 23–167。一次左 Shift 按下、85 ms 后全松开，MCU 的命令 3 回包序号 0、1，载荷均为 00，校验通过。随后的高清 100 帧、30.00 fps、5986.9 kbps、灰度 27–166。两轮明显变化均为 0；回包不证明 Mac 从睡眠唤醒。
- 非黑高清网页试采：网关 100 帧，Edge 呈现 30 帧（首帧 #46，末帧 #90，中间缺 15 帧），缩略图最大灰度差 196、明显变化 1 次，未达呈现数要求。均衡档在第 45 帧后检测到输入丢失，程序清理退出。此时 GPIO9 仍为 0x43，线缆在、`98:6a=00`、自由运行、宽高 0×8191。需在确认 Mac 持续输出、播放动态图时复测。

Wi-Fi HTTPS/WSS → Edge 实测：均衡 → 省流、及 390 px 宽度下省流 → 高清，网关每轮 100 帧，浏览器分别呈现 70、66 帧，各代内连续。接入及切档要等待关键帧，断流清屏。传输检查通过，不代表动态桌面通过；目前 `check_hdmi.py` 和 `run_trial.py` 均在动态检查返回失败，未启用长会话。

接入优化后复查：`CHECKCABLE=1`、`locks=false`、`free_run=true`，无有效输入，未追加按键。`internal/mcu` 的 `ShiftTap` 和 `KeyboardACK` 只编码、核对报文，不打开串口，不接 Web。恢复持续动态输入后，先运行 `python -B check_hdmi.py 192.168.10.249 --quality high`，验证独占试采、变化计数、清屏和 MPP 释放；合成回放不能替代此项。

## 本机体验

在此目录用 PowerShell 运行。已有编译产物时可跳过构建。构建需 Go 1.23+；Python 3.11+ 用于测试和开发期启动，浏览器实测为 Edge。合成帧已随项目提供；只有重新生成时才运行 `python fixture.py`（需要 Pillow、PyAV）。

```powershell
.\build.ps1
python -B launch.py -ttl 1h
```

打开 `http://127.0.0.1:8311`。默认本地规则不联网。试输入“点击数字 7”，或勾选多步任务后输入“依次点击 2、8、5”。每次都要确认红圈位置。手动标点不经过模型。切换到配置的模型并发送任务时才上传亮区 JPEG 和任务；多步模式还会携带本次租约已命中的按钮序列，每步确认后重新取图，最多 5 次点击、6 次观察。仅本地练习可直接运行 `.\a2d.exe`，无需配置。

`launch.py` 从 `CODEX_HOME` 或用户 `.codex/config.toml` 读取当前模型和 HTTPS Responses provider，仅通过 stdin 传递所需字段；支持 `experimental_bearer_token` 和 `env_key`，不读取登录缓存。不将 Key 写入 Web 静态资源或传给 JS。网关限制为每进程最多 30 次模型调用，最短间隔 1 秒。仅绑定本机回环时不需要配对，同机其他程序也能访问，请勿端口转发。使用外部模型须自行确认服务商的数据政策。

## 只读问答

在另一个终端运行 `python -B launch.py --demo-review`，打开 `http://127.0.0.1:8317`，有效期一小时。使用固定合成九宫格（960×540 H.264），无硬件访问。框选数字区域或选“全画面”，输入“哪个数字按钮高亮？”，点“预览截图”。核对冻结图、问题、目的域名和模型，**仅点击“仅发送这一张”才会向配置的真实服务发送一次请求，可能产生费用**。预期答案是 4。取消预览不会送图，发送后停止无法撤回已发送内容。

- `jpeg`、`annexb` 和默认 `venc` 均不接受模型配置。只有 `-source venc -review-only -provider-stdin` 显式开启问答。stdin 首行为 provider JSON 和换行，此后读 A2V1；Linux 配置 `-media-socket` 时视频由独立本地进程提供。不要将密钥放在参数、静态资源或日志中。
- 预览仅登记 `{cloud:true,frame,epoch}`，不传问题和图。租约绑定新鲜帧、视频代次和配对会话；确认窗口 28 秒，服务端要求原帧年龄不超过 30 秒。一次租约只收一张图，网关只接受 `ask` 和 `finish`；动作建议会被拒绝，`prepare/action/receipt` 一律 403。网关不持有浏览器解码后的原始像素，无法证明提交的图就是所登记的帧。只给可信浏览器配对。
- 断流 600 ms、生产者退出或换代会中止在途问答。浏览器清除冻结图和选区，重连后重新选择，不自动重发。以上为只读问答模式，不适用于单独的 Mac 实测。

## 模拟器审批和停止的实际边界

1. `POST /api/lease {cloud,multi}` 将控制权绑定到配对会话，租期 3 秒，页面每 900 ms 续约。单步最多 1 次观察和点击；多步最多 5 次点击和一次额外的结果观察。模型一次只返回 `click / ask / finish`。
2. 本地或手动通过 `/api/prepare {lease,based,epoch,x,y}` 登记；云任务只认 `/api/decide {task,image,lease,frame,left,top}` 返回的 `pending`。网关根据 JPEG 尺寸校验坐标、加上裁剪偏移，浏览器独立核对。拖动过小或中断时暂停云端发送，需重新框选或明确选择全画面。
3. 候选有效 30 秒。浏览器显示红圈，人工确认后等更新一帧，再比对画面。`/api/action {lease,id,checked}` 不接受新坐标。服务端检查候选、会话、序号、代次、画面版本和复核帧（≤500 ms）；匹配的动作即使复核失败也被消费。相同提交只返回已有回执。
4. 浏览器丢失回执时只查一次 `/api/receipt {lease,id}`，不重发动作。仍需看到更新的模拟画面和命中颜色才继续。回执仅在当前有效租约中可查，不跨进程恢复。`/api/stop` 撤销租约、候选和回执；已配对的观察者可用空租约急停。网关在停止、失联导致租约到期或配对超时后取消在途请求，但无法撤回已发送的图片或保证上游停止计费。

**人工审批在浏览器，候选绑定和去重在服务端。** 网关不能证明真人在场、浏览器实际看过某帧、图片来自该帧或用户同意上传。模拟回执不是 MCU 应答。未实现独立的真实输入保护进程，不能直接替换为串口写入。

## 测试与实测范围

```powershell
go test -v ./...
go vet ./...
python -X utf8 -B check_ui.py
python -X utf8 -B check_ui.py --cloud-sequence
python -X utf8 -B check_ui.py --cloud-crop
python -X utf8 -B check_preview.py
python -X utf8 -B check_review.py
python -X utf8 -B check_review.py --cloud
python -X utf8 -B check_board.py 192.168.10.249
python -X utf8 -B check_board.py 192.168.10.249 --replay
python -X utf8 -B check_board.py 192.168.10.249 --c-replay
python -X utf8 -B check_board.py 192.168.10.249 --review-stub
python -X utf8 -B check_tls.py 192.168.10.249
python -X utf8 -B check_capture.py 192.168.10.249
python -X utf8 -B check_capture.py 192.168.10.249 --mock
```

- 浏览器测试依赖 `playwright` 和本机 Edge，可用 `A2_BROWSER` 指定其他已安装的 Chromium 通道。`check_ui` 需要上述 8311 服务；`--cloud` 为一次真实视觉请求，`--cloud-sequence` 正常为三次，均使用合成画面，可能计费。实测 `3 (812,160) → 7 (390,440) → finish`。验证依据是新帧编号、测试按钮颜色和模拟计数，不是任意桌面任务的通用完成判据。
- `check_preview` 在回环 8313 自动启动和回收三种外部源（`annexb`、`jpeg`、`venc`），实测无信号启动、画面 4 → 断流清屏 → 画面 5、代次增加、EOF 后 Web 仍可用。检查实际画布像素和只读接口。未接模型、HID 或租约。不是 HDMI 试采。
- `check_ui.py --cloud-crop` 需要 Pillow。实测无效框选零次上传，反向拖动后仅一次真实模型请求，裁图 `(280,219,419,300)` 命中全图 `(390,440)` 的 7。默认本地测试还模拟响应丢失，核对一次动作、一次回执查询、一次命中。Go 和 ARM QEMU 回归覆盖 8 路并发、五步上限、撤销、过期和续约。
- `check_board` 需要 `cryptography`、已验证的 SSH 主机密钥和可用的 `ssh -p 44033`/`scp -O`。默认仅在 `/tmp` 运行 35 秒，HTTPS 18443、随机配对码、临时证书、测试浏览器只信任本次 SPKI。已在 A2 经 Wi-Fi 验证 WSS 解码、九点、三步审批、中途取消、JPEG、手机宽度和急停。测试结束地址失效。独立配对会话有效期 30 分钟。
- `check_tls` 需要 `certifi`，只握手，不发 HTTP。实机系统信任库报 unknown authority，临时设置 `SSL_CERT_FILE` 后 TLS 1.3 通过。默认板测不传模型凭据。`check_board.py` 的 `--allow-provider-in-board-ram` 是单独的授权选项，**尚未运行**：会经 SSH stdin 将本机当前凭据交给板端约 165 秒，板上 root 仍可读进程内存。只应在确认设备可信并授权后使用，建议用独立限额短期凭据。测试只上传模拟画面。未实现长期凭据托管。
- `check_capture` 默认只做动态加载、版本、设备占用和 ADV7611 状态读取。实机 `HI_VERSION=Hi3516A_MPP_V1.0.5.0 B030 Release`，VI/MIPI/PACK = 128/304/136。维护前曾有 `sunlogin_client` 持有 VI/VENC，即使 `System State: 2` 也不允许启动。曾出现线缆检测为 1、宽高 0×8191 的失锁状态，不能单凭线缆检测判定有画面。
- `internal/mcu` 仅离线对照 `../sunlogin_kvm_protocol.py` 的封包、转义、序号和释放帧。未确认实际 MCU 握手、量程或独立失联松键，未接入 Web 动作。

## 单帧问答回归（均为合成视频）

`check_review.py` 用 PyAV、Pillow 和 Edge 在回环 8318 测试 720p、10 fps 的 H.264 码流。默认离线，仅检查预览、取消、断流、重连和 390 px 窄屏布局。`--cloud` 使用本机 Codex 配置发一次裁剪图，实测答案 4；预览和提交的 JPEG 逐字节相同，双击仅一次请求，未发动作。Go 测试另覆盖换帧、过期、重复、点击拒绝及独立断流取消。

`check_board.py 192.168.10.249 --review-stub` 与真实凭据选项互斥。板端临时运行独立回放进程、HTTPS 网关和 `reviewstub-arm`（仅监听 127.0.0.1:18444，按裁图像素判断高亮，不是大模型）。浏览器经 Wi-Fi WSS 解码并回传选区，网关通过 TLS 向模拟接口提问并解析 SSE。新版回放跨过 50 帧循环边界，实测 59 帧、同一代次、答案 4、零点击、断流清屏。临时程序、证书和合成码流随测试结束清理。

**单次板端云测试（已执行一次，再运行需另行授权）**：`python -B check_review.py --board 192.168.10.249 --allow-provider-in-board-ram`。仅合成键盘 4，独立私有 socket，严格 SSH stdin 传本机 Codex provider，板端临时 CA 验证 HTTPS，网关 `singleReview` 在整个会话最多放行一次，失败也计入。回放由 stdin 关闭停止，最长 55 秒；网关 TTL 120 秒。实测 50 帧，双击一次提交，确认 JPEG 与提交内容逐字节相同，真实模型回答 4，零动作，停止并清理临时会话。没有发送 HDMI 桌面。不要与 `check_board.py` 同名凭据开关混用，后者会做三次模拟场景请求。

## A2 实机回放（不占用 VI/VENC）

`./build.ps1 -ArmOnly` 在本机 Web 正运行时也可更新 ARM 产物。运行 `check_board.py 192.168.10.249 --replay`，需额外安装 Pillow、带 libx264 的 PyAV。该开关与模型凭据传输互斥。只上传临时证书、Web 程序、测试用 `replay-arm` 和两份合成码流到板端私有临时目录。两次独立的回放进程各送 50 帧，经 Unix socket → `a2d -source venc` → Wi-Fi WSS → Edge Worker 解码。进程关闭后检查清屏和网关仍可访问。测试结束自动清理。

实测 1280×720、10 fps、GOP 10、每段约 1.766 Mbps（含 CBR 填充）。旧版 WSS 分别为 `#11..50`、`#61..100`，优化后 WSS 和画布分别为 `#1..50`、`#51..100`，两次均零缺号，验证了 64 位 PTS、画面 4/5 的实际像素、重连和清屏。

`check_board.py 192.168.10.249 --high-replay`：合成移动色块 1920×1080、30 fps、GOP 15、5 秒、约 5.885 Mbps。旧版从 #16 开始，呈现 135/150；初版色块过小，未达到缩略图变化阈值。加大色块且优化接入后，网关、WSS 和画布均 150/150，#1–150 零缺号，明显变化 10 次，最大灰度差 224。这里的画布计数指实际绘制次数，不是物理刷新率。未复现 HDMI 试采中的中途缺帧，不能据此推断其根因、持续吞吐或桌面动态验收结果。

`--c-replay` 使用 `board-mock` 生成的 `mock-arm` 替代 Go 回放器。板端输入只有大端长度和合成 AU（约 1.764 Mbps），由模拟 VENC 分成带偏移的两个包，调用正式 `picture()` 完成复制、归还、生成 A2V1 和非阻塞发送。实机两轮各 50 帧、50 次归还，网关累计 100 帧；Edge 收到 #11–50、#61–100，段内零缺号，实际像素由高亮 4 变为 5，两次断流均清屏。测试不链接海思库，不读取设备、模型配置或真实桌面。两个回放测试都要求收到的帧号连续。

## 单独构建采集程序

`capture/` 是 Linux ARM EABI softfp 的短时试验，不随 Go 网关自动启动。SDK 对照来源：`SwimmingTiger/Hi3516a_hdmi_rtsp` 的 `Hi3516a_hdmi_rtsp/hi_sdk_50`，参考 `src/V3516A.cpp` 的 BT.1120 初始化；ADV7611 模式按 `SwimmingTiger/oraykvm` 的 `adv7611/adv7611.h` 核对。库内版本与实机一致不等于板级时序已验证。使用前确认 SDK 授权，未将 SDK 源码和固件运行库拷入本项目，不要将链接第三方静态库的二进制当作可自由再分发的产物。

在 WSL 的 `a2-web` 下，准备 LLVM/LLD 23、make 和 squashfs-tools。Makefile 对 libmpi.a 校验 SHA-256，并从本机的 1.4.2 镜像提取原生 uClibc 和依赖。已在 QEMU ARM 和 A2 上验证 `--check` 正常退出，未调用 SYS_Init。

```bash
set -eo pipefail
work=$(mktemp -d /tmp/a2build.XXXXXX)
rev=a05bb91f53143795c2f1238206ebf7f81bd66bf4
curl -fsSL "https://codeload.github.com/SwimmingTiger/Hi3516a_hdmi_rtsp/tar.gz/$rev" | tar -C "$work" -xz --strip-components=2 --wildcards '*/Hi3516a_hdmi_rtsp/hi_sdk_50/*'
make -B -C capture BUILD="$work"
```

## 媒体接口与离线测试

`a2d -source annexb` 和 `-source jpeg` 默认从 stdin 收 `[u32be 字节数][完整 AU 或 JPEG]`。`-source venc` 接收 `[A2V1 四字节 ASCII][u32be AU 字节数][u32be VENC 序号][u64be VENC PTS][Annex-B AU]`。单幅上限 2 MiB。浏览器显示的 `#` 是网关发布序号，`E` 是画面代次。`/api/caps` 的 `live` 表示最近 600 ms 内有完整帧；`seq` 和 `pts` 仅在 `venc` 有意义。WSS 头的 64 位时间字段在 `venc` 下为原始 PTS，其他源为相对服务启动的微秒数。实际 VENC 时基、排队延迟和与 AP 单调时钟的关系尚未实测，不能用于 HID 授权。

无首帧也能启动 Web。stdin EOF 后清空图像并保持 Web 服务，stdin 本身不能重开。Linux 可指定 `-media-socket /绝对路径/video.sock`，父目录须由操作者新建并设为 0700；只允许一个本地生产者，单帧读取超时 3 秒，允许采集进程退出再连接。不会自动操作设备。`status-arm -exclusive-trial` 默认保持原有 stdout 格式；`-timed` 使用 A2V1，`-media-socket` 则直接向本机 `-source venc` 网关发 A2V1。两者都仍需要下方的维护条件。

可调档的 Unix socket 生产者在首次配置及每次重配后先送 20 字节 `[A2Q1][当前档 u8][最高档 u8][14 个零]`，档位编号 0/1/2。配对网页从 `/api/caps` 获取 `quality` 和 `qualities`，用同源 `POST /api/quality {"quality":"high","epoch":1}` 请求。网关核验新鲜帧、代次、能力上限、无待确认切换及 2 秒限频，通过同一 socket 回写单字节编号。仅重建 VPSS 输出与 VENC，不重置 VI、试采总帧数或截止时间。网页不能启动采集。

H.264 首帧和重同步帧须包含 SPS/PPS/IDR。源丢帧、长间隔、参数集变化、生产者重连后以新代次恢复；同配置内 PTS 不递增终止本次输入。已配对 VENC 页面用 `/api/caps?wait=1` 等待新帧，最多 4 秒、6 个并发等待，页面隐藏时取消。网关只在同代最近 8 帧内查找不足 220 ms 的连续帧链，优先顺序补帧，否则从最近完整关键帧重同步。浏览器断流清空画布，自动重新查询编码信息和建立解码器。检测到物理信号丢失时试采会退出，需维护人员确认后重启采集。

在 Windows 项目目录中运行下列离线验证，`BUILD` 指向上文 WSL 构建目录，另需该目录下的 `emulator/usr/bin/qemu-arm` 和含原厂 `/lib` 的 `qemu-root`，以及本机 Python 的 PyAV。

```powershell
wsl make -s -C capture BUILD=/tmp/a2build.VxeFfG all board-mock
.\build.ps1 -ArmOnly
python -X utf8 -B check_frames.py --mock /tmp/a2build.VxeFfG
wsl -e /tmp/a2build.VxeFfG/emulator/usr/bin/qemu-arm ./status-arm.test '-test.v'
```

`mock.c` 不链接 libmpi；以 ARM 运行生产 `picture()` 函数，模拟两段带偏移的包、释放后缓冲失效及 9 种错误。已验证两种格式的逐字节一致性、64 位时间戳和 100 帧合成图解码（960×540，10 关键帧，9 次明显变化）。Linux Go 测试覆盖本地生产者互斥及重连，也已在 ARM QEMU 运行。**这些结果不证明 MPP 初始化或硬件采集成功。**

`check_frames.py --mock` 还运行 `lifecycle.c`；`check_capture.py 192.168.10.249 --mock` 在 A2 临时目录运行相同程序和 `status-arm.test`，再执行只读诊断。采集生命周期测试替换 SDK 和设备调用，虚拟时钟推进 60 秒、600 个四字节载荷，覆盖 20 处启动错误、11 处清理错误、拔线、模式变化、等待超时、TERM、poll 异常、接收端堵塞和关闭。仅套接字与堵塞计时使用实际内核；堵塞实测 QEMU 约 502 ms、A2 517 ms。监管器在模拟进程目录测试原厂重启等场景。无效 HDMI 模式不输出帧率。这不是持续 60 秒的硬件测试。

`check_frames.py` 不带 `--mock` 时只从二进制 stdin 消费一次 `-timed` 输出，要求 100 个连续、可立即解码且与 `--quality` 尺寸和帧率相符的帧，含初始关键帧、严格递增 PTS 和至少两次明显变化；不存图、不联网。需另查采集进程退出码和清理状态。使用二进制管道，不能把 SSH 的 stderr 混入 stdout。ARM 模拟测试另验证 100 帧内均衡 → 高清 → 省流，两次重配不重复初始化输入。

## 真实采集维护流程

1. 现场有人可恢复设备，确认允许短时中断原厂远控，准备不含隐私的 720p/1080p 逐行动态测试画面。记录原服务、守护任务、进程、GPIO 与环出状态，先安排独立回滚。**不可只杀客户端**：定时守护可能拉起它；不要运行可能刷写的 MCU helper。
2. 维护窗口由操作员协调原厂客户端及守护任务，核实采集支路开启、环出保持。`status-arm --check-idle` 只查状态；程序不切换 GPIO 或 EDID。若信号为 0×8191，先排查上游与采集使能；不得绕开检测。进程检查仅为瞬时快照，不能代替原厂服务互斥。
3. 确认 `/tmp/status-arm` 与同目录 `capture-arm` 为配套版本。`status-arm -exclusive-trial -quality high` 默认 stdout 为 100 个大端长度前缀 AU，stderr 记录序号和 PTS。监管器 20 秒发 TERM 请求清理，不保证能解除卡死的内核调用。信号丢失或媒体错误按阶段逆序释放。程序不负责恢复原厂、MIPI 旧配置或守护任务。
4. 下列命令分开运行。前者在本机内存解码，后者临时启动只读网关、模拟用户切档，均不送模型、不执行 HID。每轮结束检查 MPP 空闲。维护窗口内可继续保持原厂暂停；仅在需要对照或结束维护时按约定恢复并检查环出。

```powershell
python -X utf8 -B run_trial.py 192.168.10.249 --quality high
python -X utf8 -B check_hdmi.py 192.168.10.249 --quality eco --switch high
```

**动态试采及清理通过后**才能测试限时模式 `status-arm -exclusive-live -duration 60s -quality high -media-socket /绝对路径/video.sock`。先启动只读 `a2d -source venc` 监听同一路径。目录须为同 UID 的 0700 实体目录，不能经符号链接。限整秒 60–3600 秒，不支持输出到文件或自动重启。是否完成试采由操作员核实，程序不保存通行标记。每帧归还 VENC 缓冲再发，整帧共用约 500 ms 写预算，断流则退出。试采与限时模式共享抽象 Unix 锁及文件锁，启动前两次检查空闲，运行时每秒扫描占用；发现冲突只请求自己的子进程退出并等待清理，不杀原厂进程。快照无法排除竞争或内核阻塞。长稳、输入保护和校准仍待验证。
