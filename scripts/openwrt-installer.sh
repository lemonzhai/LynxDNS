#!/bin/sh
# Appended archive is produced by build-openwrt-installer.py.
set -eu
umask 077
mode=install
lan_http=0
keep_web_listener=0
keep_api_listener=0
management_interface=lan
arch=
install_tmp=
rollback_dir=
pending=0
lock_dir=/var/lock/lynxdns-run-installer
locked=0
backup_root=/etc/lynxdns-backups
acl_file=/usr/share/rpcd/acl.d/luci-app-lynxdns.json
managed='etc/lynxdns etc/config/lynxdns etc/init.d/lynxdns usr/libexec/lynxdns-dns-access www/luci-static/resources/view/lynxdns www/luci-static/lynxdns.css usr/lib/lua/luci/controller/lynxdns.lua usr/share/rpcd/acl.d/luci-app-lynxdns.json usr/share/luci/menu.d/luci-app-lynxdns.json'

luci_acl_checksum() {
    if [ -f "$acl_file" ]; then sha256sum < "$acl_file"; else echo missing; fi
}
refresh_luci() {
    local current_acl
    rm -f /tmp/luci-indexcache /tmp/luci-indexcache.* || return 1
    if [ -d /tmp/luci-modulecache ]; then rm -rf /tmp/luci-modulecache || return 1; fi
    current_acl=$(luci_acl_checksum) || return 1
    if [ "$1" != "$current_acl" ]; then
        # Reload re-reads permissions and restores active LuCI sessions.
        # A full rpcd restart would drop logins throughout the router UI.
        /etc/init.d/rpcd reload || { echo 'Could not reload LuCI permissions.' >&2; return 1; }
    fi
}
valid_management_name() {
    case "$1" in ''|[!A-Za-z0-9_]*|*[!A-Za-z0-9_.-]*) return 1 ;; esac
    [ "${#1}" -le 64 ]
}
management_interface_exists() {
    ubus call "network.interface.$1" status >/dev/null 2>&1
}
interface_private_ipv4() {
    [ "$(printf '%s' "$1" | jsonfilter -e '@.up')" = true ] || return 1
    for ip in $(printf '%s' "$1" | jsonfilter -e '@["ipv4-address"][*].address'); do
        case "$ip" in
            10.*|172.1[6-9].*|172.2[0-9].*|172.3[0-1].*|192.168.*) printf '%s\n' "$ip"; return 0 ;;
        esac
    done
    return 1
}
# The firewall zone is the trust signal; interface names and default routes
# alone cannot distinguish a management network from a private WAN or guest.
find_management_interface() (
    set -f
    pending_firewall=$(uci -q changes firewall) || return 1
    [ -z "$pending_firewall" ] || return 1
    trusted= untrusted= known= active= index=0
    while [ "$(uci -q get "firewall.@zone[$index]" || true)" = zone ]; do
        section="firewall.@zone[$index]"
        zone=$(uci -q get "$section.name" || true)
        networks=$(uci -q get "$section.network" || true)
        policy=$(uci -q get "$section.input" || uci -q get 'firewall.@defaults[0].input' || true)
        if [ "$zone" = lan ] && [ "$policy" = ACCEPT ]; then
            trusted="$trusted $networks"
        else
            untrusted="$untrusted $networks"
        fi
        index=$((index + 1))
    done
    # Normalize UCI list whitespace before exact membership checks.
    set -- $untrusted
    untrusted="$*"
    for iface in $trusted; do
        valid_management_name "$iface" || continue
        case "$iface" in wan|wan6|loopback) continue ;; esac
        case " $untrusted $known " in *" $iface "*) continue ;; esac
        status=$(ubus call "network.interface.$iface" status 2>/dev/null) || continue
        known="$known $iface"
        if interface_private_ipv4 "$status" >/dev/null; then
            if [ "$iface" = lan ]; then printf '%s\n' "$iface"; return 0; fi
            active="$active $iface"
        fi
    done
    set -- $active
    if [ "$#" = 1 ]; then printf '%s\n' "$1"; return 0; fi
    [ "$#" = 0 ] || return 1
    # A trusted interface can gain a private address after installation.
    case "$known " in *' lan '*) printf '%s\n' lan; return 0 ;; esac
    set -- $known
    [ "$#" = 1 ] || return 1
    printf '%s\n' "$1"
)
legacy_default_web_listener() {
    [ "$(printf '%s' "$1" | jsonfilter -e '@.web.addr')" = 127.0.0.1 ] &&
    [ "$(printf '%s' "$1" | jsonfilter -e '@.web.port')" = 8088 ] &&
    [ -z "$(printf '%s' "$1" | jsonfilter -e '@.web.interface')" ] &&
    [ -z "$(printf '%s' "$1" | jsonfilter -e '@.web.tls_cert')" ] &&
    [ -z "$(printf '%s' "$1" | jsonfilter -e '@.web.tls_key')" ] &&
    [ "$(printf '%s' "$1" | jsonfilter -e '@.web.proxy_https')" = false ] &&
    [ "$(printf '%s' "$1" | jsonfilter -e '@.web.fixed_listener')" = false ]
}
service_running() {
    [ -x /etc/init.d/lynxdns ] && /etc/init.d/lynxdns running
}
wait_running() {
    for attempt in 1 2 3 4 5; do
        if service_running; then return 0; fi
        sleep 1
    done
    return 1
}
# Loading cached subscriptions and GeoSite precedes the listeners. Allow extra
# probes only for a running service. A live PID alone never means it is ready.
wait_healthy() {
    local attempt
    attempt=1
    while [ "$attempt" -le 60 ]; do
        if service_running; then
            if "$binary" -config "$cfg" -check-health >/dev/null 2>&1; then
                if [ "$attempt" -gt 12 ]; then
                    echo "LynxDNS passed all health checks on attempt $attempt."
                fi
                return 0
            fi
        elif [ "$attempt" -ge 12 ]; then
            return 1
        fi
        if [ "$attempt" -eq 12 ]; then
            echo 'LynxDNS is running. Waiting for API, console and DNS readiness...'
        fi
        [ "$attempt" -eq 60 ] || sleep 1
        attempt=$((attempt + 1))
    done
    return 1
}
stop_service() {
    if [ -x /etc/init.d/lynxdns ]; then
        /etc/init.d/lynxdns stop >/dev/null 2>&1 || true
        for attempt in 1 2 3 4 5; do
            if ! service_running && ! pidof lynxdns >/dev/null 2>&1; then
                /etc/init.d/lynxdns disable
                return $?
            fi
            sleep 1
        done
        echo 'The previous service did not stop.' >&2
        return 1
    fi
    if pidof lynxdns >/dev/null 2>&1; then
        echo 'Stop the unmanaged LynxDNS process first.' >&2
        return 1
    fi
    return 0
}
remove_managed() {
    # Only fixed application-owned paths can reach this removal operation.
    for item in $managed; do rm -rf "/$item" || return 1; done
}
restore_backup() {
    local previous_acl
    [ -d "$rollback_dir" ] && [ ! -L "$rollback_dir" ] || return 1
    [ -s "$rollback_dir/files.tgz" ] || return 1
    (cd "$rollback_dir" && sha256sum -c SHA256SUMS >/dev/null) || return 1
    previous_acl=$(luci_acl_checksum) || return 1
    stop_service || return 1
    remove_managed || return 1
    tar -xzf "$rollback_dir/files.tgz" -C / || return 1
    if [ -x /etc/init.d/lynxdns ]; then
        if [ "$(cat "$rollback_dir/boot-enabled")" = 1 ]; then /etc/init.d/lynxdns enable || return 1; fi
        if [ "$(cat "$rollback_dir/running")" = 1 ]; then
            /etc/init.d/lynxdns start && wait_running || return 1
        fi
    fi
    refresh_luci "$previous_acl"
}
finish() {
    result=$?
    trap - EXIT INT TERM
    if [ "$pending" = 1 ]; then
        echo 'Installation failed; restoring the previous application state.' >&2
        if ! restore_backup; then echo "Automatic rollback failed; backup: $rollback_dir" >&2; fi
    fi
    if [ -n "$install_tmp" ]; then rm -rf "$install_tmp"; fi
    if [ "$locked" = 1 ]; then rmdir "$lock_dir"; fi
    exit "$result"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

while [ $# -gt 0 ]; do
    case "$1" in
        --arch) [ $# -ge 2 ] || exit 2; arch=$2; shift 2 ;;
        --lan-http) lan_http=1; shift ;;
        --keep-web-listener) keep_web_listener=1; shift ;;
        --keep-api-listener) keep_api_listener=1; shift ;;
        --management-interface)
            [ "$#" -ge 2 ] || { echo 'Missing management interface name.' >&2; exit 2; }
            management_interface=$2; lan_http=1; shift 2 ;;
        --rollback) mode=rollback; shift ;;
        --uninstall) mode=uninstall; shift ;;
        --help) echo 'Usage: sh installer.run [--arch ARCH] [--lan-http | --management-interface NAME | --keep-web-listener] [--keep-api-listener], or: sh installer.run --rollback | --uninstall'; echo 'Uninstall preserves config, rules, data, and private rollback backups.'; exit 0 ;;
        *) echo "Unknown option: $1" >&2; exit 2 ;;
    esac
done
if [ "$mode" != install ] && { [ "$lan_http" = 1 ] || [ "$keep_web_listener" = 1 ] || [ "$keep_api_listener" = 1 ]; }; then
    echo 'Listener options can only be used while installing or upgrading.' >&2
    exit 2
fi
if [ "$lan_http" = 1 ] && [ "$keep_web_listener" = 1 ]; then
    echo 'Choose either a management interface or --keep-web-listener.' >&2
    exit 2
fi

[ "$(id -u)" = 0 ] || { echo 'Root is required.' >&2; exit 1; }
[ -f /etc/openwrt_release ] || { echo 'An OpenWrt system is required.' >&2; exit 1; }

mkdir -p /var/lock
if ! mkdir "$lock_dir" 2>/dev/null; then echo 'Another LynxDNS .run operation is in progress.' >&2; exit 1; fi
locked=1

if [ "$mode" = rollback ]; then
    rollback_dir=$(cat "$backup_root/latest")
    case "$rollback_dir" in
        "$backup_root"/backup.*) [ "${rollback_dir%/*}" = "$backup_root" ] || exit 1 ;;
        *) exit 1 ;;
    esac
    restore_backup
    echo "Rollback complete: $rollback_dir"
    exit 0
fi
if [ "$mode" = uninstall ]; then
    previous_acl=$(luci_acl_checksum)
    stop_service
    # Keep user configuration and data, but remove the executable and UI.
    for item in $managed; do
        case "$item" in etc/lynxdns|etc/config/lynxdns) ;;
        *) rm -rf "/$item" ;;
        esac
    done
    rm -f /etc/lynxdns/lynxdns
    if [ -f /etc/config/lynxdns ]; then uci set lynxdns.main.enabled=0; uci commit lynxdns; fi
    refresh_luci "$previous_acl"
    echo 'Uninstalled. Configuration, rules, data, and backups were preserved.'
    exit 0
fi

for tool in uci lua curl tar gzip sha256sum pidof jsonfilter; do
    command -v "$tool" >/dev/null || { echo "Missing dependency: $tool" >&2; exit 1; }
done
[ -f /usr/lib/lua/luci/dispatcher.lua ] || { echo 'Install luci-compat first.' >&2; exit 1; }
lua -e 'require "nixio"; require "luci.jsonc"' || exit 1
if [ -z "$arch" ]; then
    case "$(uname -m)" in
        x86_64) arch=x86_64 ;;
        aarch64) arch=aarch64 ;;
        armv7l) arch=armv7 ;;
        armv5*|armv6*) arch=arm ;;
        *) echo 'Use --arch to select this architecture explicitly.' >&2; exit 1 ;;
    esac
fi
case "$arch" in x86_64|aarch64|armv7|arm|mipsel-softfloat|mipsel-hardfloat|mips-softfloat|mips-hardfloat) ;; *) exit 2 ;; esac
install_tmp=$(mktemp -d /tmp/lynxdns-install.XXXXXX)
sed '1,/^__ARCHIVE_BELOW__$/d' "$0" > "$install_tmp/payload.gz"
gzip -t "$install_tmp/payload.gz"
tar -tzf "$install_tmp/payload.gz" > "$install_tmp/contents"
if grep -Eq '(^/|(^|/)\.\.(/|$))' "$install_tmp/contents"; then echo 'Invalid archive paths.' >&2; exit 1; fi
tar -xzf "$install_tmp/payload.gz" -C "$install_tmp"
(cd "$install_tmp" && sha256sum -c SHA256SUMS >/dev/null)
app="$install_tmp/luci-app-lynxdns"
binary="$install_tmp/lynxdns-core/bin/lynxdns-$arch"
[ -f "$binary" ] || { echo "No packaged binary for $arch" >&2; exit 1; }
chmod 755 "$binary"
"$binary" -version
cfg=/etc/lynxdns/config.yaml
candidate_cfg="$cfg"
console_interface=
if [ ! -f "$cfg" ]; then candidate_cfg="$install_tmp/lynxdns-core/config.yaml"; fi
"$binary" -config "$candidate_cfg" -check-config
existing_settings=$("$binary" -config "$candidate_cfg" -platform-settings get)
api_addr=$(printf '%s' "$existing_settings" | jsonfilter -e '@.api.addr')
api_port=$(printf '%s' "$existing_settings" | jsonfilter -e '@.api.port')
api_migrate=0
if [ "$keep_api_listener" = 0 ] && [ "$api_addr" != 127.0.0.1 ]; then
    api_addr=127.0.0.1
    api_migrate=1
fi
if [ "$lan_http" = 1 ]; then
    valid_management_name "$management_interface" || { echo 'Invalid management interface name.' >&2; exit 2; }
    management_interface_exists "$management_interface" || {
        echo "OpenWrt management interface not found: $management_interface" >&2
        exit 1
    }
    console_interface=$management_interface
elif [ "$keep_web_listener" = 0 ]; then
    if [ "$candidate_cfg" != "$cfg" ] || legacy_default_web_listener "$existing_settings"; then
        if ! console_interface=$(find_management_interface); then
            console_interface=
            echo 'No unambiguous trusted LAN interface; open the console from LuCI.'
        fi
    fi
fi
LYNX_LUA_CHECK="$app/luasrc/controller/lynxdns.lua" lua -e 'assert(loadfile(os.getenv("LYNX_LUA_CHECK")))'
if [ -n "$(uci changes lynxdns 2>/dev/null)" ]; then
    echo 'Save or discard pending LynxDNS UCI changes before installing.' >&2
    exit 1
fi
if [ -x /etc/lynxdns/lynxdns ] && [ -s /etc/lynxdns/updates/latest ]; then
    job=$(/etc/lynxdns/lynxdns -config "$cfg" -update-status) || exit 1
    phase=$(printf '%s' "$job" | jsonfilter -e '@.phase')
    case "$phase" in
        queued|downloading|validating|backing_up|switching|checking|restoring)
            echo 'Wait for the console update or rollback to finish.' >&2; exit 1 ;;
    esac
fi

previous_acl=$(luci_acl_checksum)
mkdir -p "$backup_root"
chmod 700 "$backup_root"
rollback_dir=$(mktemp -d "$backup_root/backup.XXXXXX")
was_running=0
was_boot=0
if service_running; then was_running=1; fi
if [ -x /etc/init.d/lynxdns ] && /etc/init.d/lynxdns enabled; then was_boot=1; fi
printf '%s\n' "$was_running" > "$rollback_dir/running"
printf '%s\n' "$was_boot" > "$rollback_dir/boot-enabled"
: > "$rollback_dir/paths"
for item in $managed; do [ ! -e "/$item" ] || printf '%s\n' "$item" >> "$rollback_dir/paths"; done
tar -czf "$rollback_dir/files.tgz" -C / -T "$rollback_dir/paths"
(cd "$rollback_dir" && sha256sum files.tgz > SHA256SUMS)
launch=$was_running
boot=$was_boot
enabled=$(uci -q get lynxdns.main.enabled || echo 0)
if [ ! -s "$rollback_dir/paths" ]; then
    launch=1
    boot=1
    enabled=1
fi
# A previously running service remains runnable even if its old UCI state was inconsistent.
if [ "$launch" = 1 ]; then enabled=1; fi
pending=1
stop_service
mkdir -p /etc/lynxdns/data /etc/config /etc/init.d
cp "$binary" /etc/lynxdns/lynxdns.new
chmod 755 /etc/lynxdns/lynxdns.new
mv /etc/lynxdns/lynxdns.new /etc/lynxdns/lynxdns
if [ ! -f "$cfg" ]; then cp "$candidate_cfg" "$cfg"; fi
chmod 600 "$cfg"
# The service is stopped and the original config is already in the rollback backup.
"$binary" -config "$cfg" -platform-settings fill-dns
if [ "$api_migrate" = 1 ]; then
    printf '{"api":{"addr":"127.0.0.1","port":%s}}\n' "$api_port" |
        "$binary" -config "$cfg" -platform-settings set
fi
if [ -n "$console_interface" ]; then
    printf '{"web":{"addr":"127.0.0.1","interface":"%s","port":8088,"tls_cert":"","tls_key":"","proxy_https":false}}\n' "$console_interface" |
        "$binary" -config "$cfg" -platform-settings set
fi
if [ ! -f /etc/config/lynxdns ]; then cp "$app/root/etc/config/lynxdns" /etc/config/lynxdns; fi
cp "$app/root/etc/init.d/lynxdns" /etc/init.d/lynxdns
chmod 755 /etc/init.d/lynxdns
mkdir -p /usr/libexec
cp "$app/root/usr/libexec/lynxdns-dns-access" /usr/libexec/lynxdns-dns-access
for pair in 'htdocs/luci-static/resources/view/lynxdns:www/luci-static/resources/view/lynxdns' 'htdocs/luci-static/lynxdns.css:www/luci-static/lynxdns.css' 'luasrc/controller/lynxdns.lua:usr/lib/lua/luci/controller/lynxdns.lua' 'root/usr/share/rpcd/acl.d/luci-app-lynxdns.json:usr/share/rpcd/acl.d/luci-app-lynxdns.json' 'root/usr/share/luci/menu.d/luci-app-lynxdns.json:usr/share/luci/menu.d/luci-app-lynxdns.json'; do
    src=${pair%%:*}; dst=${pair#*:}
    mkdir -p "$(dirname "/$dst")"
    rm -rf "/$dst.new"
    cp -R "$app/$src" "/$dst.new"
    if [ -d "/$dst.new" ]; then
        find "/$dst.new" -type d -exec chmod 755 '{}' ';'
        find "/$dst.new" -type f -exec chmod 644 '{}' ';'
    else
        chmod 644 "/$dst.new"
    fi
    rm -rf "/$dst"
    mv "/$dst.new" "/$dst"
done
uci set lynxdns.main.enabled="$enabled"
uci set lynxdns.api=api
uci set lynxdns.api.addr="$api_addr"
uci set lynxdns.api.port="$api_port"
# The read ACL permits this UCI package; credentials belong only in private YAML.
uci -q delete lynxdns.api.secret || true
uci commit lynxdns
if [ "$boot" = 1 ]; then /etc/init.d/lynxdns enable; fi
if [ "$launch" = 1 ]; then
    /etc/init.d/lynxdns start
    wait_healthy || { echo 'The new service did not pass API, console and DNS checks.' >&2; exit 1; }
else
    echo 'Service was stopped before installation and remains stopped.'
fi
refresh_luci "$previous_acl"
printf '%s\n' "$rollback_dir" > "$backup_root/latest.new"
mv "$backup_root/latest.new" "$backup_root/latest"
pending=0
echo "Installation complete ($arch); backup: $rollback_dir"
if [ "$api_migrate" = 1 ]; then
    echo "Internal API now listens on 127.0.0.1:$api_port."
fi
if [ -n "$console_interface" ]; then
    console_ipv4=
    if console_status=$(ubus call "network.interface.$console_interface" status 2>/dev/null); then
        console_ipv4=$(interface_private_ipv4 "$console_status" || true)
    fi
    if [ -n "$console_ipv4" ]; then
        echo "Console: http://$console_ipv4:8088/ ($console_interface). For first-time setup, click Initialize console in LuCI to open this port."
    else
        echo "Console: open from LuCI. HTTP port 8088 will follow interface $console_interface when a private IPv4 is available."
    fi
fi
exit 0
__ARCHIVE_BELOW__
