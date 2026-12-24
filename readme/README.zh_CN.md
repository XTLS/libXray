# libXray

这是一个 [Xray-core](https://github.com/XTLS/Xray-core) 的包装器，用于改善客户端的开发体验。

# 注意

1. 本仓库维护人员很少。如果你不是报告 bug 或发起 PR，你的问题将被忽略。
2. 本仓库不保证 API 稳定，你需要自行适配。
3. 本仓库仅与 Xray-core 最新的发布版本保持兼容。

# 功能

## build

编译脚本。建议始终使用该脚本编译 libXray。我们不解答使用其他编译方式引起的问题。

依赖 git 和 go。

默认情况下，编译脚本不会 clone [Xray-core](https://github.com/XTLS/Xray-core)，而是通过 Go modules 的 pseudo-version 将 Xray-core 固定到发布版本 `v26.12.22`。
传入可选参数 `local` 时，会通过 Go module `replace` 改用已有的本地仓库 `../Xray-core`。

### 使用方式

```shell
python3 build/main.py android
python3 build/main.py android local
python3 build/main.py apple gomobile
python3 build/main.py apple go
python3 build/main.py apple gomobile local
python3 build/main.py apple go local
python3 build/main.py linux
python3 build/main.py linux local
python3 build/main.py windows
python3 build/main.py windows local
```

默认会为 `go.mod` 和 `go.sum` 保存快照，并在构建成功或失败后恢复。
传入 `--no-snapshot` 可跳过快照和恢复；初始化 Go 依赖前会先删除现有的
`go.mod` 和 `go.sum`，再重新初始化模块，即使构建失败也会保留重新生成的文件。
所有构建目标均支持此参数，可以与 `local` 组合使用，顺序不限：

```shell
python3 build/main.py android --no-snapshot
python3 build/main.py apple go local --no-snapshot
```

gomobile 默认解析 `latest`，
也可通过环境变量 `LIBXRAY_GOMOBILE_VERSION` 指定 Go 模块版本；`gomobile` 与
`gobind` 使用同一个解析版本。

设置 `LIBXRAY_ANDROID_API` 可提高 Android API 级别（默认 21），该值也是 AAR 的
`minSdkVersion`。此时库的重定位占用空间更小：不低于 23 时为压缩格式
（`--pack-dyn-relocs=android`），不低于 28 时为 RELR（`DT_ANDROID_RELR`）。

Linux 和 Windows 构建还会生成 `bin/xray` 或 `bin/xray.exe`。该会话 Core
可保护 Go DNS 查询不被 VPN 路由重新捕获，并接受以下命令：

```shell
xray run -config <xray.json> [-set-dns=true|false] [-dns <IP:port>] [-error-file <路径>]
```

默认启用 `-set-dns=true`。传入 Xray JSON 文件和包含端口的 DNS IP 地址后，
Core 自动选择 VPN 出口。Linux 的每个新进程 DNS socket 都跟随原生 TUN 拨号控制器。
带 SOCKS 入站的 Windows 系统 VPN 在 Core 启动时分别为 IPv4、IPv6 选择综合 metric 最低的可用默认路由。出站和进程 DNS socket 使用各自地址族的出口。候选网卡包括硬件网卡和 Hyper-V 登记的宿主机以太网端口。

```shell
xray run -config xray.json -dns 8.8.8.8:53
```

Windows 原生 TUN 或本地代理可使用 `-set-dns=false`，将解析器和出口交给 Xray 与操作系统。
此时 `-dns` 可省略，传入的值会被忽略。Core 的 DNS、TUN 路由和 WFP 策略由 Xray JSON 配置决定。

```shell
xray run -set-dns=false -config xray.json
```

可选的 `-error-file` 将命令失败时打印到 stderr 的原始错误同时写入 UTF-8 文件，
随后退出。运行前清空文件，成功时保持为空；父目录必须已经存在。通过提权启动 Core
的调用方应先以自身账号创建文件，以保留读取权限。该文件仅用于返回错误，不是
Xray 的 access/error 日志配置，也不增加额外的预校验。使用此参数的 App 必须同时
打包支持该参数的新版桌面 Core。

> [!WARNING]
> **每个进程只能使用一个 Go runtime。** Go 不支持在同一进程中加载多个独立构建的
> Go runtime。libXray 的所有原生产物都会嵌入 Go runtime，无论它们通过 cgo 还是
> gomobile 生成。不要在同一个可执行文件或进程中同时加载 libXray 与另一个独立构建的
> Go、cgo 或 gomobile 库，否则可能在构建、链接或加载阶段失败，也可能在应用代码执行前
> 的 runtime 初始化阶段崩溃。
> 如果同一进程需要多个库中的 Go package，应将这些 package 放入同一次 Go build 或
> `gomobile bind` 并生成一个原生产物，使其共享一个 runtime。仅重新打包或合并已经独立
> 构建的 framework、archive、AAR、shared library 或 DLL 并不能解决问题。不同的操作系统
> 进程可以各自加载一个 Go runtime，因此需要分别对每个进程遵守这一限制。参见
> [Go #18976](https://github.com/golang/go/issues/18976#issuecomment-308505600)、
> [golang/go#15956](https://github.com/golang/go/issues/15956#issuecomment-373709423)
> 和 [libXray #116](https://github.com/XTLS/libXray/issues/116)。

### Android

使用 [gomobile](https://github.com/golang/mobile) 。

### iOS && macOS

#### 1. 使用 gomobile

需要 “iOS Simulator Runtime”。

这是常规场景下的最佳选择；与其他基于 Go 的库同时集成时，仍须遵守上方跨平台的
单 runtime 限制。

支持 iOS，iOSSimulator，macOS，macCatalyst。

但无法设置最低 macOS 版本，编译时会引起一些警告。而且不支持 tvOS。

#### 2. 使用 cgo

需要 “iOS Simulator Runtime” 和 “tvOS Simulator Runtime”。

支持更多编译选项，输出 c 头文件。

当你使用 ffi 进行集成时，这种方式将十分有效。如与 swift，kotlin，dart 进行集成。

支持 iOS，iOSSimulator，macOS，tvOS。

产物 `LibXray.xcframework` 包含 **module.modulemap**。当使用 Swift 时，
可通过 `LibXray` 模块导入。

### Linux

依赖 gcc 和 g++ 。

### Windows

依赖 `PATH` 中的 gcc 和 g++。

支持原生 amd64 和 arm64 构建。Release workflow 会在对应架构的 GitHub
Windows runner 上分别构建产物。

## API

libXray 只暴露一个结构化入口：

```go
func Invoke(requestJSON string) string
```

C 导出为：

```c
char* CGoInvoke(char* requestJSON);
void CGoFree(char* value);
```

`CGoInvoke` 会分配返回值。调用方必须使用 `CGoFree` 释放每个非空返回值，
不要直接使用平台分配器释放。

请求是 JSON 对象：

```json
{
  "apiVersion": 3,
  "method": "runXray",
  "payload": {
    "xrayJson": "{\"outbounds\":[...]}"
  }
}
```

响应是 JSON 对象：

```json
{
  "success": true,
  "data": {},
  "error": ""
}
```

设计决定：

1. Invoke 只接受 `apiVersion: 3`，API 版本固定为 3。合同变更在该版本内同步消费方与接入文档。Xray 配置通过 `xrayJson` 传递 UTF-8 JSON 文本；libXray 不读取配置文件路径。
2. 顶层 `env` 字段会被忽略且不会生效。Xray-core 运行时环境项应写入 Xray 配置根 `env` 对象。
3. `SetTunFd` 已删除。如果 fd 只能在运行时获得，请在调用 `runXray` 前把 `xray.tun.fd` 写入 Xray 配置根 `env` 对象。
4. `countGeoData` 不依赖 Xray 配置，因此通过 method payload 的 `datDir` 传入数据目录。
5. 完整的 UTF-8 编码 Invoke 请求和响应 JSON 包体限制为 16 MiB。任一方向超过限制时，Invoke 将返回 `success: false`、`data: null` 和对应的大小限制错误。
6. `convertShareLinksToXrayJson` 支持分享链接（`vless://`、标准及传统 Base64 JSON `vmess://`、`trojan://`、SIP002/传统全量 Base64/插件 `ss://`、`socks://`/`socks5://`、`hysteria2://`/`hy2://`、`wireguard://`/`wg://`）、SIP008 JSON、`wg-quick` INI 配置以及 Xray JSON `outbounds`（包含 `http` 出站，自动将单元素旧版 `vnext[0]`/`servers[0]` 规范化为 v26 扁平 `settings`、提升并移除 `headers.Host`，且在 Hysteria2 及 XHTTP `downloadSettings` 等所有位置忽略 `allowInsecure`/`insecure`），并使用当前 Xray-core 配置构建器校验每个已解析的 outbound。无效 outbound 会被忽略；如果没有剩余的有效 outbound，该方法返回失败。校验不会创建或启动 Xray instance。Xray JSON 输入仅作为节点来源，只保留根级 `outbounds`，忽略其他根字段。响应仅包含 libXray 分享出站支持的字段，不支持的字段和生成的空字段会被省略；FinalMask mask `settings` 保持原始 JSON 不变，XHTTP `extra` 除规整其中的旧版不兼容字段（如将 `headers.Host` 提升到外层 `host`，以及清理嵌套 `downloadSettings` 中的 `allowInsecure`、`fp=none`、`gun`）外保持原有 JSON 内容不变。每次成功响应仅包含投影后的 `outbounds` 列表。可选的 `age.secretKey` 会在现有解析流程前于内存中解密官方 age ASCII armor；明文输入保持原有行为。
7. Xray-core 的系统拨号 DNS client 和 outbound manager 属于进程级状态。`pingBatch`、`testXray` 及对应导出的 Go 入口均取得受管理生命周期锁，在加载/构建配置前拒绝同进程已运行的 `runXray` instance。批量测速在全部 worker 和临时核心关闭后才释放锁，这些操作也彼此串行。由管理 API 之外创建的 instance 不在检测或恢复范围内；可能与它们重叠的调用仍须使用独立进程。
8. `decodeSubscriptionText` 在可选的 Age 解密后返回完整明文，不解析订阅格式、不投影 outbound、不构造 Xray instance；分类和配置校验由调用方负责。

支持的 method：

```text
getFreePorts
decodeSubscriptionText
convertShareLinksToXrayJson
convertXrayJsonToShareLinks
generateAgeKeyPair
countGeoData
pingBatch
testXray
runXray
stopXray
xrayVersion
getXrayState
getWindowsVpnUplink
resetConnections
```

Windows 的 `getWindowsVpnUplink` 接受空 payload，返回 `{"fingerprint":"..."}`。IPv4 或 IPv6 的 VPN 出口变化都会反映在指纹中。两个地址族都没有可用默认路由时返回空字符串，其它平台返回不支持错误。

`resetConnections` 关闭出站 TCP 连接，让使用这些连接的传输层重新拨号，例如设备网络变化后。它需要连接跟踪：在 `runXray` 前于 Xray 配置根 `env` 对象写入 `"libxray.conntrack": "true"`。这次启动会把 Xray-core 进程级系统拨号器替换为记录 TCP 连接的拨号器，连接本身不被包装，拨号控制器仍然生效。从这次启动起（包括启动过程中），Xray-core 的 `RegisterDialerController` 仍会添加控制器但返回错误。设置了 `autoOutboundsInterface` 的 Xray-core TUN 入站会忽略该错误，其控制器仍然生效；但 Windows 上的 `dns.SetDNS` 会因该错误失败。只应在自身代码于首次 `runXray` 后不再注册控制器的宿主上开启跟踪。跟踪此后在整个进程内保持开启。应在进程第一次 `runXray` 时、同一进程的任何 `testXray` 或 `pingBatch` 之前开启：Xray-core 替换拨号器时不与进行中的拨号同步，拨号 goroutine 可能比其实例存活更久，例如用 `stopXray` 停止的实例、已结束的批量测速，或 `testXray` 之后 VLESS reverse 监视任务留下的 goroutine。未开启时，该方法返回未启用错误。

payload `{"keepLocalAddrs":["192.0.2.10","2001:db8::10"]}` 保留本地地址在列表中的连接；空 payload 关闭全部已跟踪连接。回环连接始终保留。连接以 `SO_LINGER` 0 关闭，正在进行的 TCP 拨号会被取消并重试一次。UDP 不被跟踪。成功时 `data` 包含三个计数：`closed` 为已关闭的跟踪连接数，`kept` 为保留的跟踪连接数，`canceled` 为被取消的拨号数，例如 `{"closed":2,"kept":0,"canceled":0}`。

## controller

用于解决 Android 上 socket protect 问题。

### DNS 解析器

Windows 和 Linux 的 Go 调用方可在启动 Xray 前调用 `dns.SetDNS(server)`，停止后调用 `dns.ResetDNS()`。Windows 会安装与桌面 Core 相同的自动绑卡逻辑，只有 SOCKS 入站时也可直接使用。Linux 的 DNS socket 使用 Xray 的 TUN 入站注册的控制器。

Android VPN 运行时可能会向 Go 解析器提供回环 DNS 地址。请在调用
`runXray` 前调用 `SetDNS`，让 Go 使用 VPN 配置指定的 DNS，并通过
`protectFd` 将 DNS socket 排除在 VPN 隧道外。DNS 必须是包含端口的 IP
地址，例如 `8.8.8.8:53` 或 `[2001:4860:4860::8888]:53`。

Xray 停止后调用 `ResetDNS`。以下 Android 接口会修改 Go 进程级默认解析器。

```java
LibXray.setDNS(controller, "8.8.8.8:53");
LibXray.invoke(runXrayRequest);

// 稍后停止 Core 时：
LibXray.invoke(stopXrayRequest);
LibXray.resetDNS();
```

### Android TUN 流量准入

`setTunFlowAdmission` 为进入 TUN 的流量设置 `TunFlowAdmission` 回调，传入 `null` 可清除。回调会在后续 `runXray` 启动 Core 之前自动挂载到每个 TUN 入站处理器，若已有受管实例正在运行也会立即生效。

新的 TCP 或 UDP 流量进入 TUN 时，`admit` 会在路由分发前收到协议（`"tcp"` 或 `"udp"`）及数值形式的源/目标 IP 和端口。返回 `false` 会在路由与 DNS 分发前关闭该连接，避免产生出站流量。调用方负责查询 Android 套接字归属并执行策略，启动 Core 仍使用标准 `invoke` 调用。

```java
TunFlowAdmission admission = new TunFlowAdmission() {
    @Override
    public boolean admit(String network, String srcIP, long srcPort,
                         String destIP, long destPort) {
        return true; // 返回 false 可在路由前直接关闭该连接
    }
};
LibXray.setTunFlowAdmission(admission);
LibXray.invoke(runXrayRequest);

// 稍后清除时：
LibXray.setTunFlowAdmission(null);
```

## geo

### count

读取 geo 文件，并对分类和规则进行计数。

## main

下载 geosite.dat 和 geoip.dat，并进行计数。

## memory

仅在 iOS 下执行，每秒发起一次 gc。可缓解 iOS 上内存压力。

## nodep

### file

写入数据到文件。

### measure

对 Xray 配置进行测速。

### port

`getFreePorts` 返回 localhost 上互不重复的空闲 TCP 端口。payload 支持
`count` 和可选的 `excludePorts`，用于避开调用方预留的固定端口：

```json
{
  "apiVersion": 3,
  "method": "getFreePorts",
  "payload": {"count": 2, "excludePorts": [18587, 9000]}
}
```

响应保持现有的 `data.ports` 整数数组。省略 `excludePorts` 或传空列表表示不排除端口，
重复值不影响结果。排除端口必须在 1–65535 之间；数量为负数或超过可用范围时报错，
数量为 0 时不返回端口。Go 入口为 `nodep.GetFreePorts(count int, excludePorts []int)`，
不排除端口时传入 `nil`。

选择期间保持监听，避免返回重复端口或反复选中同一个排除端口；返回前关闭全部监听，
失败时也会关闭。因此结果仅为候选端口，不构成预留，调用方绑定前仍可能被其他进程占用。
仅检查 TCP，不检查 UDP。

## share

libXray 使用 `tag` 存储节点名称。`sendThrough` 保留 Xray 原生语义，用于指定本地绑定地址。

### generate_share

按照 [Xray-core 讨论 #716](https://github.com/XTLS/Xray-core/discussions/716)
将 Xray JSON 转换为 VMessAEAD / VLESS 分享链接，同时支持 Hysteria2、WireGuard（`wireguard://`）、SS、SOCKS 和 Trojan。
VMess 始终生成 AEAD URI，不生成旧版二维码格式。

没有对应分享格式或包含无法无损表达配置的 outbound（如 WireGuard 的 `noKernelTun` 或自定义 `allowedIPs`）会被跳过；无法生成任何分享链接时返回失败。

### parse_share

将 VMess（标准 AEAD URI 及旧版 `vmess://Base64(JSON)` 二维码链接）、VLESS、Hysteria2（`hysteria2://`、`hy2://`）、Shadowsocks（`ss://` SIP002、传统全量 Base64、SIP002 `obfs-local`/`simple-obfs` 与 `v2ray-plugin` 插件及 SIP008 JSON）、SOCKS（`socks://`、`socks5://`、明文/Base64/旧版格式）、Trojan 以及 WireGuard（`wireguard://`、`wg://`、`wg-quick` INI）解析为 Xray JSON。

保留 Xray JSON 节点输入（含 `http` 出站）以及 Base64 / Age 订阅包装。单元素旧版 `settings.vnext[0]` 与 `settings.servers[0]` 自动规范化为 Xray-core v26 扁平 `settings`（多元素数组仍拒绝）；剥离 `allowInsecure`（含 XHTTP 嵌套 `downloadSettings`）以维持严格 TLS 校验；自动将 `wsSettings`/`httpupgradeSettings`/`xhttpSettings` 中的 `headers.Host` 提升到 `host` 并移除 `headers` 中的 `Host`；支持 `type=gun` → `grpc`、`fp=none` 清空以及 `peer=` 作为 SNI 别名。不支持 Clash/Mihomo 配置。

Hysteria2 接受 `hysteria2://` 和 `hy2://`，遵循
[官方 URI 格式](https://v2.hysteria.network/docs/developers/URI-Scheme/)：支持可选认证、
默认端口 443、IPv6、SNI、Salamander 混淆、多端口 authority 与名称 fragment。
导出统一使用 `hysteria2://`。端口跳跃映射到 Core 的 `finalmask.udp`，同时启用本地与
远端定时跳跃，默认 30 秒，`hop-interval` 至少为 5 秒。兼容 `ports` / `mport` 查询参数，
导出时转为 authority 中的多端口。旧 `up` / `down` 仅导入为客户端 QUIC 调优，不导出。

TLS 必须开启。与 VLESS/Trojan 保持一致，忽略 `insecure` / `allowInsecure` 查询参数
（始终维持严格 TLS 证书校验），重复查询参数按首个值生效；仍拒绝 `pinSHA256`，
因为当前 Core 无法等价表达 Hysteria 叶子证书固定语义。显式 Xray 扩展 `fp`、`alpn`、
`ech`、`pcs`、`vcn` 保留 Xray 原有语义。无法表达的 TLS 或 mask 设置拒绝导出，
不静默丢弃安全或混淆配置。客户端 QUIC 调优不属于 URI。不支持 Realm 或 Gecko。
端口跳跃需要直接 UDP socket；本次恢复不增加链式代理上的跳跃支持。

VMessAEAD / VLESS 的字段映射遵循
[Xray 分享链接提案](https://github.com/XTLS/Xray-core/discussions/716)，
以当前内置 Core 支持的能力为限：

- 双向保留 mKCP 的 `mtu` 和 `tti`。省略时使用 Core 默认值，数值范围由
  Core 校验。不导入或导出旧版 KCP 的 `seed` 和 `headerType`。
- XHTTP `extra` 保留其 JSON 内容与嵌套配置，并同步规整其中的旧版不兼容字段（将
  `headers.Host` 提升至外层 `host`，并清理嵌套 `downloadSettings` 中的
  `allowInsecure`、`fp=none`、`gun`）。`fm` 保留 FinalMask 掩饰配置和全部 Core
  支持的 `quicParams` 字段。
- 保留 TLS 的 `ech`、`pcs`、`vcn`，REALITY 的 `pbk`、`sid`、`pqv`、`spx`，
  以及 `sni`、`fp` 和 TLS `alpn`。标准 VMessAEAD / VLESS URI 省略 `sni` 时
  使用远端主机，不使用 WebSocket 的 HTTP host；旧版 `vmess://Base64(JSON)` 链接
  省略 `sni` 时，对于 `raw`/`tcp`、`ws`、`httpupgrade`、`xhttp`、`grpc` 会先回退到
  `host` 中逗号分隔的首个主机名，再回退到 `add`。
- 从原生配置导出时保留传输别名对应的配置。RAW/TCP 链接使用 `type=tcp`，
  查询参数中的空格使用百分号编码。
- gRPC 支持 `gun` 和 `multi`。当前内置 Core 不支持 `guna` 模式以及
  已移除的 HTTP/QUIC 传输，不会将其静默替换成其他模式。

#### 解析结果

`convertShareLinksToXrayJson` 只有一种响应结构。payload 包含 `text` 和可选的
`age`。每次转换成功均返回
`data: {"outbounds":[...]}`，不包含统计或额外的 `config` 包装。

无效单项会被跳过，不丢弃其余有效节点。列表按源顺序保留投影且可构建的
outbound，不做节点 hash 比较、去重或失败节点计数。

没有可用节点、无法识别格式、整份文档语法错误、容器错误或解密失败时，
返回 `success: false` 与 `data: null`。错误文案不含被拒绝的候选或解密明文。
调用方不得在可用节点为零时导入或覆盖订阅。

### decodeSubscriptionText

返回完整订阅文本，包括完整 Xray JSON 对象或数组及其中的 DNS、路由、均衡器
和未知字段。该方法只解开 Age armor；未加密文本（包括 URI 列表和 Base64
字符串）原样返回，不校验 JSON，也不解码 Base64。

```json
{
  "apiVersion": 3,
  "method": "decodeSubscriptionText",
  "payload": {
    "text": "-----BEGIN AGE ENCRYPTED FILE-----\n...",
    "age": {
      "secretKey": "AGE-SECRET-KEY-1..."
    }
  }
}
```

成功返回 `data: {"text": "<完整明文>"}`，空文本也始终包含 `text`。失败返回
`data: null` 和既有 Age 密钥、armor、解密或明文大小错误。未加密和解密后的
明文均限制为 16 MiB UTF-8 字节；完整 Invoke 请求和编码后的响应仍各有 16 MiB
上限，因此包体或转义开销可能使未达到明文上限的文本被拒绝。Go helper 为
`share.DecodeSubscriptionText(text, secretKey)`。

调用方先分类返回文本，再选择节点导入或完整配置存储流程。此方法不创建临时
Core，可在受管理 instance 运行时调用。

### age 加密订阅

`decodeSubscriptionText` 和 `convertShareLinksToXrayJson` 接受可选的 age 原生
私钥。仅支持 X25519
（`AGE-SECRET-KEY-1...`）和 ML-KEM-768 + X25519 hybrid
（`AGE-SECRET-KEY-PQ-1...`）identity。识别到 age armor 后会在内存中完成
解密，解密后明文上限为 16 MiB。

```json
{
  "apiVersion": 3,
  "method": "convertShareLinksToXrayJson",
  "payload": {
    "text": "-----BEGIN AGE ENCRYPTED FILE-----\n...",
    "age": {
      "secretKey": "AGE-SECRET-KEY-1..."
    }
  }
}
```

`generateAgeKeyPair` 可生成新密钥对，`keyType` 支持 `x25519` 或
`hybrid`；省略时默认为 `x25519`。`hybrid` 对应 Mihomo 的
`age keygen-pq`，生成 `AGE-SECRET-KEY-PQ-1...` identity 和
`age1pq1...` recipient：

```json
{
  "apiVersion": 3,
  "method": "generateAgeKeyPair",
  "payload": {
    "keyType": "x25519"
  }
}
```

响应同时包含 `secretKey` 和 `publicKey`。接入 App 必须持久化该密钥对，并且
只将 `publicKey` 作为 `X-Age-Public-Key` 发送。libXray 不负责订阅 HTTP 请求、
密钥持久化或请求 Header；严禁通过 HTTP 发送私钥，不能记录私钥或解密后的
订阅文本日志。配置持久化由接入 App 负责。

### xray_json

解析分享链接时用到的一些工具。

## xray

### pingBatch

在一个临时 Xray instance 内并发测试多份 outbound 配置。每个 `xrayJson` 文本只
解析 `outbounds`，其他根字段全部忽略。目标 outbound 依次按 `outboundTag`、
`proxy` tag、首个 outbound 选择。

```json
{
  "apiVersion": 3,
  "method": "pingBatch",
  "payload": {
    "configs": [
      {
        "xrayJson": "{\"outbounds\":[...]}"
      },
      {
        "xrayJson": "{\"outbounds\":[...]}",
        "outboundTag": "media"
      }
    ],
    "timeout": 5,
    "url": "https://cp.cloudflare.com/",
    "warm": true
  }
}
```

每次请求最多接受 5 份配置，并发测试该请求中所有已接受的配置。超过 5 份配置的
请求会在开始测试前直接失败。

批次请求本身被接受时，顶层 response 为成功；每个配置通过自己的结果表示成功或
失败。`delay` 为 `10000` 表示错误，`11000` 表示超时。结果数组与输入配置数组
长度相同且顺序一致。
`delay` 始终输出，包含成功的 0 毫秒结果。
通过 `streamSettings.sockopt.dialerProxy` 引用的 outbound 依赖会被自动包含。
已废弃的 `proxySettings` 字段由 Xray-core 拒绝。

每个完成准备的配置使用指定超时，通过其所选 outbound 及依赖发送一次延迟
HEAD。逐项结果仅包含 `success`、`delay` 和可选的 `error`；无效 outbound
保留逐项失败，不发送请求。

可选的 `warm` 标志在同一连接上发送两次 HEAD，并以第二次的耗时作为 `delay`。
该延迟不包含第一次请求承担的 TCP、代理和 TLS 握手，因此接近经由 outbound 的
往返时间。两次请求共用所配置的超时，任一次失败即视为该项失败。warm 探测不跟随
重定向，重定向响应即视为应答。第二次请求不会新建连接：第一次的连接未保持时
（例如收到 `Connection: close`），该项失败。未设置 `warm` 时，`delay` 为在新
连接上发送一次请求的耗时。Go 调用方使用 `PingBatchWarm` 进行 warm 探测。

### testXray

加载传入的 Xray JSON 文本并构造临时 instance。payload 仅包含 `xrayJson`，成功时返回
`data: {}`：

```json
{
  "apiVersion": 3,
  "method": "testXray",
  "payload": {
    "xrayJson": "{\"outbounds\":[...]}"
  }
}
```

Go 入口 `TestXray` 调用 `newXrayInstance`（`core.LoadConfig → core.New`），成功构造后
关闭临时 instance，再返回结果。不调用 `Start`，也不登记为受管理的运行 instance。
路由匹配器、缺失 balancer 等构造错误以及关闭错误通过正常错误响应返回。

校验不是沙箱：构建器和构造器可能读取本地 GeoData/证书、应用 `env`、替换进程级
日志/DNS 状态、创建日志文件，或初始化协议专属资源与后台任务。这些进程状态不恢复。
WireGuard 可能在构造时创建 TUN，VLESS reverse 可能安排后台任务。当前 Core 构造失败时
不返回部分 instance，因此 libXray 无法关闭该部分 instance。不调用 `Start` 时，内核
Geodata cron 不运行，但 assets 声明仍会检查本地文件。

调用方允许构造最小配置，或在验证副本中排除 App 管理的字段；libXray 不做 App 专属裁剪。
成功只说明传入配置可以完成实例构造和关闭，不覆盖监听/TUN 启动、系统权限与网络连通性。
被排除的配置不在验证范围内，调用方仍须处理实际启动失败。

### runXray

使用传入的 Xray JSON 文本启动由 libXray 管理的 Xray instance，并通过
`stopXray` 停止。`runXrayFromJson` 不再作为独立 method 存在。

### metrics

App 直接通过 Xray metrics HTTP API 读取当前 instance 的流量计数；libXray 不采样或保存流量。

参考如下配置：

```json
{
  "metrics" : {
    "listen": "127.0.0.1:49227"
  },
  "policy" : {
    "system" : {
      "statsInboundDownlink" : true,
      "statsInboundUplink" : true,
      "statsOutboundDownlink" : true,
      "statsOutboundUplink" : true
    }
  },
  "stats" : {}
}
```

metrics 服务通过 HTTP 暴露 Xray 运行时计数。例如 `listen` 为
`127.0.0.1:49227` 时，读取：

```text
http://localhost:49227/debug/vars
```

libXray 这里只需要 `listen` 字段。直接用 HTTP 客户端查询 `/debug/vars`，不再通过 libXray 包装。

### validation

验证 Xray 配置。

### xray

启动和停止 Xray 实例。

# 致谢

[Project X](https://github.com/XTLS/Xray-core)

[VMessPing](https://github.com/v2fly/vmessping)

[FreePort](https://github.com/phayes/freeport)

[MetaCubeX age](https://github.com/MetaCubeX/age)（BSD 3-Clause）

# License

本仓库基于 MIT License 。
