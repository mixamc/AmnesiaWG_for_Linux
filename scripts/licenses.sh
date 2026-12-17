#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
mkdir -p build
python3 - <<'PY'
import json, pathlib, subprocess
root = pathlib.Path.cwd()
notices = []
seen = set()
for cwd in [root, root / 'third_party/amneziawg-go']:
    target = './cmd/awgd' if cwd == root else '.'
    raw = subprocess.check_output(['go','list','-deps','-json',target], cwd=cwd, text=True)
    decoder = json.JSONDecoder()
    while raw.strip():
        item, n = decoder.raw_decode(raw.lstrip())
        raw = raw.lstrip()[n:]
        item = item.get('Module', {})
        directory = item.get('Dir')
        if not directory:
            continue
        if directory in seen:
            continue
        seen.add(directory)
        for path in sorted(pathlib.Path(directory).iterdir()):
            if path.is_file() and path.name.upper().startswith(('LICENSE','COPYING','NOTICE')):
                notices.append(f"\n{'='*72}\n{item['Path']} {item.get('Version','')} / {path.name}\n{'='*72}\n" + path.read_text(errors='replace'))
for folder in ['/usr/share/licenses/qt6-base', '/usr/share/licenses/qt6-wayland', '/usr/share/licenses/kwindowsystem', '/usr/share/licenses/libarchive']:
    directory = pathlib.Path(folder)
    if directory.exists():
        for path in directory.rglob('*'):
            if path.is_file():
                notices.append(f'\n{path}\n' + path.read_text(errors='replace'))
(root / 'build/THIRD_PARTY-LICENSES.txt').write_text('\n'.join(notices))
PY
