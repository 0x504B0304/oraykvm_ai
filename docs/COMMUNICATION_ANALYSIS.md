# Sunlogin KVM device/server communication analysis

## Scope

The binary contains three related but distinct protocol layers:

1. The embedded Sunlogin client talks to `slapi.oray.net` / `slapi-embed.oray.net`, obtains login/P2P information, and then maintains the normal Sunlogin service connection.
2. The hardware-specific `kvm_sdk_process` talks to a configurable UDP server and tunnels a small HTTP/JSON management API. This management plane is implemented by `sunlogin_device.py`.
3. Keyboard, mouse, and H.264 desktop records travel through the Sunlogin desktop session, over a direct P2P or relay transport. The recovered application records and the local MCU link are implemented by `sunlogin_kvm_protocol.py`; the proprietary carrier below the desktop stream is not yet reconstructed.

The HTTP device-auth endpoint is visible at `sunlogin_client.c:262216-262255`. The dedicated KVM UDP state starts at `sunlogin_client.c:477577`.

## 中文速览：键鼠下行，画面上行

这里存在两条彼此独立的通信链路，不能把 KVM UDP 管理协议当成键鼠或
视频的承载协议：

```text
控制端键鼠事件
  -> Sunlogin 已认证 desktop 会话（直连 P2P 或服务器中继）
  -> desktop 应用记录：鼠标 ID 3 / 键盘 ID 4 / 字符串 ID 31
  -> 设备端事件处理器
  -> /dev/ttyAMA1，115200 8N1，AA...BB 帧
  -> MCU command 2/3/4
  -> MCU 枚举出的 USB HID 键盘/鼠标

HDMI 输入画面
  -> ADV7611 + HiSilicon VI/VPSS
  -> HiSilicon VENC 硬件 H.264 编码
  -> 00 00 00 01 开头的 Annex-B NAL
  -> desktop type 9 图像记录 + type 15 结束记录
  -> 通用 desktop stream
  -> 已认证的直连 P2P 或服务器中继
  -> 控制端解码显示
```

所以设备并不是从管理 UDP 端口直接接收“某个键被按下”。管理 UDP 只负责
设备登录、保活和 HTTP/JSON 配置隧道。实际键鼠数据由控制端生成，经已经建立
的 `desktop` 插件会话到达设备；设备将 Windows VK/鼠标动作翻译成 MCU 协议，
最终由 MCU 作为 USB HID 注入被控电脑。视频方向相反，原始 HDMI 帧不上传，
设备只上传 VENC 输出的 H.264 NAL。

当前静态分析已经恢复到 desktop stream writer 的完整应用层字节，以及 UART
上的完整 MCU 字节。尚未恢复的是 desktop writer 下面的会话索引、认证、密钥
派生、P2P/中继分包和加密，因此本地模拟器可精确复现这两个边界，但不能仅凭
这些代码冒充一个真实线上 Sunlogin desktop 会话。

## Device identity and startup

- The serial number comes from `oraykvm_sn -n` and is parsed as a decimal 64-bit value (`481886-481898`).
- The logical session/device ID is `SN | 0x0100000000000000` (`477600-477601`).
- The Ethernet MAC comes from `/sys/class/net/eth0/address` (`481902-481960`).
- The target comes from `oraykvm.sdk.svr_ip` and `oraykvm.sdk.svr_port` (`481964-482009`).
- A random 32-byte AES key is generated during crypto initialization (`491561-491639`).
- The local HTTP route includes `MD5("iot_kvm_<SN>")` (`477613-477636`).

## UDP packet format

All integer fields are network byte order.

### Outer header (16 bytes)

| Offset | Size | Meaning |
|---:|---:|---|
| 0 | 1 | protocol version, always `1` |
| 1 | 1 | crypto: `0` none, `1` AES, `2` RSA |
| 2 | 2 | plaintext inner-packet length |
| 4 | 4 | message ID |
| 8 | 8 | low 56 bits of session/device ID |

Construction and parsing are at `491679-491744` and `491773-491861`.

### Inner packet

| Offset | Size | Meaning |
|---:|---:|---|
| 0 | 2 | CRC-16/CCITT over bytes 2..end, initial value `1` |
| 2 | 2 | message type |
| 4 | 4 | message ID |
| 8 | 4 | assigned client ID (`0` before login) |
| 12 | variable | repeated `tag:u16, length:u16, value` TLVs |

Every new message includes TLV `255`, length 8, containing the full 64-bit session ID (`489150-489189`). The CRC table begins with `0x0000, 0x1021, 0x2042...` (`20962-20979`), confirming CRC-16/CCITT.

## Cryptography

- Login request: RSA PKCS#1 v1.5 with the embedded 4096-bit public key (`491610-491639`, `491723-491744`).
- Normal traffic: AES-256-ECB. The 32-byte key is expanded as AES-256 and each block is encrypted independently (`491694-491715`, AES implementation at `575865-576317`).
- Padding: PKCS#7 style; a complete padding block is added even for aligned plaintext (`491697-491715`).

ECB is weak by modern standards, but the simulator reproduces the CTF target rather than redesigning it.

## State machine

1. Create UDP socket and begin asynchronous receive (`491452-491507`).
2. Send login message type `2`, retrying after 10 seconds (`478359-478373`).
3. Login TLVs are:
   - tag 0: uint32 zero
   - tag 5: random 32-byte AES key
   - tag 6: uint16 `0x66` (KVM device class)
   - tag 7: 6-byte Ethernet MAC
   - tag 8: uint32 platform ID 1/2/3

   Evidence: `478185-478203`.
4. A successful login response is type `2`, tag 1 is zero, and tag 2 supplies the nonzero client ID (`478380-478449`).
5. Send AES keepalive type `4` every 30 seconds; wait 10 seconds for its response (`478030-478046`, `478670-478680`). After three timeouts, return to login (`477401-477461`).
6. Business traffic uses type `5`, TLV 3. The payload is a tunneled HTTP request/response (`477370-477384`, `477986-477994`).

Device-originated message IDs start at `0x80000000` and increment (`25012`, `478560-478572`). Server pushes use the other half of the ID space, and a response preserves the request ID.

## Tunneled management API

The tunneled HTTP body is JSON and dispatches on `api` (`481807-481878`). Observed handlers include:

- `get_info`: `ifconfig`, `cpuinfo`, `meminfo`, `h264enc`, `transmit`, `addons`, `version`, `server` (`481063-481109`).
- `set_info`: H.264/display and server settings (`492138-492268`).
- `get_help`: `reboot` and `restart` (`492278-492368`).

The original validates the HTTP `Authorization` header against `oraykvm.base.passwd` (`481667-481689`). The simulator optionally checks `--authorization`, but deliberately never executes reboot/restart or changes host settings.

## Desktop input plane

The keyboard and mouse handlers receive already-decoded desktop message bodies.
The handler functions expose their numeric Sunlogin message IDs indirectly via
16-byte descriptors in the ELF data section. `sub_1C93BC` returns descriptor
`0x3FC514`; an ELF dump shows mouse handler `sub_1C9CB4` registered as mode-1
message `3`, keyboard handler `sub_1C93D4` as mode-1 message `4`, and key-string
handler `sub_1C94A8` as mode-1 message `31`. The mode-1 parser at
`339286-339334` removes an eight-byte record header before invoking the handler:

```text
body_length:u32le | message_id:u8 | zero[3] | body
```

Therefore a complete `A` key-down desktop record is confirmed as:

```text
04 00 00 00  04 00 00 00  41 00 00 00
```

The extended descriptor table also identifies `ID_MOUSEMOVE_RELATIVE` as major
type `0xF2`, subtype `0x4A`, and `ID_MOUSE_PS_RELATIVE` as major type `0xF2`,
subtype `0x4C`. Their handler addresses in the ELF are `sub_1BD25C` and
`sub_1BD2E4` respectively.

Mode-2 records have a second length/type pair:

```text
outer_length:u32le | 0xF2 | zero[3] |
body_length:u32le  | subtype | zero[3] | body
```

`outer_length` is `body_length + 8`. The Python simulator implements this as
`DesktopExtendedRecord` and can change relative mode from a complete record.

### Keyboard event body

`sub_1C93D4` (`342953-342995`) requires more than three bytes and reads:

| Offset | Size | Meaning | Confidence |
|---:|---:|---|---|
| 0 | 1 | Windows Virtual-Key code | confirmed |
| 1 | 1 | unused by this handler | confirmed; semantic name unknown |
| 2 | 2 | little-endian event mask | confirmed |

`mask & 1 == 0` selects the key-down vtable entry and `mask & 1 == 1`
selects key-up. The remaining mask bits are passed onward, but the hardware KVM
handlers do not visibly use them (`342973-342981`).

The key handlers convert VK values to USB HID keyboard-page usages using the
lookup table initialized at `344421-347459`. Examples confirmed directly from
the table include `A -> 0x04`, `Z -> 0x1D`, `1 -> 0x1E`, `0 -> 0x27`,
`F1 -> 0x3A`, `F12 -> 0x45`, Escape `-> 0x29`, Delete `-> 0x4C`, and
Up `-> 0x52`.

The state at object offsets 48-54 is the standard boot-keyboard state:

| Byte/bit | Meaning |
|---|---|
| modifier bit 0 | left Ctrl |
| modifier bit 1 | left Shift |
| modifier bit 2 | left Alt |
| modifier bit 3 | left GUI |
| modifier bit 4 | right Ctrl |
| modifier bit 5 | right Shift |
| modifier bit 6 | right Alt |
| modifier bit 7 | right GUI |
| following 6 bytes | simultaneous non-modifier HID usages |

Modifier updates and six-key insertion are at `347492-347629`; removal is at
`344132-344245`. Command 3 then sends exactly seven payload bytes to the MCU
(`355696-355727`):

```text
modifier | usage1 | usage2 | usage3 | usage4 | usage5 | usage6
```

The MCU most likely inserts the reserved byte required by the standard 8-byte
USB boot-keyboard report. That last step is inferred because the MCU firmware is
not part of this C file.

### Key-string event

Message ID `31` uses a separate body (`342998-343207`):

```text
code_unit_count:u32le | UTF-16LE code units[count]
```

The device converts the low-byte ASCII representation to HID usages. Each
supported character produces command 3 with one usage, immediately followed by
command 3 with seven zero bytes. Uppercase letters and shifted punctuation use
modifier `0x20`, which is right Shift in the HID modifier byte
(`343528-343693`). `KeyStringEvent` and the `text` simulator command implement
this press/release expansion; non-ASCII characters are skipped because this C
path has no corresponding HID layout conversion.

### Mouse event body

`sub_1C9CB4` (`343371-343442`) requires eight bytes and reads:

| Offset | Size | Meaning | Confidence |
|---:|---:|---|---|
| 0 | 1 | action | confirmed |
| 1 | 1 | unused by this handler | confirmed; semantic name unknown |
| 2 | 1 | signed wheel direction/sign | confirmed; magnitude semantics unknown |
| 3 | 1 | unused by this handler | confirmed; semantic name unknown |
| 4 | 2 | signed little-endian x | confirmed |
| 6 | 2 | signed little-endian y | confirmed |

Action values are:

| Value | Action |
|---:|---|
| 1 | move |
| 2 / 3 / 4 | left down / up / double-click |
| 5 / 6 / 7 | right down / up / double-click |
| 8 / 9 / 10 | middle down / up / double-click |
| 11 | wheel |

Each double-click expands into down, up, down, up with 5 ms / 10 ms sleeps
between callbacks (`343308-343367`). The offline simulator preserves the four
reports but omits wall-clock sleeps.

Absolute mode scales normalized input by the configured dimensions and
`0x7FFF`, then sends MCU command 2 (`343703-343740`). Relative mode computes
deltas, accumulates values below its configured threshold, and suppresses a
report while both deltas are under the threshold and button state is unchanged;
it sends command 4 (`347942-348002`). Both commands use this eight-byte payload:

```text
x_or_dx:i16le | y_or_dy:i16le | left:u8 | right:u8 | middle:u8 | wheel:i8
```

The desktop parser accepts those mouse-mode configuration messages at
`335262-335305`. `ID_MOUSEMOVE_RELATIVE` reads a boolean at complete-record
offset 16; `ID_MOUSE_PS_RELATIVE` reads three dwords at offsets 16, 20, and 24.
The latter calls `sub_1C9F10` (`343491-343507`): dword 0 is preserved as a
32-bit context field, while dwords 1 and 2 are normalized x/y values scaled by
the configured width and height to initialize the relative-coordinate base.

## MCU UART plane

The hardware port is `/dev/ttyAMA1`, configured nonblocking at 115200 8N1
(`355893`, `361160-361186`). The logical, pre-escape frame recovered from
`sub_1E3498` (`361518-362012`) is:

```text
AA
length:u16le       # payload length + 6
sequence:u16le
checksum:u16le
command:u8
payload
BB
```

The checksum is:

```text
(command + sum(payload) + 0xBB) & 0xFFFF
```

Length and sequence are not included. Bytes between the delimiters are escaped:

```text
AA -> CC 02
CC -> CC 01
```

The parser at `362017-362263` independently confirms the field order, escape
mapping, length rule, and checksum. Known commands are handshake 1, absolute
mouse 2, keyboard 3, and relative mouse 4. Input commands wait up to 1000 ms
for an MCU reply; the startup handshake waits 4000 ms.

## HDMI capture and H.264 desktop plane

The video path recovered from the binary is:

```text
/dev/adv7611 HDMI receiver
  -> HiSilicon VI/VPSS
  -> HiSilicon VENC hardware encoder
  -> four-byte-start-code Annex-B H.264 NALs
  -> Sunlogin desktop image records
  -> generic desktop stream writer
  -> proprietary direct-P2P or relay carrier
```

The receiver path is visible at `354337`. The encoder uses
`HI_MPI_VENC_GetFd`, `HI_MPI_VENC_Query`, `HI_MPI_VENC_GetStream`, and
`HI_MPI_VENC_ReleaseStream` (`354215-354273`, `359172+`). The frame loop is
capped at approximately 25 fps (`337619-337633`).

NAL inspection uses `buffer[4] & 0x1F`, proving that the NAL header follows a
four-byte `00 00 00 01` Annex-B start code. Initialization expects SPS type 7,
PPS type 8, SEI type 6, and IDR type 5 (`349763-349828`). SEI is explicitly
not sent, and the SPS is parsed to recover width and height (`349829-349852`).

### Desktop image record

`sub_1BF294` sends from internal buffer offset 60 (`336142-336179`). Relative to
that transmitted pointer, each image record is:

| Offset | Size | Value/meaning | Confidence |
|---:|---:|---|---|
| 0 | 4 | total record size minus 8 | confirmed |
| 4 | 1 | `1` | confirmed; channel/category label inferred |
| 5 | 3 | zero | confirmed |
| 8 | 4 | total record size minus 20 | confirmed |
| 12 | 1 | `9`, image message | value confirmed; name strongly inferred |
| 13 | 3 | zero | confirmed |
| 16 | 2 | x = 0 | confirmed |
| 18 | 2 | y = 0 | confirmed |
| 20 | 2 | width | confirmed |
| 22 | 2 | height | confirmed |
| 24 | 4 | `0x00007FFF` | confirmed; exact SDK name unknown |
| 28 | 4 | width | confirmed |
| 32 | 4 | height | confirmed |
| 36 | 4 | `32` | confirmed; H.264 codec/type meaning inferred |
| 40 | 2 | sequence/frame field | width/value confirmed; exact SDK name unknown |
| 42 | 1 | zero flag | confirmed; exact SDK name unknown |
| 43 | 1 | reserved | inferred from alignment/use |
| 44 | N | unchanged Annex-B H.264 NAL | confirmed |

The header is populated at `336195-336212` and `350237-350257`. If the NAL is
`N` bytes, the complete image record is `44 + N` bytes, the value at offset 0
is `N + 36`, and the value at offset 8 is `N + 24`.

Every image record is followed by the 16-byte record built at `336108-336138`:

```text
08 00 00 00  01 00 00 00  00 00 00 00  0F 00 00 00
```

The value 15 strongly indicates image/update completion, but its official SDK
name is not present. The first stream write concatenates SPS, PPS, IDR, and the
current frame, each followed by its own type-15 record (`336336-336575`). Later
writes contain one current image record and one type-15 record (`336265-336305`,
`337689-337705`).

## Recovered boundary and unresolved carrier

Static analysis now proves the complete payload entering the desktop stream
writer and the complete payload entering the MCU UART. It does not yet prove:

- the runtime-assigned desktop plugin session/index used by a particular login;
- the P2P/relay packet header below the desktop writer;
- desktop-session authentication, key derivation, or transport encryption;
- which live sessions choose direct P2P versus relay.

Consequently `sunlogin_kvm_protocol.py` is an offline application/MCU protocol
simulator, not a claim of full interoperability with a live Sunlogin P2P server.
Recovering that final carrier requires correlating a hook at the desktop write
call (`336170-336172`) with a real session packet capture.

### MultiChannel direct/relay handoff

Further tracing reaches `MultiChannelStream.cpp` (`246650-248603`). The desktop
plugin writes through a generic stream, and `MultiChannelStream` binds both a
forward/relay stream and a P2P stream. Its P2P state values are confirmed by the
branches as 0 unconnected, 1 handshake, and 2 connected. Reads and writes made
during state 1 are queued.

When a P2P stream is bound, the device sends a 12-byte native little-endian
handshake (`248335-248363`):

```text
0x0000000C:u32le | local_bytes_read:u32le | local_bytes_written:u32le
```

The peer sends the same structure. The receiver asserts a 12-byte buffer,
stores the peer read/write counters, and enters connected state
(`248539-248601`). The counters allow traffic to move between relay and P2P
without replaying or dropping the already-consumed prefix. This handshake is
implemented by `MultiChannelHandshake` in the Python module.

The allowed plugin list explicitly contains `desktop` alongside `common`,
`desktopmonitor`, `security`, and `forward` (`209698-209747`). This identifies
the logical plugin name, but its numeric session/index is assigned at runtime.

## Running the simulator

Generate and inspect a deterministic login packet without network access:

```powershell
py -3 .\sunlogin_device.py --sn 123456789012 --mac 02:00:00:00:00:01 `
  --aes-key 000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f `
  --dry-run
```

Run against a CTF UDP endpoint:

```powershell
py -3 .\sunlogin_device.py --server 127.0.0.1 --port 9000 `
  --sn 123456789012 --mac 02:00:00:00:00:01 -v
```

Run offline verification:

```powershell
py -3 -m unittest -v .\test_sunlogin_device.py .\test_sunlogin_kvm_protocol.py
```

Generate a local `A` key-down desktop body and its escaped MCU UART frame:

```powershell
py -3 .\sunlogin_kvm_protocol.py keyboard --vk 0x41
```

Expand a complete UTF-16 key-string record into MCU press/release frames:

```powershell
py -3 .\sunlogin_kvm_protocol.py text "Admin!"
```

Generate an absolute left-button event at normalized coordinates:

```powershell
py -3 .\sunlogin_kvm_protocol.py mouse --action 2 --x 16384 --y 8192 `
  --width 1920 --height 1080
```

Wrap a four-byte-start-code Annex-B NAL in an image record plus type-15 end
record:

```powershell
py -3 .\sunlogin_kvm_protocol.py video --nal .\frame.h264 `
  --width 1920 --height 1080 --sequence 1 --output .\desktop-record.bin
```
