#!/usr/bin/env bash
set -euo pipefail
if [[ ${1:-} == -query && ${2:-} == QT_INSTALL_PLUGINS ]]; then
    printf '%s\n' "${MINIMAL_QT_PLUGIN_DIR:?}"
elif [[ ${1:-} == -query && $# == 1 ]]; then
    "${REAL_QMAKE:?}" "$@" | python3 -c 'import sys,os; print("\n".join("QT_INSTALL_PLUGINS:"+os.environ["MINIMAL_QT_PLUGIN_DIR"] if x.startswith("QT_INSTALL_PLUGINS:") else x for x in sys.stdin.read().splitlines()))'
else
    exec "${REAL_QMAKE:?}" "$@"
fi
