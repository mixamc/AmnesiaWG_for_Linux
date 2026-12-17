#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
root=$PWD
engine_commit=1015ffbe5c7c17b1911521bdd9c8f63b8bfc5c11
tools_commit=ee0f0a9aa34ff0a0da4b3433b9512781cfe02843
mkdir -p third_party build
fetch() {
    local name=$1 commit=$2
    if [[ ! -d third_party/$name/.git ]]; then git clone "https://github.com/amnezia-vpn/$name.git" "third_party/$name"; fi
    if [[ $(git -C "third_party/$name" rev-parse HEAD) != "$commit" ]]; then
        git -C "third_party/$name" fetch origin "$commit"
        git -C "third_party/$name" checkout --detach "$commit"
    fi
}
fetch amneziawg-go "$engine_commit"
fetch amneziawg-tools "$tools_commit"
cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX=/usr
cmake --build build --parallel "${JOBS:-4}"
go build -trimpath -ldflags='-s -w' -o build/awgd ./cmd/awgd
go build -trimpath -ldflags='-s -w' -o build/awg-launch ./cmd/awg-launch
(cd third_party/amneziawg-go; go build -trimpath -ldflags='-s -w' -o "$root/build/amneziawg-go" .)
make -C third_party/amneziawg-tools/src -j "${JOBS:-4}" WITH_WGQUICK=no WITH_BASHCOMPLETION=no
install -m755 third_party/amneziawg-tools/src/wg build/awg
printf '%s\n' 'Build complete: build/awgdesktop, build/awgd, build/amneziawg-go, build/awg'
