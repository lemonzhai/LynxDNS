<div align="center">

# 🐱 LynxDNS

**给 OpenWrt / iStoreOS 用的开源 DNS 工具。按域名过滤广告，按规则选择国内或远程 DNS，在同一个控制台查看结果。**

[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Platform: OpenWrt](https://img.shields.io/badge/Platform-OpenWrt-orange.svg)](https://openwrt.org)

[下载安装包](https://github.com/lemonzhai/LynxDNS/releases) · [快速安装](#openwrt--istoreos-快速安装) · [过滤与迁移](docs/dns-protection.md) · [三档实测](https://lemonzhai.github.io/LynxDNS/guides/dns-routing-modes/) · [反馈问题](https://github.com/lemonzhai/LynxDNS/issues)

</div>

> **先试，再接管全网。** 安装默认不改 DHCP 或防火墙，也不会替换系统 DNS。启动服务后，可先向路由器的 `5334` 端口发几条测试查询，在控制台确认分流结果，再决定是否让全网使用。

## DNS 广告过滤怎么用

1. **更新清单。** 进入「DNS 过滤 → DNS 黑名单」，检查内置清单或点击「添加清单」。点「立即更新」，确认状态为「已生效」且规则数大于零。黑名单和白名单可以各订阅多份，更新周期与 GeoSite、GeoIP 分开设置。
2. **处理误拦。** 在「运行日志 → 查询测试」勾选「显示本次诊断追踪」，查看命中规则和上游。临时排查可以限时暂停过滤。确认误拦后，在「自定义规则」为具体域名添加「放行」。
3. **核对接入。** 在设备上发出一次查询，再到「运行日志 → 查询记录」核对域名、来源和动作。控制台的查询测试只反映当前配置下的处理结果。

支持纯域名、Hosts 和 Adblock DNS 规则。「批量过滤规则」可用通配符、正则、例外及 `$client`、`$ctag`、`$dnstype`、`$dnsrewrite` 等修饰符。手动指定「国内」或「远程」仍会执行过滤。DNS 过滤适用于可按域名区分的广告，无法单独移除与正文共用域名的内容。

已有 AdGuard Home 配置可在「高级设置 → AdGuard Home 迁移」预览并下载报告，预览不会改写运行配置。详见[过滤设置与迁移注意事项](docs/dns-protection.md)和[本机导入命令](docs/running-and-development.md#迁移-adguard-home-配置)。

## DNS 分流三档怎么选

国内和远程规则都匹配时，哪组 DNS 优先？两组都没匹配时，又该交给谁？LynxDNS 用三档来决定。

![LynxDNS 分流三档：宽松、标准、严格](docs/screenshots/routing-modes.png)

| 模式 | 国内和远程都匹配 | 未匹配的公网域名 |
| --- | --- | --- |
| **宽松 · 日常上网少折腾** | 优先国内 DNS | 用你设置的默认 DNS，初始为国内 |
| **标准 · 拿不准就交给远程** | 优先远程 DNS | 用远程 DNS |
| **严格 · 没匹配就不查** | 优先远程 DNS | 直接拦截，部分网站可能打不开 |

自定义规则优先。标准和严格对未匹配域名的处理，需要国内、远程两组 GeoSite 分类数据都可用，否则走默认 DNS。设置入口：Web 控制台「高级设置 → 解析与防护 → 防护模式」。

## DNS 出问题，不用翻日志猜

- **查一条请求**：按域名、客户端或上游筛选，查看实际用了哪个上游、用了多久，还是命中了缓存或被规则拦截。
- **看哪组上游不稳**：控制台可查看查询趋势，以及各上游的延迟和超时次数。概览默认保留 7 天统计，可在「统计保留」设为 1–90 天。卡片、查询分布和排名共用保留周期，统计按小时归档，正常重启后保留。DNS 服务器状态继续显示上游的当前运行情况。
- **在路由器上管理**：LuCI 管理服务与监听；独立 Web 控制台可编辑上游和分流规则。支持 UDP、TCP、DoT、DoH，以及 DNS 缓存、懒缓存和广告过滤。

## 界面预览

以下是独立 Web 控制台的实际界面，查询记录使用本地演示数据。OpenWrt 上可从 LuCI「服务 → LynxDNS」进入控制台。

| 运行概览 | DNS 服务器 |
| --- | --- |
| [![运行概览](docs/screenshots/overview.png)](docs/screenshots/overview.png) | [![DNS 服务器配置](docs/screenshots/dns.png)](docs/screenshots/dns.png) |
| **自定义规则** | **查询记录** |
| [![自定义规则](docs/screenshots/rules.png)](docs/screenshots/rules.png) | [![查询记录](docs/screenshots/logs.png)](docs/screenshots/logs.png) |

## OpenWrt / iStoreOS 快速安装

> **用 iStoreOS 网页安装？** 可参考 [iStoreOS 图文教程的第二节](docs/guides/istoreos-dns/index.md)，上传 `.run` 后初始化控制台。后续章节介绍已有 AdGuard Home 环境的接法。下方是通用的 SSH 安装方式。

1. 打开 [Releases](https://github.com/lemonzhai/LynxDNS/releases)，下载目标版本的 `lynxdns_版本_all_luci.run` 和 `SHA256SUMS`。从 v1.0.4 起，新版 Release 提供 SHA-256 校验文件，且该版本的发行说明会注明打包架构与实机验证范围。
2. 在有 `sha256sum` 的电脑上核对文件。上传 `.run` 到路由器后，以 root 通过 SSH 执行安装。以下以 v1.0.45 为例。

   ```sh
   # 校验指定文件；两个文件应位于同一目录
   grep '  lynxdns_1\.0\.45_all_luci\.run$' SHA256SUMS | sha256sum -c -

   # 在路由器上执行（替换为实际上传的路径）
   sh /tmp/lynxdns_1.0.45_all_luci.run
   ```

3. 登录 LuCI，打开「服务 → LynxDNS」。首次使用时，在服务管理页点击「初始化控制台」，设置独立的管理员密码。已有控制台密码在升级后继续使用。
4. 在接管 DNS 前，从你的电脑向 `路由器IP:5334` 发起一次测试，例如 `dig @192.0.2.1 -p 5334 example.com`（把示例地址换成路由器 IP）。LynxDNS 默认不修改 DHCP 或防火墙，也不会自动替换系统 DNS；验证后再按网络拓扑调整 DNS 转发。

安装前用 `df -h /tmp /etc` 检查空间。多架构包解压会使用 `/tmp`，上传文件后建议仍有至少 200 MiB 可用；覆盖安装还需为 `/etc/lynxdns-backups/` 预留备份空间。安装器需要 LuCI 兼容层、`nixio`、`jsonc`、`curl`、`uci`、`tar`、`gzip`、`sha256sum` 和 `jsonfilter`。常见架构可自动识别；若提示需要手动选择，请查看以下命令的帮助和对应版本的发行说明。MIPS 需要同时确认字节序和浮点 ABI，不能只凭设备型号猜测。

```sh
sh /tmp/lynxdns_1.0.45_all_luci.run --help
sh /tmp/lynxdns_1.0.45_all_luci.run --arch aarch64  # 仅在确认设备架构后使用
```

历史版本可从 [Releases](https://github.com/lemonzhai/LynxDNS/releases) 选择对应标签下载；旧版文件名和安装选项以各自发行说明为准。

## 默认监听与日常运行

| 入口 | 默认设置 | 用途 |
| --- | --- | --- |
| DNS | `0.0.0.0:5334`（UDP/TCP） | DNS 客户端或转发器查询 |
| 内部 API | `127.0.0.1:5335` | 本机管理，不对公网开放 |
| 独立 Web 控制台 | `127.0.0.1:8088`；OpenWrt 安装器能安全识别管理接口时可绑定到该接口 | 初始化后使用独立密码登录；无可用管理地址时从 LuCI 打开 |

在 LuCI 的「服务 → LynxDNS → 服务管理」可以选择 DNS 接入方式。默认「关闭」，由路由器沿用原来的 DNS 路径。「作为 dnsmasq 的上游」保留 dnsmasq 的本地域名解析。「重定向 LAN 的 53 端口」需要 firewall4，会接管 LAN 的 UDP/TCP 53，启用前应关闭其他插件的 DNS 重定向。三档均可沿用现有 DHCP 地址和网关设置。

初始国内上游为 `223.5.5.5`、`119.29.29.29`，远程上游为 `tls://8.8.8.8:853`，默认解析策略为国内上游。独立控制台若使用 HTTP，仅应在可信管理网访问；不要从公网转发管理端口。

```sh
/etc/init.d/lynxdns status       # 查看进程状态
/etc/init.d/lynxdns restart      # 重启（会短暂中断 DNS）
/etc/lynxdns/lynxdns -version    # 查看内核版本
/etc/lynxdns/lynxdns -check-config
/etc/lynxdns/lynxdns -check-health  # 服务启动后检查内部 API、控制台与 DNS
```

服务的 YAML 配置保存在 `/etc/lynxdns/config.yaml`。在控制台的「运行日志」可切换查询记录和程序日志，查看程序日志也可用 `tail -n 100 /var/log/lynxdns.log`（若修改了日志路径，请使用实际路径）。在「Geo 数据」可查看数据状态并手动刷新。

### 升级和回滚

手动升级时，从 Releases 下载并校验新 `.run`，然后按安装步骤覆盖执行。覆盖安装时保留已有配置、规则和数据。如果服务原先运行，新程序必须通过健康检查才能完成切换，失败时安装器会恢复旧版本；如果服务原先停止，安装后保持停止。显式 `--rollback` 会恢复最近一次成功安装前的快照，也可能还原当时的配置与规则，执行前请备份。GitHub Releases 的 `.run` 下载与控制台内置的内核更新不是同一条通道；后者须由管理员另行配置可信签名仓库。

## 试用反馈

欢迎在 [Issues](https://github.com/lemonzhai/LynxDNS/issues) 分享你的设备型号、OpenWrt / iStoreOS 版本、LynxDNS 版本和使用的分流模式。遇到问题时，带上复现步骤和脱敏后的报错；请勿提交密码、密钥或完整查询日志。

## 文档与源码

- [更新记录](CHANGELOG.md)
- [运行与开发指南](docs/running-and-development.md)：本地启动、构建、测试与安装包制作。
- [OpenWrt 安装、升级与回滚](scripts/README-openwrt.md)：`.run` 参数、备份恢复和控制台监听行为。
- [内核开发指南](lynxdns-core/docs/LynxDNS_Kernel_Guide.md) · [内部 API](lynxdns-core/docs/LynxDNS_API_Protocol.md) · [控制台 API（OpenAPI）](docs/web-api.yaml)
- [DNS 查询演示](scripts/README-dns-demo.md) · [第三方前端组件说明](web/THIRD_PARTY_NOTICES.md)

源码目录：`lynxdns-core/` 为 Go 内核，`luci-app-lynxdns/` 为 OpenWrt 管理界面，`web/` 为独立控制台，`scripts/` 为打包和验证工具。

## 致谢与许可

感谢 [OpenWrt](https://openwrt.org/)、[miekg/dns](https://github.com/miekg/dns)、[Loyalsoldier](https://github.com/Loyalsoldier) 和 [AdGuard DNS Filter](https://github.com/AdguardTeam/AdGuardSDNSFilter) 等上游项目。LynxDNS 采用 [MIT License](LICENSE)。部署前请备份路由器配置，并结合自身网络验证 DNS 及分流策略。
