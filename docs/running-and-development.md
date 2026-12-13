# LynxDNS 运行与开发指南

本页适用于从源码运行和打包。OpenWrt / iStoreOS 用户请先看[快速安装](../README.md#openwrt--istoreos-快速安装)。

## 从源码启动（Windows / Linux）

需要 `lynxdns-core/go.mod` 声明的 Go 版本和 Node.js 24（含 npm）。以下命令从仓库根目录运行。先构建 Web 静态资源，否则 Go 二进制不含独立控制台界面。

```sh
npm --prefix web ci
npm --prefix web run build
```

在 `temp/local-dev/config.yaml` 保存下面的本地配置（先创建目录）。示例只绑定本机；如端口冲突，请修改相应端口。日志和数据的相对路径以进程工作目录为准，以下命令以仓库根目录为工作目录。

```yaml
server:
  enabled: true
  listen_addr: 127.0.0.1
  listen_port: 15334
api:
  addr: 127.0.0.1
  port: 15335
web:
  addr: 127.0.0.1
  port: 18088
geo:
  auto_update: false
  data_dir: temp/local-dev/data
log:
  file: temp/local-dev/lynxdns.log
```

`go -C` 会切换工作目录，因此启动前先构建到测试目录，再从仓库根目录执行二进制：

```sh
# Linux
CGO_ENABLED=0 go -C lynxdns-core build -trimpath -o ../temp/local-dev/lynxdns ./cmd/lynxdns
./temp/local-dev/lynxdns -config temp/local-dev/config.yaml -check-config
./temp/local-dev/lynxdns -config temp/local-dev/config.yaml
```

```powershell
# Windows PowerShell（不要求 GCC；go test -race 例外）
$env:CGO_ENABLED = '0'
go -C lynxdns-core build -trimpath -o ../temp/local-dev/lynxdns.exe ./cmd/lynxdns
./temp/local-dev/lynxdns.exe -config temp/local-dev/config.yaml -check-config
./temp/local-dev/lynxdns.exe -config temp/local-dev/config.yaml
```

打开 `http://127.0.0.1:18088/`。首次初始化只能在可信的本机回环入口（或 OpenWrt 的受保护 LuCI 入口）完成，按页面提示设置独立密码。也可在启动前用 `-config temp/local-dev/config.yaml -console-set-password`，通过标准输入传入一行密码；不要把密码放在命令行参数、源码或日志里。命令行重设运行中服务的密码后，重启以使旧会话失效。可选 `-console-set-observer-password` 设置只读账号。

不需要预置 Geo 数据即可启动。Geo 匹配与相应广告过滤功能依赖已加载的数据；可在「Geo 数据」中刷新，下载失败时先检查网络及上游。`Ctrl+C` 停止本地进程。已启动时，可在另一个终端使用同一配置路径运行 `-check-health`。

## 测试

从根目录执行（系统需安装当前 Go 模块要求的工具链）：

```sh
npm --prefix web run generate:api
npm --prefix web run test
npm --prefix web run build
go -C lynxdns-core test ./...
go -C lynxdns-core vet ./...
npm --prefix web exec -- playwright install chromium
npm --prefix web run test:e2e
```

启用竞态检查需支持 CGo 的 C 编译器：`go -C lynxdns-core test -race ./...`。Windows PowerShell 若之前设置了 `CGO_ENABLED=0`，需先改回 `1` 并配置兼容 GCC。端到端测试启动独立的临时服务，不使用生产 DNS 或控制台账号；单独的 iStoreOS 测试默认跳过。

### 订阅容量与规则匹配基线

同一台机器上用固定规则种子和查询序列对照。基准分别加载 10 万条、单份 50 万条和五份合计 50 万条普通域名规则，记录规则文本 SHA-256、编译时间、GC 后 Go 堆增量及过滤匹配耗时。基准覆盖命中、子域命中和未命中。输出是过滤引擎数据，OpenWrt 整机容量还需测更新峰值和真实请求延迟。

普通域名锚定规则采用跨订阅共享索引。订阅总条数按来源归属计数，共享键按规范域名去重。IP、Hosts、正则、带修饰符的规则继续参与原有裁决。更新会复用内容和行号一致的分桶，并在原子发布前校验订阅内容的 SHA-256。V2 缓存仍保留原文供重启加载。

默认允许 50 万条活跃订阅规则。在本机配置的 `geo` 段加入下列字段并重启 LynxDNS 进程，可开启百万规则档。超过默认档位时，单源下载上限为 64 MiB。配置 `geo.filter_legacy_index` 为 `true` 后重启可用原索引对照同一份清单。新下载另受慢模式、总正则数量和 256 MiB 订阅磁盘缓存预算约束。控制台区分逻辑条数、共享键数和预计活跃索引大小。

```yaml
geo:
  filter_rule_limit: 1000000
```

```sh
go -C lynxdns-core test ./internal/filters -run '^(TestSubscriptionDecisionBaseline|TestSubscriptionRuleLimitCountsActiveIndexes)$'
go -C lynxdns-core test -json ./internal/filters -run '^$' -bench '^BenchmarkSubscriptionMatcher$' -count 3 -cpu 1
```

准备 LynxDNS 和 AdGuard Home 的本地可执行文件后，在环回地址运行 DNS 差分。默认以拦截和放行结果作为通过标准。`--wire-samples` 会关闭两边的 DNS 缓存，并额外记录 RCODE、记录次序和 TTL 的差异。`--strict-wire` 将样本差异也计入失败。各项目的拦截响应形式可能不同，比较生产规则前先核对这些输出口径。

```sh
python scripts/audit-dns-filter-parity.py --list scripts/testdata/dns-filter-audit.txt --lynxdns /path/to/lynxdns --adguardhome /path/to/AdGuardHome --wire-samples 32
python scripts/audit-dns-filter-parity.py --list scripts/testdata/dns-filter-audit.txt --lynxdns /path/to/lynxdns --baseline-lynxdns /path/to/older/lynxdns --strict-wire
python scripts/audit-dns-capacity.py --lynxdns /path/to/lynxdns --rules 1000000 --sources 1 --report capacity-single.json
python scripts/audit-dns-capacity.py --lynxdns /path/to/lynxdns --rules 1000000 --sources 5 --shared-per-source 50000 --report capacity-overlap.json
```

用内置样本对照 AdGuard Home v1.0.2 时，实测双方对一个 HTTPS AliasMode 目标的处理不同。脚本会将这处行为差异写入报告并返回非零状态。用旧版 LynxDNS 做回归时，则可启用严格报文比较。报告记录两边二进制的 SHA-256，便于区分版本号相同的开发构建。

### 高级过滤规则与三档分流回归

以下命令在临时目录启动独立实例。上游、订阅服务和管理接口都只监听本机回环地址。脚本不会切换生产设备的模式。使用 Python 3.11 或更新版本，在仓库根目录运行。

```sh
python scripts/audit-dns-advanced.py --lynxdns /path/to/lynxdns --adguardhome /path/to/AdGuardHome --report advanced.json
python scripts/audit-dns-routing.py --lynxdns /path/to/lynxdns --report routing.json
python scripts/audit-dns-routing.py --lynxdns /path/to/lynxdns --geosite /path/to/geosite.dat --report routing-geosite.json
python scripts/audit-dns-routing.py --lynxdns /path/to/lynxdns --geosite /path/to/invalid-fixture.dat --expect-unavailable --report routing-fallback.json
```

高级规则对照把同一组规则分别放入订阅、内置清单和已保存的自定义规则，检查规则优先级、通配符、正则、客户端条件、例外、DNS 重写及应答过滤。受控上游对测试域名提供已知响应。比较时将空应答和全零地址归为同一拦截结果，另外比较重写的返回码、记录类型和值。该测试不要求 TTL 或每个报文字节相同。

分流测试逐次比较 UDP 查询、TCP 重查和独立诊断查询，记录国内组和远程组收到的请求数。报告的 `upstream_packets` 按国内、远程排列。严格模式拦截未分类公网域名时必须返回 `NXDOMAIN` 且两个计数均为零。另测显式规则、局域网名称、缓存、IPv6、重启和分类缺失后的回退。带 `--geosite` 时使用项目默认分类，先验证两组都有可用数据，再检查域名去向。仅对故意损坏的测试副本使用 `--expect-unavailable`，此时须确认分类未加载、默认上游仍可用且广告规则仍生效。

订阅中不支持的语法会显示跳过数量和首个问题所在行。旧版保存的自定义规则仍保留原文，升级时可识别的其他规则继续生效。修订 Hosts、`$denyallow` 或 CNAME 重写时，目标主机名末尾不加点。PTR 目标可带末尾的点。单独的白名单清单会将带尾点的纯域名当作精确名称，避免意外放行其他后缀。

### 整机 DNS 对照

准备两边的本机二进制，尽量采用相同 Go 工具链。脚本验证两边实际加载指定条数，分开测缓存命中、冷查询和本地拦截。报告保存每轮 QPS、P50/P95/P99、错误、CPU 时间和上游放大率。`--rounds` 交替运行顺序，`--target-qps` 从计划发送时刻计入排队时间。故障场景在确认首选上游正常后停掉它的应答，每次探测只发送一个客户端请求。查询历史关闭，报告记录各自的总量统计配置。

正式对照可使用 `dns-audit-load` 把 UDP 发压和上游分到独立进程，避免 Python 线程同时处理两端。它只接受环回地址。两边在同一组场景使用同一个发压程序，Windows 上用高分辨率性能计数器记录短请求。 [Windows 计时接口](https://learn.microsoft.com/en-us/windows/win32/sysinfo/acquiring-high-resolution-time-stamps)

```sh
go -C lynxdns-core build -o ../dns-audit-load ./cmd/dns-audit-load
python scripts/benchmark-dns-service.py --lynxdns /path/to/lynxdns --adguardhome /path/to/AdGuardHome --load-driver ./dns-audit-load --rules 1000000 --workers 8 --queries 20000 --rounds 5 --report service-benchmark.json
go -C lynxdns-core test ./internal/cache -run '^$' -bench BenchmarkParallelCacheHit -cpu 1,8 -mutexprofile cache-mutex.out
go -C lynxdns-core test ./internal/server -run '^$' -bench BenchmarkEncryptedDNSListeners -count 3
```

加密入站基准分别测量 DoT、DoQ、DoH over HTTP/2 和 DoH over HTTP/3。它使用单条已建立的连接与固定应答，报告各协议每秒查询数及 P99。DoT 基准取消单连接查询数限制来测量连接复用的稳态开销。整机 UDP 对照使用独立的规则库和上游。

DNS 缓存按上游组、请求标志、EDNS UDP 大小、名称和类型隔离。过期负应答不能通过懒缓存继续发送。负缓存使用相应区域的权威 SOA，TTL 取 SOA TTL 与 MINIMUM 中较小的值，最多一小时。上游组先发送给健康首选，失败立即换站。并发许可大于一时，慢请求可按延迟门槛补发，达到追加额度后改用现有在途请求。 [RFC 2308](https://www.rfc-editor.org/rfc/rfc2308.html#section-5)

### 防护策略与离线升级回归

下面两组测试只在环回地址监听，测试上游和订阅源由脚本提供。第一组对照 AdGuard Home 的七套配置和七种规则优先级场景。它会列出 HTTPS/SVCB 别名、Apple 专用代理响应和安全搜索主域名的预期差异，其他差异会使测试失败。第二组使用事先准备好的本地清单，检查升级、分类隔离、断网重启和备份回退。请把示例路径替换成相应的本机文件。

```sh
python scripts/audit-dns-policy-parity.py --lynxdns ./lynxdns --adguardhome ./AdGuardHome --report ./policy-comparison.json
python scripts/audit-dns-protection.py --lynxdns ./lynxdns --previous ./lynxdns-1.0.44 --block ./adblockdns.txt --threat ./malware.txt --adult ./nsfw.txt --registry ./services.json --report ./protection-upgrade.json
```

### 加密入站与家庭策略

默认沿用现有 UDP/TCP 端口。启用加密入口时编辑本机 YAML，填写实际证书和密钥路径后重启。只填写需要开启的监听地址。DoT、DoH 分别监听 TCP，DoQ 和 HTTP/3 分别监听 UDP。DoH 的请求路径是 `/dns-query`。证书文件每分钟检查一次，新证书和密钥配对且在有效期内时切换。

设置 `server.encrypted.client_ca_file` 可为各加密入口启用可选的客户端证书验证。客户端证书的 Common Name 与过滤客户端的 `client_id` 相同即可匹配档案，证书档案优先于 IP/CIDR。DoH 可以通过 `trusted_proxies` 配置代理的 IP 或 CIDR，只有实际连接来自这些代理时才解析 `X-Forwarded-For`。代理需要覆盖该请求头或把来访 IP 追加到链尾。

```yaml
server:
  enabled: true
  listen_addr: "127.0.0.1"
  listen_port: 5334
  encrypted:
    dot: "127.0.0.1:8853"
    doh: "127.0.0.1:8443"
    doq: "127.0.0.1:8853"
    doh3: "127.0.0.1:8443"
    cert_file: "/etc/lynxdns/tls/dns.crt"
    key_file: "/etc/lynxdns/tls/dns.key"
```

策略优先级为单客户端、所属组、全局默认。客户端用 IP 或 CIDR 匹配，最长前缀优先。上游组覆盖适用于普通默认分流。显式路由与防泄漏策略仍优先。家庭过滤支持自定义域名及其子域、每日或每周时段，以及 7 种安全搜索服务。未指定引擎时沿用 Google 和 Bing。示例时段跨午夜。

1.0.45 将暂停和恢复并入「DNS 过滤」，分类策略和普通拦截应答沿用已有配置。服务、访问控制、加密入口和租约识别在「高级设置」维护。旧版控制台地址会跳转到「DNS 过滤」。详见[DNS 过滤与升级](dns-protection.md)。

```yaml
advanced:
  client_defaults:
    filtering: true
  client_groups:
    - name: family
      policy:
        family: true
  filter_clients:
    - name: shared-tablet
      addresses: ["192.0.2.24"]
      group: family
  family:
    blocked_domains: ["games.example"]
    safe_search: true
    start: "20:00"
    end: "06:30"
```

DNS 报文格式依据 [DoH RFC 8484](https://www.rfc-editor.org/rfc/rfc8484.html) 和 [DoQ RFC 9250](https://www.rfc-editor.org/rfc/rfc9250.html)。

### 长期查询历史与隐私

在「高级设置 → 日志设置」开启「在本地保留查询历史」，即可在查询记录页翻阅最近 1,000 条以外的历史。磁盘预算默认 64 MiB，可设置为 1–1,024 MiB。保留时长按秒计算，设为 0 时只按容量回收，例如 90 天可填 7,776,000 秒。两项都设置时，以先达到的限制为准。

归档位于配置目录下的 `query-history.json.segments/`，按 UTC 日期和分段大小轮转。DNS 写入内存缓冲，后台约每秒或累计 256 条后刷盘。进程突然断电可能丢失尚未持久化的记录；重启恢复完整记录并处理末尾未写完的行。已启用持久化的旧版 JSON 检查点会自动转入分段。盘慢或盘满时，日志设置页显示当前进程的丢弃与读写错误计数，接口为 `GET /web/api/v1/queries/history/status`。最近查询摘要仍沿用内存窗口。

切换为隐藏身份会清理旧的可识别查询历史，新记录省略域名、IP、匹配规则、上游和应答值。关闭持久化清理当前磁盘归档，控制台的「清空查询记录」同时清除内存和归档。程序文本日志、统计归档和已有备份由各自入口或备份保留策略管理。

### 迁移 AdGuard Home 配置

在「高级设置 → AdGuard Home 迁移」选择本地 YAML 文件或粘贴配置（上限 2 MiB）。可按已映射、部分映射、需手动处理、已忽略筛选报告，下载的 JSON 只含配置字段、统计与处理说明。已覆盖可表达的默认及定向上游、DNS 重写、订阅及例外、自定义规则、客户端策略、查询日志保留与隐私、概览统计周期。1.0.43 还会检查服务和每周暂停时段、搜索引擎、拦截响应、限流与访问控制。[迁移与回退](dns-protection.md#迁移与回退)说明了仍需核对的分类库及加密监听。多个定向和客户端上游集合受 LynxDNS 两组上游模型约束。不能等价表达的关键分流会在报告中标出并关闭生成配置的 DNS 监听。

CLI 只向新的独立目录写入配置与 `migration-report.json`。默认生成环回 DNS 监听，端口 5334；管理凭据独立设置。旧查询数据、账号密码、DHCP 租约和需要人工处理的模块由报告列出。先在新目录验证，再决定何时切换实际服务；保留原目录即可切回原配置。

```sh
lynxdns -import-adguard /tmp/AdGuardHome.yaml
lynxdns -import-adguard /tmp/AdGuardHome.yaml -adguard-import-to /tmp/lynxdns-migration
lynxdns -config /tmp/lynxdns-migration/config.yaml -check-config
```

本机 CLI 可额外指定 `-adguard-import-listeners`，按源文件还原单一普通 DNS 监听及支持的 DoT、DoH、DoQ、HTTP/3 端口。外置证书及私钥引用原文件，相对路径从源 YAML 所在目录解析，迁移到另一设备时须同步相应文件。内联 PEM 证书和私钥仅写入新目录的私有文件。源访问控制或对外限流需要人工复核时，新配置保存监听参数并保持 DNS 关闭。纯加密、多监听 IP 或无法等价表达的 TLS、DoH 方法限制可使用默认隔离配置手动调整。 [AGH 监听配置](https://github.com/AdguardTeam/AdGuardHome/wiki/Configuration)

### 单次 DNS 诊断追踪

打开「运行日志 → 查询测试」，勾选「显示本次诊断追踪」，可填写模拟客户端 IP 或证书客户端 ID。结果展示实际参与本次决策的客户端档案、分流、请求过滤、上游尝试顺序与耗时，以及应答端命中的记录与规则行号。诊断向选定的上游发送真实 DNS 请求，使用独立探测配额；缓存、查询历史和在线健康统计维持正常业务口径。模拟身份仅用于这一次测试。

`POST /web/api/v1/dns/lookup` 请求示例为 `{"domain":"example.org","type":"A","trace":true,"client_ip":"192.0.2.10"}`。有追踪的上游失败可在结果中查看 `trace.error` 和各次尝试；日常 DNS 请求默认不收集这些明细。

## 维护者：制作 `.run` 安装包

依赖 Python 3.11+、Go、Node.js 和 npm。以下示例从仓库根目录构建 `1.0.45`。

```sh
python scripts/build-console-release.py --version 1.0.45 --arch all --output dist/v1.0.45
```

验证和发布时一起检查 CLI 版本、LuCI 面板版本、归档架构及输出目录的 `SHA256SUMS`。`lynxdns_1.0.45_all_luci.run` 是带版本号的安装包，`lynxdns_all_luci.run` 是内容相同的下载别名。版本需对应独立的 Git tag，历史 tag 与资产原样保留。

从同一个已经构建好的工作区重复打包时，可加 `--skip-web-build`。安装器会自动识别 x86_64、aarch64、ARMv7 和部分 ARMv5/v6 目标；MIPS 设备须用 `--arch` 显式指定软/硬浮点和字节序。

校验文件检测损坏，不能代替发行者签名。构建器输出用于另行签名的 TUF 目标清单，但不会创建生产签名或配置更新源。不要把测试仓库、测试密钥或本机日志与正式资产一起发布。更新通道、单架构打包和事务式恢复见 [OpenWrt 安装指南](../scripts/README-openwrt.md)。
