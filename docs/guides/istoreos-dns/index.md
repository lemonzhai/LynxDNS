---
layout: default
title: "iStoreOS 家庭 DNS 分流实战：AdGuard Home + LynxDNS + OpenClash"
description: "在 iStoreOS 通过网页安装 LynxDNS，配置 AdGuard Home 上游、国内和远程 DNS 分流，以及 OpenClash 直连检查。包含 22 张步骤配图。"
permalink: /guides/istoreos-dns/
image: /guides/istoreos-dns/images/cover.png
---

# iStoreOS 家庭 DNS 分流实战：AdGuard Home + LynxDNS + OpenClash

**OpenClash 节点掉线，为什么淘宝也转圈？** 如果 AdGuard Home 把 DNS 查询全部交给 OpenClash，后者重启或上游故障，国内网站也可能拿不到地址。也有另一种情况：DNS 已经查到地址，但网页连接本身走了那个故障节点。

**这套方案把两件事分开：** AdGuard Home 接收并过滤 DNS 查询，LynxDNS 选择向哪组 DNS 查询；电脑拿到地址后，OpenClash 再按规则决定网页连接直连还是走代理。要让国内网站不被节点掉线拖累，**国内 DNS 上游必须不依赖这个节点，网站连接也必须确实命中 `DIRECT`**。只满足其中一项还不够。

> **适用范围：** 三个服务运行在同一台 iStoreOS。本例在独立 iStoreOS 24.10.8 测试机上验证了 IPv4 UDP/53 的 DNS 接入；OpenClash 使用 Redir-Host（TUN-混合）和 Rule。第五节是节点故障的自测方法，不是实测结果。没有 OpenClash 时，也可以参考 LynxDNS 安装和 AdGuard Home 上游配置。

## 一、打开一个网页，请求怎么走？

电脑打开网页时，先把域名发给 **AdGuard Home**。请求放行后，**LynxDNS 先按域名规则选国内组或远程组，再向选中的上游组发起查询**。这套配置用的是「宽松＋默认国内」：两组都匹配时优先国内，没匹配的公网域名也走默认国内；自定义规则优先。查到的 IP 经 AdGuard Home 返回电脑。

电脑拿到 IP 后发起连接，这时才由 **OpenClash** 选线路：**命中直连规则（`DIRECT`）**，就直接连网站，不经过代理节点；**命中指向代理组的规则**，就通过该组当前选中的节点访问。网页内容再沿所选线路回到电脑。**LynxDNS 选了国内 DNS，不代表网页连接也会直连。**

![从电脑发起到页面打开：LynxDNS 先选 DNS 组，OpenClash 再为网页连接选择直连或代理节点](images/dns-openclash-direct-proxy-sequence.png)

**查 DNS 要经过 OpenClash 吗？** 这套方案里，电脑到 AdGuard Home 再到 LynxDNS 的查询不由 OpenClash 接管。LynxDNS 向上游发出的流量是另一回事：**国内上游应直连，不依赖节点；远程上游是否走 OpenClash 的代理，要看路由器的出站规则**，不是选了「远程」就自动走代理。本次测试未验证远程上游的实际出站路径。

## 二、在 iStoreOS 装 LynxDNS：网页上传，自动安装

**还没装 iStoreOS？** 先看 [iStoreOS 官方安装教程](https://doc.linkease.com/zh/guide/istoreos/install.html)。AdGuard Home 和 OpenClash 的安装不在这里展开，需要时按各自项目的文档操作。

下面只装 LynxDNS。用电脑打开 iStoreOS 的管理页面就能完成，**不用 SSH，不用敲命令，也不用先改家里的 DNS 或 DHCP**。下图来自 GitHub 网页和测试环境中的 iStoreOS、LynxDNS 网页，红框标出操作位置。

### 第 1 步：从项目主页下载 `.run`

打开 [LynxDNS Releases](https://github.com/lemonzhai/LynxDNS/releases)，在目标版本的 **Assets（发行资产）** 找到 `.run` 安装包，例如 `lynxdns_版本_all_luci.run`。实际文件名以发行说明为准；截图仅指示下载位置。**别下载 `Source code` 压缩包。** 安装前建议用同一发行版提供的 `SHA256SUMS` 校验；校验文件不用上传到 iStoreOS。

![LynxDNS 项目主页的 Releases 入口，以及发行页的 .run 安装包位置](images/install-istore-shot-01-github.png)

### 第 2 步：打开 iStore → 手动安装

浏览器输入你平时登录 iStoreOS 的局域网地址。进后台后，从左侧点 **iStore**，在应用商店页面点 **「手动安装」**。不是去「系统 → 软件包」，也不是上传到固件升级页面。

![第 2 步：从 iStoreOS 的 iStore 应用商店进入手动安装](images/install-istore-shot-02-manual-tab.png)

### 第 3 步：上传 `.run`，等 iStore 自动装完

找到「离线安装」的上传区域，点 **「选择或拖放文件到此处」**，选中刚下载的 `.run` 并打开；也可以直接把文件拖进去。**上传后 iStore 会自动执行安装**，不用再去终端运行文件。等安装日志结束再关窗口；如果提示失败，先看日志里的错误，不要反复上传。只上传从 LynxDNS 官方项目下载的安装包。

![第 3 步：选择或拖入 .run，上传后等 iStore 自动安装](images/install-istore-shot-03-upload.png)

### 第 4 步：在「服务 → LynxDNS」确认运行

安装结束后刷新 iStoreOS 后台，左侧打开 **「服务 → LynxDNS」**，确认「服务进程」显示 **运行中**。如果没运行，点「启动服务」再检查；如果没有 LynxDNS 菜单，刷新后还是找不到，就回 iStore 看安装日志。

往下看同一页的 **「监听设置」**：**DNS 端口 `5334`** 是后面给 AdGuard Home 填的；**控制台端口 `8088`** 是浏览器打开管理页面用的，不是 DNS 端口。端口没有冲突的话，不用在这里改。

![第 4 步：确认 LynxDNS 运行中，并核对 DNS 端口 5334 和控制台端口 8088](images/install-istore-shot-04-service-ports.png)

### 第 5 步：初始化密码，登录 LynxDNS 控制台

第一次安装，点 **「初始化控制台」**。新标签页打开后，填写「新密码」和「确认密码」，点击「保存密码」，再用新密码登录。浏览器拦了新标签页的话，允许后回到 iStoreOS 再点一次。以前设置过密码的，直接点 **「打开 LynxDNS 控制台」**，用原来的密码登录。

![第 5 步：初始化独立密码，登录并确认 DNS 服务运行中](images/install-istore-shot-05-console.png)

进「概览」看到 **「DNS 服务 运行中」**，就可以到下一节配置上游。先用控制台查通，再接 AdGuard Home，不用一装完就切全家的 DNS。

## 三、先配 LynxDNS：国内和远程 DNS 分开填

这一步只在 LynxDNS 控制台操作，先不动全家的 DNS。

1. **配上游。** 打开「DNS 服务器」，给「国内 DNS」和「远程 DNS」各选一个路由器能访问的上游，可以直接点「添加模板」。国内组用不依赖代理节点的 DNS（例如能直连的阿里公共 DNS）；远程组可选 Cloudflare 等，前提是路由器能连通。把「默认解析」先设为「国内 DNS」，点「保存」。

   ![LynxDNS 完整界面：分别设置国内和远程上游，默认解析选国内 DNS，再保存](images/settings-lynxdns-04a-dns-full.png)
2. **更新 GeoSite。** 新装后打开「Geo 数据」，如果「GeoSite 域名库」显示「未加载」，点卡片上的「更新」，等它显示「已加载」。LynxDNS 用 GeoSite 给域名分类；GeoIP 不参与这套 DNS 分流，不用等它更新。

   ![LynxDNS 完整界面：GeoSite 域名库显示未加载时，点这张卡片的更新](images/settings-lynxdns-04b-geosite-update-full.png)

   更新完成后，**GeoSite 域名库**右上角会显示「已加载」。同一页的 **GeoIP 地址库**和**广告过滤规则**也可以顺手更新：各点「更新」，或者直接点右上角的「全部更新」。这套 DNS 分流的三种数据里只用到 GeoSite；广告过滤规则是否启用，按需设置。

   ![LynxDNS 完整界面：GeoSite 更新完成，状态为已加载](images/settings-lynxdns-04c-geosite-loaded-full.png)
3. **拿淘宝试一下。** 打开「查询测试」，输入 `www.taobao.com`，点「查询」，看解析结果和「使用上游」。这一步只验证 LynxDNS 自己能不能查、走了哪个上游；下一节再把电脑的 DNS 接进来。

   ![LynxDNS 完整界面：查询 www.taobao.com，测试机显示国内解析并使用 223.5.5.5:53](images/settings-lynxdns-04d-taobao-lookup-full.png)

## 四、接通 AdGuard Home、LynxDNS 和 OpenClash

先确认 LynxDNS 能解析，并记下原 DNS 配置。新装 AdGuard Home 的话，可以先做第 2 步测通上游，再回来切换入口。

### 第 1 步：把 DNS 入口交给 AdGuard Home

1. **先关 OpenClash 的本地 DNS 劫持。** 在「服务 → OpenClash → 插件设置 → DNS 设置」将 **「本地 DNS 劫持」设为「禁用」**，保存并应用。OpenClash 本身继续运行。本例用 **Redir-Host（TUN-混合）**，依赖 Fake-IP 的配置不要直接照抄。

   ![iStoreOS 测试机实拍：OpenClash 的本地 DNS 劫持设为禁用](images/settings-openclash-05-hijack-off-istoreos.png)

2. **再启用 AdGuard Home 重定向。** 在「服务 → AdGuard Home → 基础设置」保持「启用」勾选，「重定向」选 **「重定向53端口到AdGuardHome」**，再点页底的 **「保存并应用」**。不要另选「使用53端口替换dnsmasq」，也别让两套规则同时接管 `53`。

   ![iStoreOS 基础设置完整界面：在页面中部选择重定向53端口到AdGuardHome](images/settings-adguard-istoreos-2410-05a-redirect-full.png)

   ![iStoreOS 基础设置页底完整界面：右下角点保存并应用](images/settings-adguard-istoreos-2410-05b-apply-full.png)

   如果 AdGuard Home 的 DNS 只监听 `127.0.0.1`，先备份，再把路由器的 LAN IP 加到 `dns.bind_hosts`，不要开放到 WAN。截图里的 `1745` 是本例的内部监听端口，电脑端仍用路由器的 `53`。

### 第 2 步：AdGuard Home 上游填 LynxDNS，关闭缓存

1. 在 AdGuard Home「基础设置」点 **「AdGuardHome Web:3000」**，登录后进 **「设置 → DNS 设置」**。

   ![iStoreOS：服务 → AdGuard Home → 基础设置，点击 AdGuardHome Web:3000](images/settings-adguard-istoreos-2410-01-luci-entry.jpg)

   ![AdGuard Home 网页：从顶部设置菜单进入 DNS 设置](images/settings-adguard-istoreos-2410-02-dns-menu.jpg)

2. **上游 DNS** 只填 `127.0.0.1:5334`，**后备 DNS** 留空，其余保持原样。点 **「测试上游」**，通过后点 **「应用」**。如果两者不共享回环地址，改填 AdGuard Home 能访问的 LynxDNS 地址和 DNS 端口。

   ![同一张后台实拍：填写 LynxDNS 上游、后备留空、测试成功，再点应用](images/settings-adguard-05-upstream-test-apply-one.png)

3. 在 **「DNS 缓存配置」**取消勾选 **「启用缓存」**，点本区块的 **「保存」**。本例只在 LynxDNS 缓存，AdGuard Home 的过滤和日志照常用。

   ![AdGuard Home 后台实拍：取消启用缓存，再点本区块的保存](images/settings-adguard-05-cache-off.png)

### 第 3 步：核对日志，配置 OpenClash 分流

1. **查日志。** 用电脑发一次 DNS 查询（命令见第五节）。AdGuard Home 的「查询日志」和 LynxDNS 的「查询记录」都有同一条放行查询，就说明链路接通了。

   ![iStoreOS 测试网络实拍：AdGuard Home 收到测试电脑发来的 www.example.net 查询](images/settings-adguard-05-client-log-full.png)

2. **确认 Rule 模式。** 在 OpenClash「模式设置」选 **Rule【策略代理】**。命中 `DIRECT` 就直连，命中代理组才走节点。

   ![iStoreOS 测试机实拍：OpenClash 使用 Redir-Host（TUN-混合）与 Rule 策略代理](images/settings-openclash-05-rule-mode-istoreos.png)

3. **设置 GEO 订阅。** 打开 OpenClash 的 **「插件设置 → GEO 数据库订阅」**，两项更新时间都选「每天」：

   - **GeoIP MMDB：** 勾选自动更新，设 **3:00**，保留默认源 `Alecthw-lite-testingcf-Version`。
   - **GeoSite：** 勾选自动更新，设 **4:00**，保留默认源 `Loyalsoldier-testingcf-jsdelivr-Version`。
   - **GeoIP Dat 和 Geo ASN：** 本例不勾。如果原配置用 `geodata-mode: true` 或有 `IP-ASN` 规则，保留对应库的更新。

   ![iStoreOS 后台实拍：OpenClash GeoIP MMDB 每天 3:00、GeoSite 每天 4:00，Dat 和 ASN 不勾，更新源保留默认](images/settings-openclash-05-geo-daily-0300-0400-istoreos.png)

   点页底 **「应用配置」**。首次分别给 MMDB 和 GeoSite 点 **「检查并更新」**，再到「运行日志」确认结果。更新可能重启 OpenClash；这里更新的库不替代第三节 LynxDNS 的 GeoSite。

## 五、节点掉线，淘宝还能打开吗？

用同一台电脑对比节点正常和掉线两种情况，**OpenClash 保持运行**。

1. **查 DNS。** 在 LynxDNS「自定义规则」里把 `www.taobao.com` 指定为 **国内 DNS**。命令里的 `路由器LAN_IP` 换成你自己的路由器 LAN IP：

   ```text
   nslookup -type=A www.taobao.com. 路由器LAN_IP
   ```

   在「查询记录」确认实际用了国内上游；如果命中缓存，等过期再查。

   ![LynxDNS 自定义规则页面示意：右上角是「添加规则」入口](images/rules.png)

2. **开网页。** 用同一台电脑打开淘宝，再到 OpenClash 的连接记录确认相关连接走 **`DIRECT`（直连）**。确认测试节点确实掉线后，如果淘宝仍能打开、相关连接也走直连，就通过了这次测试。

## 六、宽松、标准、严格，到底差在哪？

国内和远程 DNS 地址在「DNS 服务器」里分开配。但最容易漏掉的是这两个问题：**一个域名两边都匹配时听谁的？一个公网域名哪边都没匹配又交给谁？** 这才是 LynxDNS 三档模式解决的事。

![宽松、标准、严格：匹配冲突和未匹配时的处理方式](images/routing-modes.png)

- **宽松：日常用，少折腾。** 两边都匹配时听国内的；都没匹配，走你设置的默认 DNS，初始设为国内。不是说所有请求都交给国内。
- **标准：拿不准的，也交给远程。** 两边都匹配时远程优先；没匹配的公网域名也走远程。前提是你的网络能访问远程上游。
- **严格：没匹配就不查。** 两边都匹配还是远程优先；没人认领的公网域名直接拦。某个网站突然打不开时，别急着换 DNS，先去查询记录看是不是这档拦的。

入口：**「高级设置 → 解析与防护 → 防护模式」**。自定义规则优先；标准和严格模式下，两组 GeoSite 数据不全时，未匹配的公网域名仍走默认 DNS。日常先用 **宽松 + 默认国内 DNS**，有需要再加规则。

想看同一批域名在三档下的实际应答，以及 GeoSite 分类缺失时的变化？看 [LynxDNS 三档 DNS 分流实测]({{ '/guides/dns-routing-modes/' | relative_url }})。

## 七、上线前检查三件事

- **DNS 入口别接错。** DHCP 里填路由器 LAN IP，不加端口。设备查 `53`，由 AdGuard Home 接收；`5334` 留给 AdGuard Home 查 LynxDNS。
- **别绕成回环。** dnsmasq 如果转发给 LynxDNS，LynxDNS 的上游就别指回 dnsmasq。
- **解析正常，不代表网页直连。** 网站还转圈，先看 OpenClash 的连接记录。DNS 日志没记录，再检查浏览器安全 DNS 和设备的 IPv6 DNS。

切换前记下原配置，先用一台电脑测常用网站和内网域名。不正常就还原 DNS 和流量规则，不用卸载。
