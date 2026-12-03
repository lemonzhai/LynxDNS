---
layout: default
title: LynxDNS 文档
description: LynxDNS 的 iStoreOS 实战指南。通过网页安装并配置 DNS 分流，核对上游与直连规则。
permalink: /
image: /guides/istoreos-dns/images/cover.png
---

# LynxDNS 文档

给 OpenWrt / iStoreOS 用的开源 DNS 分流工具。把国内和远程 DNS 分开配置，从日志看每条查询用了哪个上游。

## 家庭 DNS 分流实战

[iStoreOS 家庭 DNS 分流实战：AdGuard Home + LynxDNS + OpenClash]({{ '/guides/istoreos-dns/' | relative_url }})

从 iStoreOS 网页上传 `.run` 开始，逐步配置 DNS 查询路径，并核对实际使用的上游和网页连接规则。包含 22 张步骤图。

[![家庭 DNS 分流教程封面]({{ '/guides/istoreos-dns/images/cover.png' | relative_url }})]({{ '/guides/istoreos-dns/' | relative_url }})

## DNS 分流三档实测

[LynxDNS 宽松、标准、严格怎么选？用 3 条 DNS 查询看区别]({{ '/guides/dns-routing-modes/' | relative_url }})

用本地 DNS 上游复现两组 GeoSite 都匹配、都不匹配、只匹配远程这三种情况；附可运行测试和查询结果。
