# LynxDNS 1.0.45 DNS 过滤与升级

## 日常使用

从 iStoreOS 手动安装入口上传 `lynxdns_1.0.45_all_luci.run`。安装程序会重启原本运行的服务。加载大清单期间若出现等待提示，请保持安装窗口打开，直到显示成功或回退。更新后确认控制台的内核版本、订阅状态和自定义规则。原「防护策略」书签会跳转到「DNS 过滤」。

| 操作 | 入口 |
| --- | --- |
| 查看过滤状态，暂停或恢复所有客户端的过滤 | DNS 过滤 → 顶部状态栏 |
| 查看生效规则数、索引估算、缓存容量 | DNS 过滤 → 点击订阅规则数 |
| 添加黑名单或白名单 | DNS 过滤 → 选择对应清单 → 添加清单 |
| 修改订阅地址、更新、删除或排查错误 | DNS 过滤 → 展开清单名称，失败原因直接显示在清单中 |
| 查询分流与命中规则 | 运行日志 → 查询测试，可勾选显示本次诊断追踪 |
| 管理手动分流、批量过滤或 DNS 重写 | 自定义规则 |
| 管理客户端标签、MAC 和 DHCP 租约识别 | 高级设置 → 过滤客户端 |
| 管理全局服务和时间计划 | 高级设置 → 客户端策略与家庭过滤 → 全局服务拦截 |
| 允许或拒绝客户端、入口限流 | 高级设置 → 客户端访问控制 |
| 选择 D/S 档位、处理 IPv6、系统 Hosts 和异常地址 | 高级设置 → 解析与防护 |
| 查看监听、配置自动发现、生成设备描述文件 | 高级设置 → 加密 DNS 入站 |

已有的黑白名单、手动规则及三档分流逻辑保持不变。新安装沿用空应答。普通界面只显示黑名单和白名单，不再提供分类开关或响应模式选择器。旧版临时路径检测和专用接口已移除。

## 沿用旧版设置

旧版本、手动配置或 AdGuard Home 迁移带来的分类、非默认拦截应答和 TTL 继续生效。只有存在这些设置或独立分类订阅时，才会在「DNS 过滤」底部显示「沿用旧版设置」。管理员可勾选具体项目，核对影响后确认恢复。

- 全局分类恢复为默认关闭，设备和策略组的单独设置恢复继承。单独关闭也是有效设置，恢复继承前应核对上级策略。
- 恢复拦截应答会清除自定义地址，恢复 TTL 只取消 TTL 覆盖。未选中的设置、显式 DNS 重写、访问控制和分流保持不变。
- 原分类订阅可单独更新、编辑、停用或删除。恢复策略不会自动移除订阅，停用清单后保留缓存。配置过分类时应同时检查本地 GeoSite 数据和独立订阅。
- 服务器收到的 DNS 请求可在「运行日志 → 查询记录」中核对。查询测试反映当前策略下的模拟结果，无法证明终端实际选择的解析器。

## 加密 DNS 和设备配置

在 `server.encrypted` 设置可以从手机访问的 DoH 或 DoT 地址、证书与密钥，重启后进入「高级设置 → 加密 DNS 入站」。参考[加密入站配置](running-and-development.md#加密入站与家庭策略)。导出时会核对证书有效期、主机名和密钥。手机仍需信任完整证书链。DoT 描述文件要求 853 端口，DoH 可使用已配置的 HTTPS 端口。

建议先只选家里的 Wi-Fi，必要时填手机能直连的引导 IP。若服务器仅在家中可达，勿勾选所有网络。下载的 `.mobileconfig` 未签名、可移除，包含端点、可选标签、引导 IP 和网络匹配规则，不含私钥或管理密码。核对内容后在目标设备安装，再核对实际查询记录。移除该 DNS 描述文件即可撤回手机端配置。字段遵循 [Apple DNS Settings 定义](https://github.com/apple/device-management/blob/release/mdm/profiles/com.apple.dnsSettings.managed.yaml)。

### 可选的单设备专用代理限制

仅在确定接受隐私影响后，进入「高级设置 → 过滤客户端」。确认客户端身份，展开「服务拦截与搜索引擎」，勾选「单独指定服务和时段」，选择「iCloud 专用代理」，保存后再测。原来继承其他服务的设备也要选回那些服务。取消单独指定可恢复继承。全局「高级设置 → 客户端策略与家庭过滤 → 全局服务拦截」默认影响所有未覆盖此策略的设备。

- 仅精确匹配 `mask.icloud.com`、`mask-h2.icloud.com` 和 `mask-canary.icloud.com`。服务命中时就地返回 NXDOMAIN，其他 iCloud 域名及这些名称的子域不会因该项被封锁。
- [Apple 的网络说明](https://developer.apple.com/icloud/prepare-your-network-for-icloud-private-relay/)列出前两个名称，并允许使用无数据应答或 NXDOMAIN。第三个名称兼顾 [AdGuard Home 的服务定义](https://github.com/AdguardTeam/AdGuardHome/blob/v1.0.2/internal/filtering/servicelist.go)。这项设置可能导致专用代理不可用提示并降低隐私保护，无法保证接管所有无痕浏览的加密 DNS。
- 若查询记录只显示前置转发器的地址，按手机 IP 设定的策略可能无法识别手机。先确认实际来源，避免把路由器地址当作单台设备。双栈设备还应核对 IPv6 来源。

## 服务、时段和分类库

在「高级设置 → 客户端策略与家庭过滤 → 全局服务拦截」按服务名、域名或类别筛选，点击「域名」查看范围。内置离线目录包含 12 类、142 个服务，和 AdGuard Home v1.0.2 的服务标识对齐。离线表的域名覆盖不同。选择涉及公用 CDN 的服务前应先评估误拦。

「服务域名来源」可以手动下载 [AdGuard Hostlists Registry](https://github.com/AdguardTeam/HostlistsRegistry) 的[公开服务数据](https://adguardteam.github.io/HostlistsRegistry/assets/services.json)。下载会连接该站点，不上传用户的查询记录。启用「使用扩展库」并保存后，扩展数据取代离线表。服务的选择和时间表不变。仅接受 HTTPS 固定地址和可识别的规则，校验失败保留上次有效版本。其缓存是状态目录的 `service-registry.json`，启动时缺失或损坏会回退到离线表。关闭选项可随时切回。Apple 三个精确名称始终由本机控制。

- 策略按客户端、所属组、全局默认的顺序取值。单独指定服务时会整体覆盖继承的服务和时间表，`ids: []` 明确表示该层不拦服务。删除该层的 `blocked_services` 恢复继承。
- 周计划的 `always` 为始终生效，`only` 为仅在所选时间生效，`except` 为在所选时间暂停。按起始日归属，星期日为 0，星期六为 6。开始分钟计入，结束分钟不计入，支持跨午夜及结束时间 `24:00`。最多 64 个窗口。家庭过滤另有独立时段，同时填写每日和每周计划会被拒绝。
- 安全搜索支持 Google、Bing、DuckDuckGo、Ecosia、Pixabay、Yandex 和 YouTube。旧配置沿用 Google、Bing。策略里的 `search_engines` 单独指定后覆盖家庭安全搜索的引擎选择，空数组表示关闭，仍遵循家庭时段。
- 原有恶意网站与成人内容策略继续支持本地 GeoSite 分类以及独立订阅。仅在本机匹配，不向外部分类接口逐条报告访问域名。结果取决于本地数据。
- `threat` 和 `adult` 订阅与黑白名单共享容量限制，普通档总计 50 万条，`geo.filter_rule_limit: 1000000` 在重启后开启百万条档。选择前核对路由器的可用内存与存储空间。

### 配置示例

合并到现有 YAML 的对应字段。示例 IP 使用文档保留地址。设备组仅在工作日晚 21 点至次日 7 点停用 YouTube，家庭安全搜索全天生效。未加入组的其他设备保留自己的策略。

```yaml
advanced:
  protection:
    blocking_mode: empty
  client_groups:
    - name: study
      policy:
        family: true
        blocked_services:
          ids: [youtube]
          schedule:
            mode: only
            time_zone: Asia/Shanghai
            windows:
              - days: [1, 2, 3, 4, 5]
                start: "21:00"
                end: "07:00"
  filter_clients:
    - name: tablet
      addresses: ["192.0.2.24"]
      group: study
  family:
    safe_search: true
    engines: [google, bing, youtube]
    force_search: false
```

## 查询优先级与拦截应答

1. 准入、入口拒绝域名、ANY 限制和限流在普通策略前处理。系统特殊查询包括 AAAA 抑制、Firefox 探测和 DDR。
2. 显式分流里的拦截、重定向可直接应答，放行会跳过普通过滤。D、S 选择上游后仍执行过滤。可选系统 Hosts 提供本地名称与反向记录。
3. 家庭黑名单在生效时段优先拒绝。普通订阅、例外、自定义过滤和 DNS 重写先于安全搜索。命中放行通常结束过滤，启用 `advanced.family.force_search` 可让命中搜索域名的普通过滤例外仍然执行家庭安全搜索。管理员手动放行和显式重写继续保留。
4. 未被先前规则决定的查询还可匹配选定的服务、分类和安全搜索。缓存保存上游原始应答。返回客户端前依据该次请求的策略检查 CNAME、地址、HTTPS/SVCB 别名和地址提示，避免把一台设备的拦截结果缓存给另一台。
5. 「暂停过滤」会暂停订阅、批量自定义过滤、服务、分类和家庭策略，分流、手动规则、系统 Hosts、准入和网络级应答处理保持生效。选择时长后按绝对时间恢复，也可手动结束。注意校准设备和路由器时钟。

| `advanced.protection.blocking_mode` | 普通拦截的响应 |
| --- | --- |
| `empty` 或未设置 | 沿用空 NOERROR 应答，保留 Hosts 映射 |
| `default` | A、AAAA 返回全零地址，保留 Hosts 映射 |
| `null_ip` | A、AAAA 使用全零地址 |
| `custom_ip` | A、AAAA 分别使用 `blocking_ipv4` 和 `blocking_ipv6`，两项都要填写 |
| `nxdomain` | 返回 NXDOMAIN |
| `refused` | 返回 REFUSED |

地址模式对其他类型通常返回空应答。可用 `blocked_response_ttl` 指定拦截 TTL，允许 0。新地址和负应答默认 TTL 为 10 秒，旧模式未指定时保留原有空应答格式。显式 DNS 重写和特定系统策略保留各自响应。`aaaa_disabled` 同时抑制 AAAA 并去掉 HTTPS/SVCB 的 IPv6 地址提示。`bogus_nxdomain` 匹配应答链的指定 IP 或 CIDR 后返回 NXDOMAIN。两项默认关闭。

## 访问控制、设备识别和自动发现

- 「高级设置 → 客户端访问控制」可按 IP、CIDR 和已验证的证书客户端 ID 控制准入。允许列表一旦非空，仅接受其中的来源，并忽略拒绝列表。添加前确认转发器、IPv6 来源及管理网络实际会用哪些地址。入口拒绝、拒绝 ANY 和超限返回 REFUSED，独立累计拒绝和限流次数，不写普通查询历史。
- `advanced.access.ratelimit` 按秒限流，0 为关闭。可分别设 IPv4/IPv6 聚合前缀长度，默认按单 IP。限流豁免支持 IP 或网段。系统 Hosts 文件和 OpenWrt 本机 `/tmp/dhcp.leases` 都需单独开启，每 30 秒检查一次。设备的私有 Wi-Fi 地址变化时应核对租约。
- 设备匹配顺序为已验证的客户端证书、最具体的 IP 网段、本机租约 MAC、加密 DNS 标签、全局默认。配置 `server.encrypted.client_id_host` 后，客户端档案的 `dns_label` 可用于 DoH 路径 `/dns-query/标签` 或 TLS 主机名 `标签.服务器域名`。标签主机名还需证书覆盖。路径、SNI 标签和 MAC 仅用于选择策略，不能代替证书授予访问权限。
- 关闭 DDR 时，本机对 `resolver.arpa` 及其子域返回空应答。启用 `advanced.discovery.handle_ddr` 需要已配置的加密监听和 `hostname`。仅响应 `_dns.resolver.arpa.` 的 SVCB 查询并公布已配置的入口。请确认监听、证书、路由及客户端验证条件，参见 [RFC 9462](https://www.rfc-editor.org/rfc/rfc9462.html#section-6.1)。
- `advanced.discovery.firefox_canary` 为 Firefox 的默认自动 DoH 探测提供信号，作用于 `use-application-dns.net` 的 A、AAAA 请求。用户手动选择的加密解析器可能继续使用。参见 [Mozilla 的说明](https://support.mozilla.org/en-US/kb/canary-domain-use-application-dnsnet)。

## 迁移与回退

**网页只做预览。** 选择配置文件后点击「预览迁移」，按「部分映射」「需手动处理」等状态检查报告。只在可信的管理连接上提交配置，避免在反馈中贴出 YAML。要实际生成一份新配置，使用[本机导入命令](running-and-development.md#迁移-adguard-home-配置)，输出到新的目录。旧账号、查询历史和 DHCP 租约不会自动转入。

如果 AdGuard Home 还在发放 DHCP 租约，切换 DNS 前先确认由谁继续负责分配地址。若旧配置把查询转给本机 LynxDNS，不要把这个地址填回 LynxDNS 自己的上游。迁移后仍需抽查实际用到的规则，尤其是 HTTPS/SVCB 别名、专用代理域名应答及安全搜索，这些场景的结果可能与原服务不同。

在「高级设置 → AdGuard Home 迁移」预览 YAML。新支持服务和客户端覆盖、服务暂停时段、搜索引擎、保护暂停、拦截应答与 TTL、主机记录、IPv6 抑制、异常地址、访问控制与限流等字段。AdGuard Home 的服务暂停时间表转换为 `except`。遇到未识别的服务、非常规时段、未恢复的加密监听或依赖外部分类的数据，请按报告逐项复核。不要直接将未核对的配置切到生产。

撤销单项设置时，先恢复客户端继承、关闭新增的全局选项，按需移除手机上的 DNS 描述文件。若需回退整个版本，使用安装器备份和 `sh lynxdns_1.0.45_all_luci.run --rollback`，先保存升级后新修改的配置。回退会恢复安装前的应用状态并重启服务。不要拿带有新版字段的 YAML 直接启动旧内核。

## 接口和回归测试

控制台接口前缀为 `/web/api/v1`。管理员可用 `GET /protection/services` 和 `GET /protection/status` 查看目录与状态，`POST /protection/services/sync` 更新扩展库，`POST /protection/apple-profile` 生成描述文件。`GET /geo/filter-lists` 同时提供过滤暂停状态和自动恢复时间。策略通过 `PATCH /config` 保存。具体参数、权限和返回值见 [API 定义](web-api.yaml)。

本机测试使用回环地址和受控上游，无需修改正式 DNS。准备上一版本和新版本的可执行文件、217heidai 快照、两份分类清单与可选服务数据，再运行[离线升级测试](../scripts/audit-dns-protection.py)。[运行与开发](running-and-development.md)还列出了分流、高级规则和差分命令。正式验收可在查询记录中对照目标域名、正常站点和恢复策略后的应答。
