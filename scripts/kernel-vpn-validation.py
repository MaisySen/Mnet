#!/usr/bin/env python3
"""Disposable root Linux CI: real kernel TUN and OS TCP, no host route changes."""
import hashlib
import http.client
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import uuid

ROOT = Path(__file__).resolve().parents[1]

def run(*args, **kwargs):
    return subprocess.run(args, check=True, text=True, capture_output=True, timeout=90, **kwargs).stdout


def wait_for(check, label, timeout=30):
    until = time.monotonic() + timeout
    last = None
    while time.monotonic() < until:
        try:
            result = check()
            if result:
                return result
        except (OSError, ValueError, http.client.HTTPException) as exc:
            last = type(exc).__name__
        time.sleep(0.1)
    raise RuntimeError(f'timeout: {label}; last error type {last}')


class UnixHTTP(http.client.HTTPConnection):
    def __init__(self, path):
        super().__init__('localhost', timeout=3)
        self.path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(str(self.path))


def local_api(state, path='status', body=None):
    conn = UnixHTTP(state / 'mnetd.sock')
    try:
        token = (state / 'local-api-token').read_text().strip()
        conn.request('GET' if body is None else 'POST', '/localapi/' + path,
                     None if body is None else json.dumps(body),
                     {'X-Mnet-Local-Token': token, 'Content-Type': 'application/json'})
        response = conn.getresponse()
        data = json.loads(response.read())
        if response.status != 200:
            raise RuntimeError(f'local API status {response.status}')
        return data
    finally:
        conn.close()


# Both sides compute their own payload/hash; no success by byte count alone.
PAYLOAD = bytes(range(256)) * 16384
DIGEST = hashlib.sha256(PAYLOAD).hexdigest()
SERVER = r'''
import hashlib,json,socket,sys
from pathlib import Path
with socket.socket() as server:
 server.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
 server.bind((sys.argv[1],42001));server.listen();server.settimeout(70)
 Path(sys.argv[2]).write_text('ready')
 for _ in range(3):
  conn,_=server.accept()
  with conn:
   conn.settimeout(60);h=hashlib.sha256();total=0
   while True:
    chunk=conn.recv(65536)
    if not chunk:break
    total+=len(chunk);h.update(chunk)
   conn.sendall(json.dumps({'bytes':total,'sha256':h.hexdigest()}).encode())
'''
CLIENT = r'''
import hashlib,json,socket,sys
payload=bytes(range(256))*16384
with socket.create_connection((sys.argv[1],42001),timeout=60) as s:
 s.settimeout(60);s.sendall(payload);s.shutdown(socket.SHUT_WR)
 data=b''
 while True:
  chunk=s.recv(4096)
  if not chunk:break
  data+=chunk
 result=json.loads(data)
 assert result=={'bytes':len(payload),'sha256':hashlib.sha256(payload).hexdigest()},result
 print(json.dumps(result))
'''


def main():
    if sys.platform != 'linux' or os.geteuid() != 0:
        raise RuntimeError('requires root in a disposable Linux runner')
    for command in ['ip', 'tc', 'ping', 'iptables']:
        if not shutil.which(command):
            raise RuntimeError(f'required command missing: {command}')
    if not Path('/dev/net/tun').exists():
        raise RuntimeError('kernel TUN unavailable')
    systemd_fixture = os.environ.get('MNET_KERNEL_SYSTEMD') == '1'
    if systemd_fixture and (not Path('/run/systemd/system').is_dir() or
                            Path('/proc/1/comm').read_text().strip() != 'systemd'):
        raise RuntimeError('systemd fixture requires a disposable systemd-booted runner')
    tmp = Path(tempfile.mkdtemp(prefix='mnet-kernel-'))
    os.chmod(tmp, 0o700)
    tag = uuid.uuid4().hex[:7]
    spaces = {x: 'mn' + tag + x for x in 'cabde'}
    processes, logs, created, host_links, configs = [], [], [], [], []
    systemd_unit = None

    def ns(which, *args):
        return ('ip', 'netns', 'exec', spaces[which], *map(str, args))

    def start(which, args, label):
        log = (tmp / (label + '.log')).open('w')
        logs.append(log)
        proc = subprocess.Popen(ns(which, *args), stdout=log, stderr=subprocess.STDOUT)
        processes.append(proc)
        return proc

    try:
        # Build without changing root's Go environment: binaries are supplied
        # by CI before sudo, and only these temporary files are executed.
        binary_dir = Path(os.environ['MNET_KERNEL_BIN']).resolve()
        for x in 'cabde':
            run('ip', 'netns', 'add', spaces[x]); created.append(spaces[x])
            run('ip', '-n', spaces[x], 'link', 'set', 'lo', 'up')
        run('ip', '-n', spaces['c'], 'link', 'add', 'br0', 'type', 'bridge')
        run('ip', '-n', spaces['c'], 'addr', 'add', '198.18.10.1/24', 'dev', 'br0')
        run('ip', '-n', spaces['c'], 'link', 'set', 'br0', 'up')
        for index, x in enumerate('abe', 2):
            left, right = 'v' + tag + x, 'p' + tag + x
            run('ip', 'link', 'add', left, 'type', 'veth', 'peer', 'name', right)
            host_links.extend([left, right])
            run('ip', 'link', 'set', left, 'netns', spaces[x])
            run('ip', 'link', 'set', right, 'netns', spaces['c'])
            run('ip', '-n', spaces[x], 'link', 'set', left, 'name', 'eth0')
            run('ip', '-n', spaces[x], 'addr', 'add', f'198.18.10.{index}/24', 'dev', 'eth0')
            run('ip', '-n', spaces[x], 'link', 'set', 'eth0', 'up')
            run('ip', '-n', spaces['c'], 'link', 'set', right, 'master', 'br0')
            run('ip', '-n', spaces['c'], 'link', 'set', right, 'up')
            # Resolve STUN names locally in this isolated fixture only.
            config = Path('/etc/netns') / spaces[x]
            config.mkdir(parents=True); configs.append(config)
            (config / 'hosts').write_text('127.0.0.1 localhost\n198.18.10.1 stun.l.google.com stun1.l.google.com stun.cloudflare.com\n')
        control = start('c', [binary_dir / 'mnet-control', '-listen', '198.18.10.1:8080',
                    '-base-url', 'http://198.18.10.1:8080', '-data', tmp / 'control.json',
                    '-admin-password', 'kernel-ci-fixture-only'], 'control')
        # Control administration runs inside the isolated namespace. Never
        # print the fixture's auth key or retain its store as a CI artifact.
        admin = tmp / 'admin.py'
        admin.write_text(r'''
import http.cookiejar,json,sys,urllib.request,os
from pathlib import Path
jar=http.cookiejar.LWPCookieJar(str(Path(__file__).with_name('admin.cookies')))
opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
def post(path,data):
 req=urllib.request.Request('http://198.18.10.1:8080'+path,json.dumps(data).encode(),{'Content-Type':'application/json'})
 return json.load(opener.open(req,timeout=3))
post('/admin/api/login',{'password':'kernel-ci-fixture-only'})
jar.save(ignore_discard=True);os.chmod(jar.filename,0o600)
n=post('/admin/api/networks',{'name':'kerneltest'})
k=post('/admin/api/authkeys',{'network_id':n['id'],'reusable':True})
print(json.dumps(k))
''')
        # Wait for the listener without mutating network/key state on retry.
        for _ in range(100):
            try:
                run(*ns('c', sys.executable, '-c', "import socket; socket.create_connection(('198.18.10.1',8080),1).close()"))
                break
            except subprocess.CalledProcessError:
                time.sleep(0.1)
        else:
            raise RuntimeError('control did not listen')
        key = json.loads(run(*ns('c', sys.executable, admin)))['key']
        # A separate LAN host has no mesh route, so return traffic requires
        # the serving node's scoped NAT, not loopback-only delivery.
        left, right = 'l' + tag, 'r' + tag
        run('ip', 'link', 'add', left, 'type', 'veth', 'peer', 'name', right)
        host_links.extend([left, right])
        for x, link, addr in [('b', left, '10.9.0.1/24'), ('d', right, '10.9.0.2/24')]:
            run('ip', 'link', 'set', link, 'netns', spaces[x])
            run('ip', '-n', spaces[x], 'link', 'set', link, 'name', 'lan0')
            run('ip', '-n', spaces[x], 'addr', 'add', addr, 'dev', 'lan0')
            run('ip', '-n', spaces[x], 'link', 'set', 'lan0', 'up')
        run(*ns('b', sys.executable, '-c', "from pathlib import Path; Path('/proc/sys/net/ipv4/ip_forward').write_text('1')"))
        preserved_nat = ['-t', 'nat', '-A', 'POSTROUTING', '-s', '192.0.2.0/24', '-m', 'comment', '--comment', 'fixture-preserve', '-j', 'RETURN']
        run(*ns('b', 'iptables', *preserved_nat))
        def serving_state(active, expected_forwarding='1'):
            rules = run(*ns('b', 'iptables', '-t', 'nat', '-S', 'POSTROUTING'))
            owned = [line for line in rules.splitlines() if '--comment mnet-' in line]
            if len(owned) != int(active):
                raise RuntimeError('owned NAT lifecycle mismatch: ' + rules)
            if 'fixture-preserve' not in rules or '192.0.2.0/24' not in rules:
                raise RuntimeError('unrelated NAT rule removed')
            if active and ('-d 10.9.0.0/24' not in owned[0] or '! -o mnet0' not in owned[0]):
                raise RuntimeError('NAT rule not destination/interface scoped')
            forwarding = run(*ns('b', sys.executable, '-c', "from pathlib import Path; print(Path('/proc/sys/net/ipv4/ip_forward').read_text().strip())")).strip()
            if forwarding != expected_forwarding:
                raise RuntimeError('operator forwarding setting was changed')
        serving_state(False)
        run('ip', '-n', spaces['a'], 'route', 'add', '10.8.0.0/24', 'dev', 'eth0')
        states, daemon_processes = {}, {}
        for x in 'ab':
            state = tmp / x; state.mkdir(mode=0o700); states[x] = state
            daemon_processes[x] = start(x, [binary_dir / 'mnetd', '-state', state], x)
            wait_for(lambda: local_api(state), 'local API ' + x)
            if x == 'b':
                run(*ns('b', sys.executable, '-c', "from pathlib import Path; Path('/proc/sys/net/ipv4/ip_forward').write_text('0')"))
                local_api(state, 'up', {'server': 'http://198.18.10.1:8080', 'network': 'kerneltest', 'name': x, 'auth_key': key, 'advertise_routes': ['10.9.0.0/24']})
                # Up is asynchronous: HTTP 200 only acknowledges starting.
                # Wait for the actual daemon failure instead of treating the
                # acknowledgment itself as successful serving setup.
                wait_for(lambda: (s := local_api(state))['status'] == 'down' and 'operator-enabled IPv4 forwarding' in s.get('last_error', ''), 'serving setup fails without forwarding')
                if any(link['ifname'] == 'mnet0' for link in json.loads(run('ip', '-n', spaces['b'], '-j', 'link', 'show'))):
                    raise RuntimeError('failed serving setup leaked kernel TUN')
                serving_state(False, '0')
                wait_failure = subprocess.run(ns('b', binary_dir / 'mnet', '--state', state,
                                                 'wait', '--timeout', '5s'), capture_output=True, timeout=8)
                if wait_failure.returncode == 0:
                    raise RuntimeError('CLI wait accepted failed kernel startup')
                run(*ns('b', sys.executable, '-c', "from pathlib import Path; Path('/proc/sys/net/ipv4/ip_forward').write_text('1')"))
                print('PASS serving without operator forwarding fails Down with no TUN/NAT leak or sysctl/unrelated NAT mutation', flush=True)
            local_api(state, 'up', {'server': 'http://198.18.10.1:8080', 'network':'kerneltest',
                                   'name': x, 'auth_key': key,
                                   'advertise_routes': ['10.9.0.0/24'] if x == 'b' else []})
            wait_for(lambda: local_api(state)['status'] == 'up', 'kernel TUN up ' + x)
            cli_ready = run(*ns(x, binary_dir / 'mnet', '--state', state, 'wait', '--timeout', '10s'))
            if not cli_ready.startswith('up: 100.'):
                raise RuntimeError('CLI wait did not confirm actual daemon readiness')
            cli_status = json.loads(run(*ns(x, binary_dir / 'mnet', '--state', state, 'status', '--json')))
            if cli_status.get('status') != 'up' or not cli_status.get('ipv4'):
                raise RuntimeError('CLI JSON status did not match actual daemon readiness')
            if any(k in cli_status for k in ['private_key', 'node_token', 'auth_key']):
                raise RuntimeError('CLI JSON status disclosed saved secret fields')
            if local_api(state).get('last_error'):
                raise RuntimeError('successful Up retained setup error: ' + local_api(state)['last_error'])
        wait_for(lambda: (s if len(s.get('peers', [])) == 1 else None)
                          if (s := local_api(states['a'])) else None, 'peer map')
        ips = {x: local_api(states[x])['ipv4'] for x in 'ab'}
        for x in 'ab':
            link = json.loads(run('ip', '-n', spaces[x], '-j', 'addr', 'show', 'dev', 'mnet0'))[0]
            if not any(a['local'] == ips[x] for a in link['addr_info']):
                raise RuntimeError('mesh address missing from actual kernel TUN')
        for attempt in range(30):
            try:
                run(*ns('a', 'ping', '-c', '1', '-W', '1', ips['b']))
                break
            except subprocess.CalledProcessError:
                time.sleep(0.2)
        else:
            raise RuntimeError('kernel mesh ping failed')
        print('PASS actual kernel TUN addresses/routes and encrypted mesh ping', flush=True)
        def subnet_ready():
            routes = json.loads(run('ip', '-n', spaces['a'], '-N', '-j', 'route', 'show', 'exact', '10.9.0.0/24'))
            return any(r.get('dev') == 'mnet0' and str(r.get('protocol')) == '242' for r in routes)
        # A subnet a device offers reaches nobody until the owner approves it.
        # The peer map is already in use (the mesh ping above), so an
        # unapproved route would be installed by now if it were handed out.
        if json.loads(run('ip', '-n', spaces['a'], '-N', '-j', 'route', 'show', 'exact', '10.9.0.0/24')):
            raise RuntimeError('offered subnet was handed out before the owner approved it')
        early = subprocess.run(ns('a', 'ping', '-c', '1', '-W', '1', '10.9.0.2'), capture_output=True, timeout=3)
        if early.returncode == 0:
            raise RuntimeError('unapproved subnet was reachable')
        route_script = tmp / 'route.py'
        route_script.write_text(r'''
import http.cookiejar,json,sys,urllib.request
from pathlib import Path
jar=http.cookiejar.LWPCookieJar(str(Path(__file__).with_name('admin.cookies')))
jar.load(ignore_discard=True)
opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
node=next(n for n in json.loads(Path(sys.argv[1]).read_text())['nodes'].values() if n['name']=='b')
req=urllib.request.Request('http://198.18.10.1:8080/admin/api/nodes/routes',json.dumps({'node_id':node['id'],'route':'10.9.0.0/24','approve':True}).encode(),{'Content-Type':'application/json'})
json.load(opener.open(req,timeout=3))
''')
        run(*ns('c', sys.executable, route_script, tmp / 'control.json'))
        print('PASS offered subnet is not installed or reachable until the owner approves it', flush=True)
        try:
            wait_for(subnet_ready, 'owned advertised subnet OS route')
        except RuntimeError:
            print('subnet route diagnostics: ' + run('ip', '-n', spaces['a'], '-N', '-j', 'route', 'show'), flush=True)
            print('subnet daemon error: ' + str(local_api(states['a']).get('last_error')), flush=True)
            raise
        # OS route installation does not mean WireGuard/ARP setup has
        # converged. Require actual LAN reachability within a fixed budget.
        def lan_reachable():
            return subprocess.run(ns('a', 'ping', '-c', '1', '-W', '1', '10.9.0.2'), capture_output=True, timeout=3).returncode == 0
        wait_for(lan_reachable, 'initial LAN reachability after startup', timeout=30)
        serving_state(True)
        print('PASS advertised subnet reaches separate LAN host with scoped NAT; unrelated NAT and operator forwarding preserved', flush=True)
        # Keep emitting application packets while the selector probes. An
        # existing relay-era handshake alone cannot establish direct UDP.
        def both_direct():
            for x in 'ab':
                subprocess.run(ns(x, 'ping', '-c', '1', '-W', '1', ips['b' if x == 'a' else 'a']),
                               capture_output=True, timeout=3)
            snapshots = {x: local_api(states[x]).get('peers', []) for x in 'ab'}
            if all(p and p[0].get('online') and not p[0].get('relay')
                   and p[0].get('endpoint', '').startswith('198.18.10.') for p in snapshots.values()):
                return True
            return False
        def wait_direct(label):
            try:
                wait_for(both_direct, label, timeout=40)
            except RuntimeError:
                # A daemon that is down must hide neither the other's paths nor
                # the timeout itself.
                def candidates():
                    nodes = json.loads((tmp / 'control.json').read_text())['nodes'].values()
                    return [{k: n.get(k) for k in ['name', 'ipv4', 'endpoints']} for n in nodes]
                for name, read in (('candidate diagnostics', candidates),
                                   ('path diagnostics a', lambda: local_api(states['a']).get('peers', [])),
                                   ('path diagnostics b', lambda: local_api(states['b']).get('peers', []))):
                    try:
                        print(name + ': ' + json.dumps(read()), flush=True)
                    except Exception as e:
                        print(name + ': not available: ' + repr(e), flush=True)
                raise
        wait_direct('verified direct UDP paths')
        identities = {x: {k: json.loads((states[x] / 'state.json').read_text()).get(k)
                          for k in ['node_id', 'public_key', 'ipv4']} for x in 'ab'}
        for cycle in range(2):
            for x in 'ab':
                local_api(states[x], 'down', {})
                links = json.loads(run('ip', '-n', spaces[x], '-j', 'link', 'show'))
                if any(link['ifname'] == 'mnet0' for link in links):
                    raise RuntimeError('kernel TUN survived lifecycle Down')
                if x == 'a':
                    routes = json.loads(run('ip', '-n', spaces[x], '-N', '-j', 'route', 'show'))
                    if any(r.get('dst') == '10.9.0.0/24' for r in routes):
                        raise RuntimeError('owned subnet route survived Down')
                    if not any(r.get('dst') == '10.8.0.0/24' and r.get('dev') == 'eth0' for r in routes):
                        raise RuntimeError('unrelated route removed during Down')
                if x == 'b':
                    serving_state(False)
                local_api(states[x], 'up', {})  # saved credentials, no new enrollment key
                wait_for(lambda: local_api(states[x])['status'] == 'up', 'saved-state kernel restart')
                if local_api(states[x])['ipv4'] != ips[x]:
                    raise RuntimeError('mesh address changed after saved-state restart')
                identity = json.loads((states[x] / 'state.json').read_text())
                if any(identity.get(k) != v for k, v in identities[x].items()):
                    raise RuntimeError('saved node identity changed after restart')
            wait_direct('direct paths after saved-state restart')
            wait_for(subnet_ready, 'subnet route after saved-state restart')
            wait_for(lan_reachable, 'LAN forwarding after route restoration', timeout=30)
            serving_state(True)
            print(f'PASS kernel Down/Up cycle {cycle + 1}: same identity/IP and direct path', flush=True)
        # Exercise the installed-daemon startup shape: a fresh process uses
        # -up plus saved state, without a new key or interactive join call.
        daemon_processes['b'].terminate()
        if daemon_processes['b'].wait(timeout=10) != 0:
            raise RuntimeError('graceful daemon process stop failed')
        serving_state(False)
        if any(link['ifname'] == 'mnet0' for link in json.loads(run('ip', '-n', spaces['b'], '-j', 'link', 'show'))):
            raise RuntimeError('graceful process stop leaked kernel TUN')
        daemon_processes['b'] = start('b', [binary_dir / 'mnetd', '-state', states['b'], '-up'], 'b-restarted')
        wait_for(lambda: local_api(states['b'])['status'] == 'up', 'fresh daemon saved-state automatic Up')
        restarted_identity = json.loads((states['b'] / 'state.json').read_text())
        if any(restarted_identity.get(k) != v for k, v in identities['b'].items()):
            raise RuntimeError('fresh daemon startup changed saved identity')
        wait_direct('direct path after daemon process restart')
        wait_for(lan_reachable, 'LAN reachability after daemon process restart', timeout=30)
        serving_state(True)
        print('PASS fresh daemon -up uses saved identity and restores direct VPN/LAN after graceful process restart', flush=True)
        if systemd_fixture:
            # Runtime-only, unique test unit. Use the generated production argv
            # unchanged. Namespace/mount directives are disposable fixture
            # isolation, not additions to the production unit.
            daemon_processes['a'].terminate()
            if daemon_processes['a'].wait(timeout=10) != 0:
                raise RuntimeError('pre-service client stop failed')
            candidate = Path('/run/systemd/system') / ('mnet-ci-' + tag + '.service')
            unit = run(binary_dir / 'mnetd', '-state', states['a'], '-service', 'print-unit')
            unit += ('\n[Service]\nNetworkNamespacePath=/run/netns/' + spaces['a'] +
                     '\nBindReadOnlyPaths=/etc/netns/' + spaces['a'] + '/hosts:/etc/hosts\n')
            with candidate.open('x') as handle:
                systemd_unit = candidate
                handle.write(unit)
            run('systemd-analyze', 'verify', str(systemd_unit))
            run('systemctl', 'daemon-reload')

            def service_ready():
                status = local_api(states['a'])
                if status['status'] != 'up' or status['ipv4'] != ips['a']:
                    return False
                identity = json.loads((states['a'] / 'state.json').read_text())
                if any(identity.get(k) != v for k, v in identities['a'].items()):
                    raise RuntimeError('systemd service changed saved client identity')
                return True

            def check_service_vpn():
                wait_for(service_ready, 'systemd saved-state VPN Up', timeout=40)
                wait_direct('systemd restored direct VPN')
                wait_for(subnet_ready, 'systemd restored subnet client route')
                wait_for(lan_reachable, 'systemd restored LAN traffic')
                if run('systemctl', 'show', '-p', 'UMask', '--value', systemd_unit.name).strip() != '0077':
                    raise RuntimeError('systemd did not apply private umask')

            run('systemctl', 'start', systemd_unit.name)
            check_service_vpn()
            print('PASS actual systemd generated unit starts saved identity and restores kernel direct VPN/LAN', flush=True)
            run('systemctl', 'stop', systemd_unit.name)
            if (states['a'] / 'mnetd.sock').exists():
                raise RuntimeError('systemd stop left local API socket')
            if any(link['ifname'] == 'mnet0' for link in json.loads(run('ip', '-n', spaces['a'], '-j', 'link', 'show'))):
                raise RuntimeError('systemd stop left client TUN')
            run('systemctl', 'start', systemd_unit.name)
            check_service_vpn()
            before = run('systemctl', 'show', '-p', 'MainPID', '--value', systemd_unit.name).strip()
            if not before.isdigit() or int(before) <= 1:
                raise RuntimeError('systemd service has no valid main PID')
            run('systemctl', 'kill', '--kill-who=main', '--signal=SIGKILL', systemd_unit.name)
            def new_pid():
                pid = run('systemctl', 'show', '-p', 'MainPID', '--value', systemd_unit.name).strip()
                return pid.isdigit() and int(pid) > 1 and pid != before
            wait_for(new_pid, 'systemd restart-on-failure new PID', timeout=40)
            check_service_vpn()
            print('PASS actual systemd stop/start and forced-crash restart recover same identity, direct VPN and LAN; not OS reboot proof', flush=True)
        acl_script = tmp / 'acl.py'
        acl_script.write_text(r'''
import http.cookiejar,json,sys,urllib.request
from pathlib import Path
jar=http.cookiejar.LWPCookieJar(str(Path(__file__).with_name('admin.cookies')))
jar.load(ignore_discard=True)
opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
def call(path,data,method='POST'):
 req=urllib.request.Request('http://198.18.10.1:8080'+path,json.dumps(data).encode(),{'Content-Type':'application/json'},method=method)
 return json.load(opener.open(req,timeout=3))
snapshot=json.loads(Path(sys.argv[1]).read_text())
network=next(n['id'] for n in snapshot['networks'].values() if n['name']=='kerneltest')
node=next(n for n in snapshot['nodes'].values() if n['name']=='b')
if sys.argv[2]=='isolated-network':
 isolated=call('/admin/api/networks',{'name':'isolatedtest'})
 print(json.dumps(call('/admin/api/authkeys',{'network_id':isolated['id'],'reusable':True})))
elif sys.argv[2]=='remove-third':
 third=next(n for n in snapshot['nodes'].values() if n['name']=='e')
 call('/admin/api/nodes/delete',{'node_id':third['id']})
elif sys.argv[2]=='expire':
 for key in snapshot['auth_keys'].values(): call('/admin/api/authkeys/delete',{'id':key['id']})
 call('/admin/api/nodes/expire',{'node_id':node['id']})
elif sys.argv[2]=='approve':
 call('/admin/api/nodes/approve',{'node_id':node['id']})
else:
 rules=[{'src':'a','dst':'b'}] if sys.argv[2]=='deny-route' else []
 call('/admin/api/acl',{'network_id':network,'rules':rules},'PUT')
''')
        # Three independent kernel VPN devices join one network, not three
        # synthetic control records or a cloned device identity.
        third_state = tmp / 'e'; third_state.mkdir(mode=0o700)
        third = start('e', [binary_dir / 'mnetd', '-state', third_state], 'e')
        wait_for(lambda: local_api(third_state), 'third device local API')
        local_api(third_state, 'up', {'server': 'http://198.18.10.1:8080', 'network': 'kerneltest', 'name': 'e', 'auth_key': key})
        wait_for(lambda: local_api(third_state)['status'] == 'up', 'third kernel VPN device Up')
        active = {**states, 'e': third_state}
        wait_for(lambda: all(len(local_api(state).get('peers', [])) == 2 for state in active.values()), 'all three devices see two peers')
        mesh_ips = {x: local_api(state)['ipv4'] for x, state in active.items()}
        public_keys = {local_api(state)['public_key'] for state in active.values()}
        if len(set(mesh_ips.values())) != 3 or len(public_keys) != 3:
            raise RuntimeError('third device reused mesh IP or key')
        for source in active:
            for target in active:
                if source == target:
                    continue
                def pair_ready():
                    return subprocess.run(ns(source, 'ping', '-c', '1', '-W', '1', mesh_ips[target]), capture_output=True, timeout=3).returncode == 0
                wait_for(pair_ready, 'three-device mesh ' + source + ' to ' + target, timeout=30)
        ready = tmp / 'ready-third'
        third_receiver = start('b', [sys.executable, '-c', SERVER, ips['b'], ready], 'third-tcp')
        wait_for(ready.exists, 'third-device TCP receiver')
        for _ in range(3):
            result = json.loads(run(*ns('e', sys.executable, '-c', CLIENT, ips['b'])))
            if result != {'bytes': len(PAYLOAD), 'sha256': DIGEST}:
                raise RuntimeError('third-device TCP hash mismatch')
        if third_receiver.wait(timeout=5) != 0:
            raise RuntimeError('third-device TCP receiver failed')
        print('PASS three distinct kernel VPN devices in one network: six directed mesh pings and third-device OS TCP 3 x 4MiB hash/ACK', flush=True)
        local_api(third_state, 'down', {})
        third.terminate(); third.wait(timeout=10)
        run(*ns('c', sys.executable, acl_script, tmp / 'control.json', 'remove-third'))
        wait_for(lambda: all(len(local_api(state).get('peers', [])) == 1 for state in states.values()), 'third device removal preserves original mesh')
        wait_direct('original direct paths after third-device removal')
        # The same control service must not turn two networks into one
        # trust boundary. Use a fresh identity on the third device namespace.
        isolated_key = json.loads(run(*ns('c', sys.executable, acl_script, tmp / 'control.json', 'isolated-network')))['key']
        isolated_state = tmp / 'isolated'; isolated_state.mkdir(mode=0o700)
        isolated = start('e', [binary_dir / 'mnetd', '-state', isolated_state], 'isolated')
        wait_for(lambda: local_api(isolated_state), 'isolated-network local API')
        local_api(isolated_state, 'up', {'server':'http://198.18.10.1:8080', 'network':'isolatedtest', 'name':'outsider', 'auth_key':isolated_key})
        wait_for(lambda: local_api(isolated_state)['status']=='up', 'isolated-network device Up')
        time.sleep(2)
        if local_api(isolated_state).get('peers'):
            raise RuntimeError('different-network device received original mesh peers')
        for state in states.values():
            peers=local_api(state).get('peers', [])
            if len(peers)!=1 or any(peer.get('name')=='outsider' for peer in peers):
                raise RuntimeError('original mesh disclosed different-network peer')
        isolated_ip = local_api(isolated_state)['ipv4']
        tested_targets = 0
        for target in ips.values():
            # Networks have independent address spaces. A matching IP is
            # this device's own address, not evidence of cross-network reach.
            if target == isolated_ip:
                continue
            tested_targets += 1
            attempt=subprocess.run(ns('e','ping','-c','1','-W','1',target),capture_output=True,timeout=3)
            if attempt.returncode==0:
                raise RuntimeError('different-network device reached original mesh IP')
        if tested_targets == 0:
            raise RuntimeError('isolation fixture tested no distinct target IP')
        local_api(isolated_state,'down',{})
        isolated.terminate();isolated.wait(timeout=10)
        print('PASS separate-network device has no original peers and cannot reach distinct original mesh IPs (overlapping self IP excluded)',flush=True)
        run(*ns('c', sys.executable, acl_script, tmp / 'control.json', 'deny-route'))
        def subnet_absent():
            return not json.loads(run('ip', '-n', spaces['a'], '-N', '-j', 'route', 'show', 'exact', '10.9.0.0/24'))
        wait_for(subnet_absent, 'ACL withdrawal removes owned subnet route')
        if not local_api(states['a']).get('peers'):
            raise RuntimeError('ACL fixture removed peer instead of only route visibility')
        denied = subprocess.run(ns('a', 'ping', '-c', '1', '-W', '1', '10.9.0.2'), capture_output=True, timeout=3)
        if denied.returncode == 0:
            raise RuntimeError('withdrawn subnet remained reachable')
        serving_state(True)
        routes = json.loads(run('ip', '-n', spaces['a'], '-N', '-j', 'route', 'show'))
        if not any(r.get('dst') == '10.8.0.0/24' and r.get('dev') == 'eth0' for r in routes):
            raise RuntimeError('ACL withdrawal removed unrelated route')
        run(*ns('c', sys.executable, acl_script, tmp / 'control.json', 'restore'))
        wait_for(subnet_ready, 'ACL restoration reinstalls owned subnet route')
        wait_for(lan_reachable, 'LAN forwarding after route restoration', timeout=30)
        print('PASS ACL route-only withdrawal denies subnet and preserves peer/unrelated route; restoration works', flush=True)
        run(*ns('c', sys.executable, acl_script, tmp / 'control.json', 'expire'))
        wait_for(subnet_absent, 'expired peer removes owned subnet OS route')
        wait_for(lambda: not local_api(states['a']).get('peers'), 'expired peer disappears from client map')
        wait_for(lambda: local_api(states['b'])['status'] == 'waiting-approval', 'expired identity requires fresh approval')
        denied = subprocess.run(ns('a', 'ping', '-c', '1', '-W', '1', '10.9.0.2'), capture_output=True, timeout=3)
        if denied.returncode == 0:
            raise RuntimeError('expired subnet remained reachable')
        run(*ns('c', sys.executable, acl_script, tmp / 'control.json', 'approve'))
        wait_for(lambda: local_api(states['b'])['status'] == 'up' and not local_api(states['b']).get('approval_url'), 'reapproved identity restores up status without stale approval link')
        wait_for(subnet_ready, 'approved identity restores owned subnet route')
        wait_direct('direct paths after expiry and reapproval')
        wait_for(lan_reachable, 'LAN forwarding after route restoration', timeout=30)
        print('PASS admin expiry removes peer/subnet route and blocks reachability until reapproval', flush=True)
        # Directly exercise a received 403 on a real running kernel VPN.
        # Only this disposable fixture's stopped private control file changes;
        # no production admin API or live account is edited by the test.
        control.terminate()
        control.wait(timeout=5)
        denied_snapshot = json.loads((tmp / 'control.json').read_text())
        denied_node = next(n for n in denied_snapshot['nodes'].values() if n['name'] == 'b')
        denied_node['approved'] = False
        (tmp / 'control.json').write_text(json.dumps(denied_snapshot))
        control = start('c', [binary_dir / 'mnet-control', '-listen', '198.18.10.1:8080',
                    '-base-url', 'http://198.18.10.1:8080', '-data', tmp / 'control.json',
                    '-admin-password', 'kernel-ci-fixture-only'], 'control-denial-restart')
        wait_for(lambda: local_api(states['b'])['status'] == 'waiting-approval'
                 and not local_api(states['b']).get('peers'), 'received 403 withdraws real kernel peers')
        if subprocess.run(ns('b', 'ping', '-c', '1', '-W', '1', ips['a']),
                          capture_output=True, timeout=3).returncode == 0:
            raise RuntimeError('received denial left mesh reachability')
        if lan_reachable():
            raise RuntimeError('received denial left subnet reachability')
        wait_denied = subprocess.run(ns('b', binary_dir / 'mnet', '--state', states['b'],
                                       'wait', '--timeout', '1s'), capture_output=True, timeout=5)
        if wait_denied.returncode == 0:
            raise RuntimeError('CLI wait accepted denied authorization')
        if local_api(states['b'])['status'] != 'waiting-approval':
            raise RuntimeError('CLI wait timeout changed denied daemon state')
        saved_denied = json.loads((states['b'] / 'state.json').read_text())
        if any(saved_denied.get(k) != v for k, v in identities['b'].items()):
            raise RuntimeError('CLI wait timeout changed denied saved identity')
        # The server restart invalidated admin sessions, not node credentials.
        # Reauthenticate privately, approve exactly b and save the new cookie.
        reapprove = tmp / 'reapprove.py'
        reapprove.write_text(r'''
import http.cookiejar,json,sys,urllib.request,os
from pathlib import Path
jar=http.cookiejar.LWPCookieJar(str(Path(__file__).with_name('admin.cookies')))
opener=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
def post(path,data):
 req=urllib.request.Request('http://198.18.10.1:8080'+path,json.dumps(data).encode(),{'Content-Type':'application/json'})
 return json.load(opener.open(req,timeout=3))
post('/admin/api/login',{'password':'kernel-ci-fixture-only'})
post('/admin/api/nodes/approve',{'node_id':sys.argv[1]})
jar.save(ignore_discard=True);os.chmod(jar.filename,0o600)
''')
        run(*ns('c', sys.executable, reapprove, denied_node['id']))
        wait_for(lambda: local_api(states['b'])['status'] == 'up', 'approved map restores denied kernel device')
        wait_direct('direct path after received denial and approval')
        wait_for(lan_reachable, 'LAN forwarding after received denial and approval', timeout=30)
        for x in 'ab':
            saved = json.loads((states[x] / 'state.json').read_text())
            if any(saved.get(k) != v for k, v in identities[x].items()):
                raise RuntimeError('received denial/approval changed saved identity')
        cli_restored = run(*ns('b', binary_dir / 'mnet', '--state', states['b'],
                               'wait', '--timeout', '10s'))
        if not cli_restored.startswith('up: '):
            raise RuntimeError('CLI wait did not accept reapproved daemon')
        print('PASS CLI wait times out during denied authorization without changing daemon/identity, then succeeds after approval', flush=True)
        print('PASS received 403 clears kernel VPN peers and denies mesh/LAN until approval; same identities recover', flush=True)
        # With the control/relay process dead, transfers cannot silently
        # succeed by falling back to the shared control-plane WebSocket.
        # mnet-control stops in order when asked, so a clean exit is the
        # expected end here; anything else means it died some other way.
        control.terminate()
        stopped = control.wait(timeout=5)
        if stopped not in (0, -signal.SIGTERM):
            raise RuntimeError('fixture control ended with status %d when asked to stop' % stopped)
        print('PASS direct WireGuard UDP endpoints; control/relay process stopped', flush=True)
        ready = tmp / 'ready-lan'
        lan_server = start('d', [sys.executable, '-c', SERVER, '10.9.0.2', ready], 'lan-tcp')
        wait_for(ready.exists, 'separate LAN OS TCP receiver')
        for _ in range(3):
            result = json.loads(run(*ns('a', sys.executable, '-c', CLIENT, '10.9.0.2')))
            if result != {'bytes': len(PAYLOAD), 'sha256': DIGEST}:
                raise RuntimeError('LAN TCP hash check failed')
        if lan_server.wait(timeout=5) != 0:
            raise RuntimeError('LAN TCP server failed')
        print('PASS control-off VPN to separate LAN host OS TCP: 3 x 4MiB hash and ACK; LAN has no mesh return route', flush=True)
        for profile in ['normal', 'loss-1pct-delay-20ms']:
            if profile != 'normal':
                for x in 'ab':
                    run(*ns(x, 'tc', 'qdisc', 'add', 'dev', 'eth0', 'root', 'netem',
                            'delay', '20ms', 'loss', '1%', 'limit', '1000'))
            ready = tmp / ('ready-' + profile)
            server = start('b', [sys.executable, '-c', SERVER, ips['b'], ready], profile)
            wait_for(ready.exists, 'OS TCP receiver')
            for _ in range(3):
                result = json.loads(run(*ns('a', sys.executable, '-c', CLIENT, ips['b'])))
                if result != {'bytes': len(PAYLOAD), 'sha256': DIGEST}:
                    raise RuntimeError('independent TCP hash check failed')
            if server.wait(timeout=5) != 0:
                raise RuntimeError('TCP server exited with failure')
            print(f'PASS OS TCP {profile}: 3 x 4MiB, receiver hash and sender ACK', flush=True)
            if profile != 'normal':
                drops = 0
                for x in 'ab':
                    stats = json.loads(run(*ns(x, 'tc', '-s', '-j', 'qdisc', 'show', 'dev', 'eth0')))
                    netem = [q for q in stats if q.get('kind') == 'netem']
                    if len(netem) != 1:
                        raise RuntimeError('netem qdisc not active during loss profile')
                    drops += netem[0].get('drops', 0)
                if drops == 0:
                    raise RuntimeError('loss profile did not actually drop any underlay packets')
                print(f'PASS actual netem underlay packet drops observed: {drops}', flush=True)

        for x in 'ab':
            local_api(states[x], 'down', {})
            if local_api(states[x])['status'] != 'down':
                raise RuntimeError('daemon did not report down')
            links = json.loads(run('ip', '-n', spaces[x], '-j', 'link', 'show'))
            if any(link['ifname'] == 'mnet0' for link in links):
                raise RuntimeError('kernel interface survived Down')
            routes = json.loads(run('ip', '-n', spaces[x], '-N', '-j', 'route', 'show'))
            if any(r.get('dst') == '100.64.0.0/10' or (x == 'a' and r.get('dst') == '10.9.0.0/24') for r in routes):
                raise RuntimeError('mesh route survived Down')
        serving_state(False)
        lan_routes = json.loads(run('ip', '-n', spaces['b'], '-N', '-j', 'route', 'show'))
        if not any(r.get('dst') == '10.9.0.0/24' and r.get('dev') == 'lan0' for r in lan_routes):
            raise RuntimeError('operator LAN route removed at teardown')
        routes = json.loads(run('ip', '-n', spaces['a'], '-N', '-j', 'route', 'show'))
        if not any(r.get('dst') == '10.8.0.0/24' and r.get('dev') == 'eth0' for r in routes):
            raise RuntimeError('unrelated route removed at final teardown')
        print('PASS Down removes actual TUN/mesh/owned subnet routes and preserves unrelated route', flush=True)
        # Clearing routing must persist without deleting identity/state.
        # Control is deliberately still dead, so inspect the saved routing
        # transition before canceling the unsuccessful reconnect attempt.
        local_api(states['b'], 'up', {'reset_routing': True})
        def routing_cleared():
            state = json.loads((states['b'] / 'state.json').read_text())
            if state.get('advertise_routes') or state.get('exit_node') or state.get('use_exit_node'):
                return False
            if any(state.get(k) != v for k, v in identities['b'].items()):
                raise RuntimeError('explicit routing reset changed saved identity')
            return True
        wait_for(routing_cleared, 'explicit routing reset persists')
        local_api(states['b'], 'down', {})
        serving_state(False)
        print('PASS explicit routing reset preserves identity while clearing saved serving configuration', flush=True)
    except Exception:
        if systemd_unit is not None:
            # State-only diagnostics: never dump unit environment, argv,
            # journal or enrollment files into CI logs.
            diagnostic = subprocess.run(['systemctl', 'show', '-p', 'ActiveState',
                '-p', 'SubState', '-p', 'Result', '-p', 'ExecMainCode',
                '-p', 'ExecMainStatus', systemd_unit.name], capture_output=True, text=True)
            print('systemd state diagnostics: ' + diagnostic.stdout, file=sys.stderr)
        for path in tmp.glob('*.log'):
            # Daemon logs can contain fixture approval URLs. Keep diagnostics
            # local to this disposable test rather than uploading its state.
            print(f'--- {path.name} ---\n{path.read_text()[-6000:]}', file=sys.stderr)
        raise
    finally:
        if systemd_unit is not None:
            # Stop the unit before destroying its private network namespace.
            # Preserve a cleanup failure rather than claiming host cleanup.
            run('systemctl', 'stop', systemd_unit.name)
            systemd_unit.unlink()
            run('systemctl', 'daemon-reload')
            subprocess.run(['systemctl', 'reset-failed', systemd_unit.name], capture_output=True)
        for proc in reversed(processes):
            if proc.poll() is None:
                proc.terminate()
        for proc in processes:
            try: proc.wait(timeout=5)
            except subprocess.TimeoutExpired: proc.kill(); proc.wait()
        for log in logs: log.close()
        for space in reversed(created):
            run('ip', 'netns', 'delete', space)
        for link in host_links:
            # A link may still be on the host only if setup failed early.
            subprocess.run(['ip', 'link', 'delete', link], capture_output=True)
        for config in configs: shutil.rmtree(config)
        shutil.rmtree(tmp)


if __name__ == '__main__':
    main()
