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

## 维护者：制作 `.run` 安装包

依赖 Python 3.11+、Go、Node.js 和 npm。从仓库根目录运行，下方以 `1.0.4` 为例：

```sh
python scripts/build-console-release.py --version 1.0.4 --arch all --output dist/v1.0.4
```

验证和发布时一起检查 CLI 版本、LuCI 面板版本、归档架构及主目录的 `SHA256SUMS`。`lynxdns_1.0.4_all_luci.run` 是固定资产名；`lynxdns_all_luci.run` 是内容完全相同的最新版本下载别名。版本需对应独立的 Git tag，历史 tag 与资产原样保留。

从同一个已经构建好的工作区重复打包时，可加 `--skip-web-build`。安装器会自动识别 x86_64、aarch64、ARMv7 和部分 ARMv5/v6 目标；MIPS 设备须用 `--arch` 显式指定软/硬浮点和字节序。

校验文件检测损坏，不能代替发行者签名。构建器输出用于另行签名的 TUF 目标清单，但不会创建生产签名或配置更新源。不要把测试仓库、测试密钥或本机日志与正式资产一起发布。更新通道、单架构打包和事务式恢复见 [OpenWrt 安装指南](../scripts/README-openwrt.md)。
