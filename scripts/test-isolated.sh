#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Run only a trusted local release. All network changes below the heredoc
# boundary take place in new namespaces with no connection to the host.
set -Eeuo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
image=$(realpath "${1:-$root/dist/AmneziaWG_Desktop-1.0.0-x86_64.AppImage}")
mask=()
if [[ -d /usr/lib/awgdesktop ]]; then mask=(--tmpfs /usr/lib/awgdesktop); fi
[[ -x $image && -c /dev/net/tun && $EUID -ne 0 ]] || { echo "Run unprivileged with an executable AppImage and TUN available." >&2; exit 1; }
for backend in "${@:2}"; do
    [[ $backend == resolved || $backend == openresolv || $backend == resolved6 ]] || exit 2
done
backends=("${@:2}")
if (( ! ${#backends[@]} )); then backends=(resolved openresolv resolved6); fi
for backend in "${backends[@]}"; do
echo "=== $backend ==="
timeout -k 3 100 bwrap --unshare-all --uid 0 --gid 0 --die-with-parent \
    --cap-add CAP_NET_ADMIN --cap-add CAP_NET_RAW --cap-add CAP_SYS_ADMIN \
    --cap-add CAP_NET_BIND_SERVICE --cap-add CAP_SETPCAP --cap-add CAP_SETUID \
    --cap-add CAP_SETGID --cap-add CAP_CHOWN \
    --ro-bind /usr /usr "${mask[@]}" --symlink usr/bin /bin --symlink usr/lib /lib --symlink usr/lib /lib64 \
    --proc /proc --dev /dev --dev-bind /dev/net/tun /dev/net/tun \
    --tmpfs /tmp --tmpfs /run --tmpfs /etc --tmpfs /var --symlink ../run /var/run \
    --ro-bind "$image" /lab.AppImage --clearenv --setenv PATH /usr/bin:/usr/sbin \
    --setenv HOME /tmp --setenv LC_ALL C --chdir /tmp \
    /bin/bash -s -- "$(readlink /proc/self/ns/net)" "$backend" <<'LAB'
set -Eeuo pipefail
umask 077
[[ $EUID -eq 0 && $PWD == /tmp && -x /lab.AppImage ]]
[[ $(readlink /proc/self/ns/net) != "$1" && $(ip -o link show | wc -l) == 1 ]]
[[ ! -e /run/dbus/system_bus_socket && ! -e /etc/resolv.conf && ! -e /usr/lib/awgdesktop/awgd ]]
backend=$2
endpoint=203.0.113.1
if [[ $backend == resolved6 ]]; then
    backend=resolved
    endpoint='[2001:db8:ff::1]'
fi
trap 'echo "Failed inside private lab (line $LINENO)" >&2; tail -n 4 /tmp/daemon.log /tmp/resolved.log 2>/dev/null || true' ERR
mkdir -p /run/{dbus,systemd/resolve,amneziawg,awgdesktop} /etc/systemd /tmp/labdata/profiles
echo 'root:x:0:0:root:/tmp:/bin/bash' >/etc/passwd
# One mapped UID in this user namespace. No host identities or credentials.
echo 'systemd-resolve:x:0:0:resolve:/tmp:/bin/false' >>/etc/passwd
echo 'root:x:0:' >/etc/group
dbus-uuidgen >/etc/machine-id
export DBUS_SYSTEM_BUS_ADDRESS=unix:path=/run/dbus/system_bus_socket
dbus-daemon --session --address=$DBUS_SYSTEM_BUS_ADDRESS --fork
/lab.AppImage --appimage-extract >/dev/null
bin=/tmp/squashfs-root/usr/lib/awgdesktop
"$bin/awgd" --version
if [[ $backend == resolved ]]; then
    printf '[Resolve]\nFallbackDNS=\nLLMNR=no\nMulticastDNS=no\nDNSSEC=no\n' >/etc/systemd/resolved.conf
    ln -s /run/systemd/resolve/stub-resolv.conf /etc/resolv.conf
    /usr/lib/systemd/systemd-resolved >/tmp/resolved.log 2>&1 &
    for i in {1..30}; do if resolvectl status >/dev/null 2>&1; then break; fi; sleep .1; done
    resolvectl status >/dev/null
else
    echo 'resolv_conf=/etc/resolv.conf' >/etc/resolvconf.conf
    echo 'nameserver 192.0.2.2' | resolvconf -a labbase
    grep -q 192.0.2.2 /etc/resolv.conf
fi
# Two virtual access links. The peer namespace has no default route.
unshare --net sleep 110 & peer=$!
for i in {1..30}; do [[ $(readlink /proc/$peer/ns/net) != $(readlink /proc/self/ns/net) ]] && break; sleep .05; done
[[ $(readlink /proc/$peer/ns/net) != $(readlink /proc/self/ns/net) ]]
server() { nsenter --net=/proc/"$peer"/ns/net -- "$@"; }
server ip link set lo up
server ip addr add 203.0.113.1/32 dev lo
server ip -6 addr add 2001:db8:ff::1/128 dev lo nodad
pair() {
    ip link add "$1" type veth peer name "p$1" netns "$peer"
    ip addr add "$2.1/30" dev "$1"
    server ip addr add "$2.2/30" dev "p$1"
    ip -6 addr add "2001:db8:$3::1/64" dev "$1" nodad
    server ip -6 addr add "2001:db8:$3::2/64" dev "p$1" nodad noprefixroute
    server ip link set "p$1" up
    ip link set "$1" up
}
pair wifi0 192.0.2 1
pair cable0 198.51.100 2
# Both links lead to the same server. Keep its response source stable.
server ip -6 route replace 2001:db8:1::/64 dev pwifi0 src 2001:db8:ff::1
server ip -6 route replace 2001:db8:2::/64 dev pcable0 src 2001:db8:ff::1
server ip route replace 192.0.2.0/30 dev pwifi0 src 203.0.113.1
server ip route replace 198.51.100.0/30 dev pcable0 src 203.0.113.1
ip route add default via 192.0.2.2 dev wifi0
ip -6 route add default via 2001:db8:1::2 dev wifi0
ping -I wifi0 -c1 -W1 192.0.2.2 >/dev/null
ping -I cable0 -c1 -W1 198.51.100.2 >/dev/null
ping -I wifi0 -c1 -W1 2001:db8:1::2 >/dev/null
ping -I cable0 -c1 -W1 2001:db8:2::2 >/dev/null
echo 'PASS both direct paths before protection'
"$bin/awg" genkey >client.key
"$bin/awg" genkey >server.key
"$bin/awg" pubkey <server.key >server.pub
"$bin/awg" pubkey <client.key >client.pub
server "$bin/amneziawg-go" -f labserver >/tmp/peer.log 2>&1 &
for i in {1..50}; do [[ -S /run/amneziawg/labserver.sock ]] && break; sleep .1; done
server "$bin/awg" set labserver private-key server.key listen-port 41901 peer "$(cat client.pub)" allowed-ips 10.77.0.2/32,fd77::2/128
server ip addr add 10.77.0.1/24 dev labserver
server ip -6 addr add fd77::1/64 dev labserver nodad
server ip link set labserver up
# Local DNS fixture reachable only over the encrypted tunnel.
cat >dns.py <<'PY'
import socket, struct, sys
ip=sys.argv[1]
sock=socket.socket(socket.AF_INET,socket.SOCK_DGRAM)
sock.bind((ip,53))
while True:
    query,addr=sock.recvfrom(4096)
    end=query.index(b"\0",12)+5
    question=query[12:end]
    answer=b""
    if question.endswith(b"\0\1\0\1"):
        web=b"\x03web\x03lab" in question
        answer=struct.pack("!HHHIH4s",0xc00c,1,1,30 if web else 0,4,socket.inet_aton("203.0.113.42" if web else ip))
    sock.sendto(query[:2]+struct.pack("!5H",0x8180,1,int(bool(answer)),0,0)+question+answer,addr)
PY
server python3 dns.py 10.77.0.1 &
if [[ $backend == resolved ]]; then
    # All endpoints and the ephemeral certificate exist only in the lab.
    server ip addr add 203.0.113.42/32 dev lo
    export SSL_CERT_FILE=/tmp/labcert.pem
    OPENSSL_CONF=/dev/null openssl req -new -x509 -nodes -newkey rsa:2048 -days 1 -subj '/CN=web.lab.example' -addext 'subjectAltName=DNS:web.lab.example' -keyout labkey.pem -out "$SSL_CERT_FILE" 2>/dev/null
    cat >serve.py <<'PY'
import socket, ssl, threading
def listen(address,port,tls=False):
    sock=socket.socket()
    sock.bind((address,port))
    sock.listen()
    while True:
        client,peer=sock.accept()
        try:
            if tls:
                client=sc.wrap_socket(client,server_side=True)
                client.settimeout(2)
                if client.recv(4096).startswith(b"HEAD "):
                    with open("web.log","a") as out: print(peer[0],file=out)
                    client.sendall(b"HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\n\r\n")
        except OSError: pass
        finally: client.close()
sc=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
sc.load_cert_chain("labcert.pem","labkey.pem")
for ip,port in [("10.77.0.1",18123),("198.51.100.2",18124)]:threading.Thread(target=listen,args=(ip,port),daemon=True).start()
listen("203.0.113.42",443,True)
PY
    server python3 serve.py &
fi
python3 - "$endpoint" <<'PY'
import pathlib, json, sys
data=pathlib.Path('/tmp/labdata')
ident='1'*32
profile='''[Interface]
PrivateKey = {}
Address = 10.77.0.2/32, fd77::2/128
DNS = 10.77.0.1
[Peer]
PublicKey = {}
Endpoint = {endpoint}:41901
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 2
'''.format(*(pathlib.Path(k).read_text().strip() for k in ('client.key','server.pub')),endpoint=sys.argv[1])
(data/'profiles'/(ident+'.json')).write_text(json.dumps(dict(id=ident,uid=0,name='Lab',config=profile)))
(data/'settings.json').write_text(json.dumps(dict(owner=0,kill_switch=True,autoconnect=ident)))
PY
state() {
    busctl --system --json=short call org.amneziawg.Desktop1 /org/amneziawg/Desktop1 org.amneziawg.Desktop1 GetState |
    python3 -c 'import json,sys;s=json.loads(json.load(sys.stdin)["data"][0]);print(s["status"],s["protected"],s["error"],"handshake",any(p["handshake"] for p in s["peers"]))'
}
blocked() {
    if ping -I "$1" -W1 -c1 "$2" >/dev/null 2>&1; then echo "Unexpected bypass on $1"; return 1; fi
}
through() {
    local ok=no
    for i in {1..18}; do
        if ping -c1 -W1 10.77.0.1 >/dev/null 2>&1 && ping -6 -c1 -W1 fd77::1 >/dev/null 2>&1; then ok=yes; break; fi
        sleep .2
    done
    state
    if [[ $ok != yes ]]; then
        ip -br addr
        ip route get 10.77.0.1
        ip -6 route get fd77::1
        "$bin/awg" show awgd0 endpoints | cut -f2-
        server "$bin/awg" show labserver transfer | cut -f2-
    fi
    [[ $ok == yes ]]
    state | grep -q '^connected True .*handshake True'
    ip route get 10.77.0.1 | grep -qw awgd0
    ip -6 route get fd77::1 | grep -qw awgd0
    if [[ $backend == resolved ]]; then
        resolvectl dns awgd0 | grep -q 10.77.0.1
        resolvectl domain awgd0 | grep -Fq '~.'
    else
        grep -q 'nameserver 10.77.0.1' /etc/resolv.conf
    fi
    timeout 6 getent ahostsv4 "test-$RANDOM.lab.example" | grep -q '10.77.0.1'
    local source=$2
    if [[ $endpoint == *:* ]]; then source="[$3]"; fi
    server "$bin/awg" show labserver endpoints | cut -f2- | grep -Fq "$source:"
    echo "PASS $1 / IPv4 + IPv6 + DNS ($backend) / source $source"
}
"$bin/awgd" --data /tmp/labdata --engine "$bin/amneziawg-go" >/tmp/daemon.log 2>&1 & daemon=$!
for i in {1..40}; do if nft list table inet awgdesktop >/dev/null 2>&1; then break; fi; sleep .05; done
nft list table inet awgdesktop >/dev/null
if ip link show awgd0 >/dev/null 2>&1; then exit 1; fi
blocked wifi0 192.0.2.2
blocked wifi0 2001:db8:1::2
blocked cable0 198.51.100.2
blocked cable0 2001:db8:2::2
echo 'PASS kill switch on service startup'
through 'autoconnect via wifi0' 192.0.2.1 2001:db8:1::1
if [[ $backend == resolved ]]; then
    ip link add history0 type veth peer name history1
    for i in {1..20}; do
        if grep -Fq '"history0"' labdata/interfaces.json; then break; fi
        sleep .25
    done
    grep -Fq '"history0"' labdata/interfaces.json
    ip link del history0
    busctl --system --json=short call org.amneziawg.Desktop1 /org/amneziawg/Desktop1 org.amneziawg.Desktop1 GetRouting |
        python3 -c 'import json,sys; items=json.loads(json.load(sys.stdin)["data"][0])["interfaces"]; assert any(i["name"]=="history0" and i.get("previous") and not i["up"] for i in items), items'
    echo 'PASS disconnected interface remains selectable'
    # The two DNS servers deliberately disagree about the same name.
    server python3 dns.py 192.0.2.2 &
    server python3 dns.py 198.51.100.2 &
    resolvectl dns wifi0 192.0.2.2
    resolvectl dns cable0 198.51.100.2
    resolvectl default-route wifi0 no
    resolvectl default-route cable0 no
    cat >/tmp/labdata/routing-0.json <<'RULES'
{"scope":"global","global":{"enabled":true,"mode":"exceptions","direct_interface":"auto","rules":[{"id":"22222222222222222222222222222222","enabled":true,"kind":"domain","value":"direct.lab.example","target":"auto"},{"id":"33333333333333333333333333333333","enabled":true,"kind":"domain","value":"vpn.direct.lab.example","target":"vpn"}]}}
RULES
    check_split_dns() {
        local addr=$1
        for i in {1..10}; do
            if timeout 4 getent ahostsv4 "test-$RANDOM.direct.lab.example" | grep -Fq "$addr "; then break; fi
            sleep .5
        done
        timeout 5 getent ahostsv4 "check-$RANDOM.direct.lab.example" | grep -Fq "$addr "
        timeout 5 getent ahostsv4 "nested-$RANDOM.vpn.direct.lab.example" | grep -Fq "10.77.0.1 "
        ping -c1 -W1 "$addr" >/dev/null
        echo "PASS split DNS, narrower VPN rule and direct path via $addr"
    }
    check_split_dns 192.0.2.2
    [[ $EUID -eq 0 && -n "$1" && $(readlink /proc/self/ns/net) != "$1" && -x /lab.AppImage && $PWD == /tmp ]] || exit 1
    cp labdata/routing-0.json saved.json
    cat >adaptive.json <<'RULES'
{"scope":"global","global":{"enabled":true,"mode":"adaptive","direct_interface":"auto","rules":[],"domain_groups":[{"name":"Work","target":"cable0","enabled":true,"adaptive_only":true,"domains":["group.lab.example"]},{"name":"Exact","target":"cable0","enabled":true,"exact_domain":true,"domains":["exactgroup.lab.example"]}],"adaptive":{"order":["wifi0","vpn"],"all_sites":true,"hours":0,"timeout_ms":900,"attempts":1,"allow_direct":true,"persist":true,"pins":[{"domain":"pinned.lab.example","target":"cable0"}],"chains":[{"domain":"db.lab.example","protocol":"tcp","port":18123,"order":["wifi0","vpn"]},{"domain":"work.lab.example","protocol":"tcp","port":18124,"order":["wifi0","vpn","cable0"]},{"domain":"fixed.lab.example","protocol":"tcp","port":18124,"order":["cable0"],"dns_via":"cable0"}]}}}
RULES
    mv adaptive.json labdata/routing-0.json
    for i in {1..40}; do if nft list chain inet awgdesktop_policy adaptive >/dev/null 2>&1;then break;fi;sleep .15;done
    nft list chain inet awgdesktop_policy adaptive >/dev/null
    timeout 6 getent ahostsv4 web.lab.example | grep -q '203.0.113.42 '
    timeout 6 getent ahostsv4 web.lab.example | grep -q '203.0.113.42 '
    [[ $(cat web.log) == 192.0.2.1 ]]
    nft list chain inet awgdesktop_policy adaptive | grep -q '203.0.113.42'
    ping -c1 -W1 203.0.113.42 >/dev/null
    timeout 6 getent ahostsv4 db.lab.example | grep -q '10.77.0.1 '
    timeout 6 getent ahostsv4 work.lab.example | grep -q '198.51.100.2 '
    timeout 6 getent ahostsv4 fixed.lab.example | grep -q '198.51.100.2 '
    timeout 6 getent ahostsv4 pinned.lab.example | grep -q '198.51.100.2 '
    timeout 6 getent ahostsv4 sub.pinned.lab.example | grep -q '198.51.100.2 '
    timeout 6 getent ahostsv4 test.group.lab.example | grep -q '198.51.100.2 '
    timeout 6 getent ahostsv4 exactgroup.lab.example | grep -q '198.51.100.2 '
    timeout 6 getent ahostsv4 sub.exactgroup.lab.example | grep -q '10.77.0.1 '
    echo 'PASS pinned and grouped domains use DNS on cable0'
    python3 - <<'PY'
import json
d=json.load(open("labdata/adaptive-0-global.json"))
assert {k:v['target'] for k,v in d.items()}=={'web.lab.example':'wifi0','db.lab.example':'vpn','work.lab.example':'cable0','fixed.lab.example':'cable0'},d
PY
    echo 'PASS adaptive HTTPS, TCP fallback to VPN and third interface, sticky cache'
    python3 - <<'PY'
import json
from pathlib import Path
normal = json.loads(Path("saved.json").read_text())
adaptive = json.loads(Path("labdata/routing-0.json").read_text())
normal_setup = {key: value for key, value in normal["global"].items() if key != "mode"}
adaptive_setup = {key: value for key, value in adaptive["global"].items() if key != "mode"}
normal["global"]["mode_profiles"] = {"adaptive": adaptive_setup}
adaptive["global"]["mode_profiles"] = {"exceptions": normal_setup}
Path("normal-switch.json").write_text(json.dumps(normal))
Path("adaptive-return.json").write_text(json.dumps(adaptive))
PY
    mv normal-switch.json labdata/routing-0.json
    for i in {1..40}; do if ! nft list chain inet awgdesktop_policy output | grep -q 'jump adaptive';then break;fi;sleep .15;done
    if nft list chain inet awgdesktop_policy output | grep -q 'jump adaptive'; then exit 1;fi
    mv adaptive-return.json labdata/routing-0.json
    for i in {1..40}; do if nft list chain inet awgdesktop_policy adaptive 2>/dev/null | grep -q '203.0.113.42';then break;fi;sleep .15;done
    nft list chain inet awgdesktop_policy adaptive | grep -q '203.0.113.42'
    [[ $(cat web.log) == 192.0.2.1 ]]
    echo 'PASS permanent adaptive routes survive a mode switch without a new DNS query'
    kill -TERM "$daemon"
    wait "$daemon"
    "$bin/awgd" --data /tmp/labdata --engine "$bin/amneziawg-go" >/tmp/daemon.log 2>&1 & daemon=$!
    through 'adaptive cache restart' 192.0.2.1 2001:db8:1::1
    resolvectl flush-caches
    timeout 6 getent ahostsv4 web.lab.example | grep -q '203.0.113.42 '
    nft list chain inet awgdesktop_policy adaptive | grep -q '203.0.113.42'
    [[ $(cat web.log) == 192.0.2.1 ]]
    echo 'PASS persisted route after daemon restart without a new HTTPS probe'
    mv saved.json labdata/routing-0.json
    for i in {1..40}; do if ! nft list chain inet awgdesktop_policy adaptive >/dev/null 2>&1;then break;fi;sleep .15;done
fi
ip link set wifi0 down
ip route replace default via 198.51.100.2 dev cable0
ip -6 route replace default via 2001:db8:2::2 dev cable0
through 'switch to cable0' 198.51.100.1 2001:db8:2::1
if [[ $backend == resolved ]]; then
    check_split_dns 198.51.100.2
    rm /tmp/labdata/routing-0.json
    for i in {1..25}; do
        if ! ip rule | grep -q '^100:'; then break; fi
        sleep .2
    done
    resolvectl revert wifi0
    resolvectl revert cable0
fi
blocked cable0 198.51.100.2
blocked cable0 2001:db8:2::2
ip link set cable0 down
sleep 2
if ping -c1 -W1 10.77.0.1 >/dev/null 2>&1; then exit 1; fi
ip link set wifi0 up
ip route replace default via 192.0.2.2 dev wifi0
# Linux removes static IPv6 addresses when a link goes down.
ip -6 addr replace 2001:db8:1::1/64 dev wifi0 nodad
ip -6 route replace default via 2001:db8:1::2 dev wifi0
through 'uplink outage, return to wifi0' 192.0.2.1 2001:db8:1::1
# Only signal the child of this test daemon, in the container's PID namespace.
engine=$(pgrep -P "$daemon" -x amneziawg-go)
[[ $engine =~ ^[0-9]+$ && $(tr "\0" " " <"/proc/$engine/cmdline") == "$bin/amneziawg-go -f awgd0 " ]]
kill -KILL "$engine"
for i in {1..25}; do if ! ip link show awgd0 >/dev/null 2>&1; then break; fi; sleep .05; done
if ip link show awgd0 >/dev/null 2>&1; then exit 1; fi
blocked wifi0 192.0.2.2
blocked wifi0 2001:db8:1::2
echo 'PASS engine loss, direct traffic blocked'
through 'automatic recovery' 192.0.2.1 2001:db8:1::1
kill -TERM "$daemon"
wait "$daemon"
if ip link show awgd0 >/dev/null 2>&1; then exit 1; fi
nft list table inet awgdesktop >/dev/null
blocked wifi0 192.0.2.2
blocked wifi0 2001:db8:1::2
if [[ $backend == resolved ]]; then
    if resolvectl dns | grep -q 10.77.0.1; then exit 1; fi
else
    grep -q 192.0.2.2 /etc/resolv.conf
    if grep -q 10.77.0.1 /etc/resolv.conf; then exit 1; fi
fi
echo 'PASS shutdown, DNS cleanup, protection retained'
LAB
done
