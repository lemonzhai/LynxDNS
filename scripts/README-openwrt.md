# OpenWrt 安装、升级与回滚

从 [GitHub Releases](https://github.com/lemonzhai/LynxDNS/releases) 下载所需版本的 `.run` 和校验文件。以下参数适用于 v1.0.4 及使用当前打包器的安装包；旧版参数请以其发行说明为准。若从源码构建，推荐按[运行与开发指南](../docs/running-and-development.md)先构建并嵌入 Web 资源。

### 可选：手动打包单架构

构建好 Web 静态资源后，用模块声明的 Go 版本编译所需架构，并显式传入二进制：

```powershell
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
go -C lynxdns-core build -trimpath -o ../temp/lynxdns-x86_64 ./cmd/lynxdns
python scripts/build-openwrt-installer.py --binary x86_64=temp/lynxdns-x86_64 --output dist/lynxdns_x86_64.run
```

多个架构可重复传入 `--binary ARCH=PATH`。参数名见脚本；只有实际提供的二进制会进入安装包。程序使用私有备份、SHA-256 内容清单及前端内容版本路径。清单用于检测损坏，不是发行者签名。

### 安装器参数

在 OpenWrt 上操作（用实际下载的文件名替换 `lynxdns_x86_64.run`）：

```sh
sh lynxdns_x86_64.run --help
sh lynxdns_x86_64.run # 自动识别架构及管理接口
sh lynxdns_x86_64.run --lan-http # 从 lan 动态获取控制台监听地址
sh lynxdns_x86_64.run --management-interface DNS # 明确指定 OpenWrt 逻辑接口
sh lynxdns_x86_64.run --keep-web-listener # 跳过旧默认监听的自动迁移
sh lynxdns_x86_64.run --keep-api-listener # 仅在已有外部程序依赖自定义 API 地址时使用
sh lynxdns_x86_64.run --rollback
sh lynxdns_x86_64.run --uninstall
```

需要 root、LuCI 兼容层、nixio/jsonc、curl、uci、tar、gzip、sha256sum 和 jsonfilter。覆盖升级时，安装包会在停服务前检查归档、架构、现有 YAML 和 LuCI 控制器语法，在 `/etc/lynxdns-backups/backup.*` 保存私有备份，再替换程序。现有 YAML 配置项、规则、Geo 数据和开机启动设置保留；旧 YAML 首次启动时可能补齐新字段。首次安装默认启动；覆盖升级时，之前停止的服务保持停止。对于运行中的服务，新进程须通过内部 API、控制台就绪及 DNS UDP/TCP 检查，失败时恢复原文件和启停状态。显式回滚恢复最近一次成功安装前的快照；它也会恢复当时的配置、规则和 Geo 数据，之后的修改应先备份。卸载保留配置、规则、数据和备份。安装、升级、回滚和卸载只清理 LuCI 菜单缓存；若 LynxDNS 的 LuCI 权限文件发生变化，则用 `rpcd reload` 更新权限并保留现有 LuCI 登录会话。

1.0.45 的 `.run` 安装器在服务已经启动、接口尚未就绪时最多检查 60 次，两次检查间隔 1 秒。第 12 次仍在加载时会提示继续等待。服务没有运行时不会进入延长等待，启动后仍需通过版本、API、控制台和启用的 DNS UDP/TCP 检查。检查失败会触发安装器的原有回退流程。此改动仅针对手动安装包。

可用 `sh scripts/test-installer-health.sh` 在本地模拟服务就绪、启动延迟、进程退出和超时。测试只读取检查函数，不会执行安装或更改路由器。

发布包中包含的架构不等于均通过实机验证；请查看对应 Release 的验证范围。SHA-256 用于核对下载和传输内容。升级前建议另行备份配置，并安排短暂的 DNS 维护窗口。

### 独立控制台构建与内核更新

用 `python scripts/build-console-release.py --version 1.0.45 --arch all --output dist/v1.0.45` 构建多架构 OpenWrt `.run`、校验文件和待签名目标清单。只需 x86_64 或 aarch64 时可指定对应 `--arch`。脚本执行 `npm ci` 后构建静态文件，再构建嵌入静态文件的 Go 二进制。

全新安装及使用旧默认回环监听 `127.0.0.1:8088` 的升级，会在防火墙允许输入的 `lan` 区域里自动选择管理接口。优先选择区域内已就绪的标准 `lan` 接口，或唯一可用的自定义逻辑接口（例如 `DNS`）。控制台地址为 `http://<管理接口当前IP>:8088/`，无需证书，之后自动跟随该接口的 IPv4，不需要重启 DNS。无法安全确定接口，或接口暂时没有私有 IPv4 时，从 LuCI 打开即可。脚本不修改防火墙。已有手动监听、非默认端口、管理接口、证书及 HTTPS 代理会保留；旧版手工设置了同样的回环默认值并希望保持时，可用 `--keep-web-listener`。显式使用 `--lan-http` 或 `--management-interface DNS` 会将 Web 端口设为 8088，并清除配置中的 TLS 证书路径和 HTTPS 代理设置，但不删除证书文件。HTTP 不加密密码和会话，仅用于可信管理网。首次安装后，在 LuCI 的服务管理点击「初始化控制台」，会在独立端口打开密码设置页。授权凭证一分钟内有效，只能使用一次；局域网控制台不能直接用公开的初始密码取得设置权限。无可用管理 IP 或保留回环监听时，首次设置仍从 LuCI 进入。

升级会逐组保留已有的国内 DNS、远程 DNS 和引导 DNS（含顺序），只给缺失、空列表或 `null` 的组填充默认值。

内部 API 默认由路由器本机通过 `127.0.0.1:5335` 访问。`.run` 覆盖升级时会把旧 API 地址迁到 `127.0.0.1`，保留原 API 端口和密钥；如果已有其他设备直接调用自定义 API 地址，升级时加 `--keep-api-listener`。LuCI 的监听设置只编辑 DNS 地址、DNS 端口和控制台端口，保存时保留已配置的管理接口、控制台地址和 HTTPS 设置。

也可在 LuCI「控制台登录」直接设置密码。已有密码在升级后继续使用。监听在回环地址时，LuCI 经私有套接字转发，沿用管理页面的协议，要求 LuCI 权限和控制台独立登录；未设置密码时可通过此受保护入口用 `root` / `admin` 登录并设置密码。本机可向 `lynxdns -config /etc/lynxdns/config.yaml -console-set-password` 的标准输入传入一行密码；通过命令行重设后重启服务使旧会话失效。

控制台的一键更新针对自管 OpenWrt 安装。正式发布时在 `/etc/lynxdns/updates/` 离线部署生产 TUF 的 `root.json`，用 `settings.json` 指定受控 HTTPS 仓库（`{"repository":"https://发行仓库地址"}`），私有镜像可另放 `repository-ca.pem`。从构建产物取得 `unsigned-target*.json` 的目标路径和 `custom` 元数据，由有权限的发行人员用生产 TUF 仓库签名发布；构建脚本不生成生产密钥或发布制品。仓库使用 `metadata/` 与 `targets/`，开启 consistent snapshot。下载、验签和预检在旧服务上运行，切换后由独立执行器检查 DNS 和控制台。失败时恢复旧版本，切换期间意外断开可从 LuCI 查询结果。`cmd/update-lab-repository` 只生成测试用签名元数据，不得用于生产发行。
