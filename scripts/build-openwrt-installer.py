"""Package explicit prebuilt Go binaries with the current LuCI sources."""
import argparse
import hashlib
import io
import json
import re
import tarfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
p = argparse.ArgumentParser()
p.add_argument('--binary', action='append', required=True, metavar='ARCH=PATH')
p.add_argument('--output', type=Path, required=True)
p.add_argument('--installer', type=Path, default=ROOT/'scripts/openwrt-installer.sh')
p.add_argument('--panel-version', help='Set the packaged LuCI panel version')
args = p.parse_args()
if args.panel_version is not None and not re.fullmatch(r'(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})', args.panel_version):
    p.error('Panel version must be a stable x.y.z version')
files = {}
for value in args.binary:
    arch, source = value.split('=', 1)
    if arch not in ['x86_64','aarch64','armv7','arm','mipsel-softfloat','mipsel-hardfloat','mips-softfloat','mips-hardfloat']:
        p.error('Unsupported architecture')
    files['lynxdns-core/bin/lynxdns-'+arch] = (Path(source).read_bytes(), 0o755)
files['lynxdns-core/config.yaml'] = ((ROOT/'lynxdns-core/configs/config.yaml').read_bytes().replace(b'\r\n',b'\n'), 0o600)
for sub in ['root','htdocs','luasrc']:
    for file in (ROOT/'luci-app-lynxdns'/sub).rglob('*'):
        if file.is_file():
            name = 'luci-app-lynxdns/'+file.relative_to(ROOT/'luci-app-lynxdns').as_posix()
            mode = 0o755 if '/etc/init.d/' in name or '/etc/uci-defaults/' in name else 0o644
            files[name] = (file.read_bytes().replace(b'\r\n',b'\n'), mode)
if args.panel_version is not None:
    controller = 'luci-app-lynxdns/luasrc/controller/lynxdns.lua'
    data, mode = files[controller]
    data, replacements = re.subn(rb'^local PANEL_VERSION = "[^"\n]+"$',
                                 f'local PANEL_VERSION = "{args.panel_version}"'.encode('ascii'),
                                 data, flags=re.MULTILINE)
    if replacements != 1:
        p.error('Could not locate a unique LuCI panel version')
    files[controller] = (data, mode)
# LuCI's global resource version does not change when only this app is upgraded.
# A content-derived module path prevents browsers from reusing the old view code.
view_prefix = 'luci-app-lynxdns/htdocs/luci-static/resources/view/lynxdns/'
views = {name:entry for name,entry in files.items() if name.startswith(view_prefix) and name.endswith('.js')}
css_name = 'luci-app-lynxdns/htdocs/luci-static/lynxdns.css'
revision = 'v' + hashlib.sha256(b''.join(views[name][0] for name in sorted(views)) + files[css_name][0]).hexdigest()[:16]
for name,entry in views.items():
    data, mode = entry
    data = data.replace(b'require view.lynxdns.ui as app', ('require view.lynxdns.'+revision+'.ui as app').encode())
    data = data.replace(b'/luci-static/lynxdns.css', ('/luci-static/resources/view/lynxdns/'+revision+'/theme.css').encode())
    files[view_prefix+revision+'/'+name[len(view_prefix):]] = (data, mode)
files[view_prefix+revision+'/theme.css'] = files[css_name]
menu_name = 'luci-app-lynxdns/root/usr/share/luci/menu.d/luci-app-lynxdns.json'
menu = json.loads(files[menu_name][0])
for entry in menu.values():
    action = entry.get('action',{})
    if action.get('type') == 'view' and action.get('path','').startswith('lynxdns/'):
        action['path'] = 'lynxdns/'+revision+'/'+action['path'].split('/')[-1]
files[menu_name] = (json.dumps(menu,ensure_ascii=False,indent=2).encode(),0o644)
checksums = ''.join(hashlib.sha256(data).hexdigest()+'  '+name+'\n' for name,(data,_) in sorted(files.items()))
files['SHA256SUMS'] = (checksums.encode(), 0o644)
payload = io.BytesIO()
with tarfile.open(fileobj=payload, mode='w:gz') as archive:
    # Explicit public directory modes are required: the installer's private
    # umask must not make web assets inaccessible to the uhttpd worker.
    directories = {parent.as_posix() for name in files for parent in Path(name).parents if parent.as_posix() != '.'}
    for name in sorted(directories):
        item = tarfile.TarInfo(name + '/'); item.type = tarfile.DIRTYPE
        item.mode = 0o755; item.mtime = int(time.time())
        archive.addfile(item)
    for name,(data,mode) in sorted(files.items()):
        item = tarfile.TarInfo(name);item.size=len(data);item.mode=mode;item.mtime=int(time.time())
        archive.addfile(item,io.BytesIO(data))
script = args.installer.read_bytes().replace(b'\r\n',b'\n')
if not script.endswith(b'__ARCHIVE_BELOW__\n'):
    raise ValueError('Installer must end with its archive marker')
args.output.parent.mkdir(parents=True, exist_ok=True)
args.output.write_bytes(script+payload.getvalue())
manifest = {name:hashlib.sha256(data).hexdigest() for name,(data,_) in files.items()}
manifest['installer-sha256'] = hashlib.sha256(args.output.read_bytes()).hexdigest()
args.output.with_suffix('.manifest.json').write_text(json.dumps(manifest,indent=2)+'\n',encoding='utf-8')
print(args.output)
