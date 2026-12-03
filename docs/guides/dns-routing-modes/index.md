---
layout: default
title: "LynxDNS 宽松、标准、严格怎么选？用 3 条 DNS 查询看区别"
description: "用两台本地 DNS 测试上游和三条查询，复现 LynxDNS 宽松、标准、严格的分流结果，解释 GeoSite 缺失和 NXDOMAIN。"
permalink: /guides/dns-routing-modes/
image: /guides/istoreos-dns/images/routing-modes.png
---

# LynxDNS 宽松、标准、严格怎么选？用 3 条 DNS 查询看区别

**家里日常用，先选「宽松 + 默认国内 DNS」；希望没认出来的域名也交给远程 DNS，选「标准」；只有明确想拦住未分类域名，才选「严格」。** 三档的区别不是查询速度，而是两组 GeoSite 规则发生冲突或都没匹配时，LynxDNS 会问哪个上游。

## 三条域名，分别会问谁？

下面是在 **防护开启、默认国内 DNS、国内和远程两组 GeoSite 分类都已加载** 的条件下，逐档发出 A 记录查询得到的结果。

| 测试域名 | GeoSite 匹配情况 | 宽松 | 标准 | 严格 |
| --- | --- | --- | --- | --- |
| `overlap.example.com` | 国内、远程都匹配 | 国内 | 远程 | 远程 |
| `unmatched.example.com` | 两组都没匹配 | 国内（本次默认组） | 远程 | 返回 `NXDOMAIN`，不查询上游 |
| `remote-only.example.com` | 只匹配远程 | 远程 | 远程 | 远程 |

**最容易误会的是「宽松」：** 它不是强制所有域名走国内。第三条查询只匹配远程，宽松模式照样走远程。第一条如果改成只匹配国内，在没有自定义规则拦截的前提下，即使开标准或严格，也不会被强行交给远程。

## 怎么验证不是碰巧答对？

这次测的是 **LynxDNS 1.0.4 的源码解析器**，不是线上速度对比，也没有把 `example.com` 下的示例域名发给公网 DNS。测试在本机启动两个 UDP DNS 上游，分别回 `192.0.2.1` 和 `192.0.2.2`，用一份固定的 GeoSite 测试数据控制域名分类；关闭缓存和广告过滤，不加自定义规则。每次既检查 DNS 应答和 LynxDNS 的查询记录，也核对两组上游实际收到的 UDP 请求数。

以下摘自测试输出，保留了三档对同一个未匹配域名的结果：

```text
mode=loose domain=unmatched.example.com. upstream=domestic status=NOERROR answer=192.0.2.1 matches=default_policy udp_requests=1
mode=standard domain=unmatched.example.com. upstream=remote status=NOERROR answer=192.0.2.2 matches=leak_protection:standard udp_requests=1
mode=strict domain=unmatched.example.com. upstream=none status=NXDOMAIN answer=- matches=leak_protection:strict udp_requests=0
```

最后一条的 `NXDOMAIN` 是 LynxDNS 主动返回的：**两组上游都没收到请求**，不是远程 DNS 查不到。额外做了一组对照：只加载国内分类、缺少远程分类时，标准和严格对这条未匹配查询都回退到默认国内 DNS。所以刚装好没有加载 GeoSite 时，单看「严格」两个字，不能判断这条请求一定会被拦。

想复现，可以在电脑上下载 [LynxDNS 源码](https://github.com/lemonzhai/LynxDNS)，用项目 `go.mod` 要求的 Go 工具链运行 [同一份测试](https://github.com/lemonzhai/LynxDNS/blob/main/lynxdns-core/internal/resolver/routing_modes_test.go)：

```sh
cd lynxdns-core
go test ./internal/resolver -run '^TestRoutingModesWithGeoSite$' -count=1 -v
```

## 在路由器上怎么选、怎么核对？

1. 在 LynxDNS 的 **「高级设置 → 解析与防护 → 防护模式」**选档；「宽松」使用的默认上游到 **「DNS 服务器 → 默认解析」**核对。
2. 到 **「Geo 数据」**确认 GeoSite 已加载，再用一台电脑查询几个常用域名。在 **「运行日志 → 查询记录」**看实际使用的上游和动作；如果是缓存命中，换一条未缓存的查询再看。
3. **严格模式下某个常用域名突然查不到**，先看日志有没有防泄漏拦截，再决定是否给这个域名单独加规则。自定义规则优先，不用为了单个域名把全家切到另一档。

要把 LynxDNS 接入已有的 AdGuard Home 和 OpenClash，接着看 [iStoreOS 家庭 DNS 分流图文教程]({{ '/guides/istoreos-dns/' | relative_url }})。**LynxDNS 选的是 DNS 上游；网页连接是否直连，要另看 OpenClash 连接记录。**
