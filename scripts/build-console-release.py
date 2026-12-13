"""Build GitHub release assets and unsigned targets for a separate TUF repository."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
ARCHES = {
    'x86_64': ('amd64', {}),
    'aarch64': ('arm64', {}),
    'armv7': ('arm', {'GOARM': '7'}),
    'arm': ('arm', {'GOARM': '5'}),
    'mipsel-softfloat': ('mipsle', {'GOMIPS': 'softfloat'}),
    'mipsel-hardfloat': ('mipsle', {'GOMIPS': 'hardfloat'}),
    'mips-softfloat': ('mips', {'GOMIPS': 'softfloat'}),
    'mips-hardfloat': ('mips', {'GOMIPS': 'hardfloat'}),
}
TUF_ARCHES = ('x86_64', 'aarch64')


def run(args, **kwargs):
    subprocess.run(args, check=True, **kwargs)


def sha256(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--version', required=True)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--arch', choices=(*TUF_ARCHES, 'all'), default='x86_64')
    parser.add_argument('--notes', default='')
    parser.add_argument('--skip-web-build', action='store_true')
    opts = parser.parse_args()
    if re.fullmatch(r'(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})', opts.version) is None:
        parser.error('Version must be a stable x.y.z version')
    output = opts.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    npm = 'npm.cmd' if os.name == 'nt' else 'npm'
    if not opts.skip_web_build:
        run([npm, 'ci'], cwd=ROOT/'web')
        run([npm, 'run', 'build'], cwd=ROOT/'web')
    if not (ROOT/'lynxdns-core/internal/api/webdist/index.html').is_file():
        parser.error('Web assets must be built before packaging')

    now = datetime.now(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
    arches = ARCHES if opts.arch == 'all' else (opts.arch,)
    binaries = []
    for name in arches:
        arch, abi = ARCHES[name]
        platform = f'linux-{arch}'
        binary = output / (f'lynxdns-{name}' if opts.arch == 'all' else f'lynxdns-{platform}')
        env = {**os.environ, 'CGO_ENABLED': '0', 'GOOS': 'linux', 'GOARCH': arch, **abi}
        run(['go', 'build', '-trimpath', '-ldflags', f'-s -w -X main.version={opts.version} -X main.buildTime={now}',
             '-o', str(binary), './cmd/lynxdns'], cwd=ROOT/'lynxdns-core', env=env)
        binaries.extend(['--binary', f'{name}={binary}'])
        if name in TUF_ARCHES:
            if binary.stat().st_size > 48 << 20:
                parser.error('Update binary exceeds the client download limit')
            custom = {'version': opts.version, 'platform': platform, 'format': 1, 'notes': opts.notes, 'build': now}
            manifest = {'target': f'openwrt/{platform}/lynxdns', 'custom': custom,
                        'sha256': sha256(binary), 'size': binary.stat().st_size}
            manifest_name = f'unsigned-target-{platform}.json' if opts.arch == 'all' else 'unsigned-target.json'
            (output/manifest_name).write_text(json.dumps(manifest, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')

    with (output/'dependencies-go.json').open('wb') as report:
        run(['go', 'list', '-m', '-json', 'all'], cwd=ROOT/'lynxdns-core', stdout=report)
    with (output/'dependencies-web.json').open('wb') as report:
        run([npm, 'ls', '--all', '--json'], cwd=ROOT/'web', stdout=report)
    package_name = f'lynxdns_{opts.version}_all_luci.run' if opts.arch == 'all' else f'lynxdns_{opts.arch}.run'
    package = output/package_name
    run([sys.executable, str(ROOT/'scripts/build-openwrt-installer.py'), *binaries,
         '--panel-version', opts.version, '--output', str(package)], cwd=ROOT)
    assets = [package]
    if opts.arch == 'all':
        alias = output/'lynxdns_all_luci.run'
        shutil.copyfile(package, alias)
        assets.append(alias)
    (output/'SHA256SUMS').write_bytes(''.join(f'{sha256(file)}  {file.name}\n' for file in assets).encode('ascii'))
    print('TUF targets are unsigned; use the production TUF repository to sign them separately.')


if __name__ == '__main__':
    main()
