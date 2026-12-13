#!/usr/bin/env python3
"""Connected checks of Mnet on one attached phone, with a person doing the taps.

    python3 scripts/phone-connected-journey.py [options]

On this computer it starts a throwaway Mnet server on 127.0.0.1 and one test
device that joins it. The phone reaches that server through the USB cable
(adb reverse), so no network, account or real server is involved, and the
invites it makes die with the server at the end.

What it does to the phone, and nothing else: installs a test build of the
committed source (it may talk plain HTTP to this computer, which a normal
build may not), opens Mnet and invite links, reads state (activity, service,
address and notification lists, the log since the start), sends pings, and
removes the test build at the end. It never taps, never types, never changes
a setting and never uses root. The person at the phone does every tap, and
each one is asked for on a line that starts with ON THE PHONE.

Every step prints PASS, FAIL or NOT-RUN. NOT-RUN steps are not evidence.
Nothing here shows that Mnet works over TLS, over a real network or against a
deployed server.
Exit status: 0 no step failed, 1 a step failed, 2 the run was refused.
"""
import argparse
import http.cookiejar
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
PACKAGE = 'au.fintex.mnet'
ACTIVITY = PACKAGE + '/.MainActivity'
PEER_NAME = 'userspace-peer'
PEER_PORT = 45993
FIRST, SECOND = 'home', 'office'
STEPS = ['install', 'join', 'tunnel', 'share', 'leave', 'qr-join', 'second-network', 'clean-log', 'cleanup']
TIME_FORMAT = re.compile(r'^\d\d-\d\d \d\d:\d\d:\d\d\.000$')


class Refused(Exception):
    """The run must not start. Nothing was changed on the phone."""


def quiet(args, timeout=60, **kwargs):
    """Run a command of ours. Its output can hold keys, so a failure names nothing."""
    value = subprocess.run(list(map(str, args)), text=True, capture_output=True, timeout=timeout, **kwargs)
    if value.returncode:
        raise RuntimeError('a command this script started failed: ' + Path(str(args[0])).name)
    return value.stdout


class Phone:
    """adb for one serial. Output is returned, never printed."""

    def __init__(self, adb, serial):
        self.adb, self.serial = str(adb), serial

    def run(self, *args, timeout=30, stdin=None):
        """stdin, when given, is the command's standard input: unlike its arguments, a phone's adbd does not log it."""
        feed = {'stdin': subprocess.DEVNULL} if stdin is None else {'input': stdin}
        try:
            value = subprocess.run([self.adb, '-s', self.serial, *map(str, args)], text=True, errors='replace',
                                   capture_output=True, timeout=timeout, **feed)
        except (OSError, subprocess.TimeoutExpired):
            return 1, ''
        return value.returncode, (value.stdout + value.stderr).replace('\r', '')

    def shell(self, command, timeout=30):
        return self.run('shell', command, timeout=timeout)

    def prop(self, name):
        return self.shell('getprop ' + name)[1].strip()


def attached(adb):
    """The serial of the one authorised device, or Refused."""
    try:
        listing = subprocess.run([str(adb), 'devices'], text=True, capture_output=True, timeout=30,
                                 stdin=subprocess.DEVNULL)
    except (OSError, subprocess.TimeoutExpired):
        raise Refused('adb is not available (tried: %s). Install Android platform-tools or set ADB.' % adb)
    if listing.returncode:
        raise Refused('adb devices failed (tried: %s).' % adb)
    rows = [line.split() for line in listing.stdout.replace('\r', '').splitlines()[1:]
            if line.strip() and not line.startswith('*')]
    if not rows:
        raise Refused('no device attached. Connect the phone by USB and allow USB debugging.')
    if len(rows) != 1:
        raise Refused('more than one device attached (%d). Disconnect the others, emulators included.' % len(rows))
    serial, kind = rows[0][0], rows[0][1] if len(rows[0]) > 1 else 'unknown'
    if kind != 'device':
        raise Refused('the attached device is %s. Unlock the phone and accept its USB debugging prompt.' % kind)
    return serial


def preflight(phone, any_device, replace_existing):
    """Facts about the phone for the summary, or Refused."""
    manufacturer = phone.prop('ro.product.manufacturer')
    if manufacturer.lower() != 'samsung' and not any_device:
        raise Refused('this is not a Samsung device (manufacturer: %s). Pass --any-device to run anyway.'
                      % (manufacturer or 'unknown'))
    installed = ('package:' + PACKAGE) in phone.shell('pm list packages')[1].splitlines()
    if installed and not replace_existing:
        raise Refused(PACKAGE + ' is already installed. This run would replace and then remove it, with its saved '
                      'identity. Uninstall it yourself, or pass --replace-existing if that copy is disposable.')
    return {
        'manufacturer': manufacturer,
        'model': phone.prop('ro.product.model'),
        'android_release': phone.prop('ro.build.version.release'),
        'android_sdk': phone.prop('ro.build.version.sdk'),
        'one_ui': phone.prop('ro.build.version.oneui'),
        'build': phone.prop('ro.build.display.id'),
        'installed_before': installed,
    }


def app_link(link):
    """The mnet:// form of an invite link, as the invite page builds it."""
    base, _, fragment = link.partition('/invite#')
    fields = dict(part.split('=', 1) for part in fragment.split('&') if '=' in part)
    if not base or 'n' not in fields or 'k' not in fields:
        raise RuntimeError('the server returned an invite link this script cannot read')
    return ('mnet://invite?s=' + urllib.parse.quote(base, safe='') + '&n=' + urllib.parse.quote(fields['n'], safe='')
            + '&k=' + urllib.parse.quote(fields['k'], safe='')), fields['k']


def qr_text(rows, quiet_zone=4):
    """The QR matrix as text, two modules per character row, dark on light whatever the terminal's colours."""
    size = len(rows)
    width = size + 2 * quiet_zone

    def dark(y, x):
        y, x = y - quiet_zone, x - quiet_zone
        return 0 <= y < size and 0 <= x < size and rows[y][x] == '1'

    lines = []
    for y in range(0, width, 2):
        cells = []
        for x in range(width):
            top, bottom = dark(y, x), y + 1 < width and dark(y + 1, x)
            # Upper half block: the foreground paints the top module, the background the bottom one.
            cells.append('\033[%d;%dm\u2580' % (30 if top else 97, 40 if bottom else 107))
        lines.append(''.join(cells) + '\033[0m')
    return '\n'.join(lines)


def qr_svg(rows, quiet_zone=4):
    size = len(rows)
    width = size + 2 * quiet_zone
    marks = ''.join('<rect x="%d" y="%d" width="1" height="1"/>' % (x + quiet_zone, y + quiet_zone)
                    for y in range(size) for x in range(size) if rows[y][x] == '1')
    return ('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="480" height="480" '
            'shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#fff"/>%s</svg>\n'
            % (width, width, width, width, marks))


class Control:
    """The throwaway server on this computer and its admin calls."""

    def __init__(self, binary, work, port):
        self.work, self.port = Path(work), port
        self.base = 'http://127.0.0.1:%d' % port
        with socket.socket() as check:
            # As the server binds: a port only just closed is not in use.
            check.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            try:
                check.bind(('127.0.0.1', port))
            except OSError:
                raise Refused('port %d on this computer is in use. Stop what uses it, or pass --port.' % port)
        self.data = self.work / 'control.json'
        password = secrets.token_urlsafe(24)
        env = os.environ.copy()
        env['MNET_ADMIN_PASSWORD'] = password
        self.log = (self.work / 'control.log').open('w')
        self.process = subprocess.Popen([str(binary), '-listen', '127.0.0.1:%d' % port, '-base-url', self.base,
                                         '-data', str(self.data)], stdout=self.log, stderr=subprocess.STDOUT, env=env)
        # 127.0.0.1 is never reached through a proxy, whatever the environment says.
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                                  urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        deadline = time.monotonic() + 30
        while True:
            try:
                if self.opener.open(self.base + '/healthz', timeout=2).status == 200:
                    break
            except OSError:
                pass
            if self.process.poll() is not None or time.monotonic() > deadline:
                raise RuntimeError('the throwaway server did not start')
            time.sleep(0.25)
        self.post('/admin/api/login', {'password': password})

    def post(self, path, body):
        request = urllib.request.Request(self.base + path, json.dumps(body).encode(),
                                         {'Content-Type': 'application/json', 'Origin': self.base})
        return json.load(self.opener.open(request, timeout=5))

    def network(self, name):
        return self.post('/admin/api/networks', {'name': name})['id']

    def authkey(self, network_id):
        return self.post('/admin/api/authkeys', {'network_id': network_id, 'reusable': False})['key']

    def invite(self, network_id):
        return self.post('/admin/api/invites', {'network_id': network_id})

    def nodes(self, network_id):
        state = json.load(self.opener.open(self.base + '/admin/api/state', timeout=5))
        online = state.get('online_by_node') or {}
        return [{'id': node.get('id'), 'name': node.get('name'), 'ipv4': node.get('ipv4'),
                 'approved': node.get('approved') is True, 'online': online.get(node.get('id')) is True}
                for node in state.get('nodes') or [] if node.get('network_id') == network_id]

    def leaves(self):
        try:
            lines = Path(str(self.data) + '.audit.jsonl').read_text().splitlines()
        except OSError:
            return 0
        count = 0
        for line in lines:
            try:
                count += json.loads(line).get('event') == 'node_leave'
            except ValueError:
                pass
        return count

    def stop(self):
        stop_process(self.process)
        self.log.close()


class Peer:
    """The test device: a userspace Mnet node that answers over the tunnel and can ask to view."""

    def __init__(self, binary, work, server, network, key, screen_seconds, start_seconds, timeout_seconds):
        self.work = Path(work) / 'peer'
        self.work.mkdir()
        os.chmod(self.work, 0o700)
        config = self.work / 'peer.json'
        config.write_text(json.dumps({'Server': server, 'Network': network, 'Key': key, 'Root': str(self.work),
                                      'ViewOnly': True, 'ScreenSeconds': screen_seconds,
                                      'StartSeconds': start_seconds}))
        os.chmod(config, 0o600)
        env = os.environ.copy()
        env['MNET_NATIVE_PEER_CONFIG'] = str(config)
        env['MNET_NATIVE_PEER_OPERATOR_RUN'] = '1'
        env.pop('GITHUB_ACTIONS', None)
        self.log = (self.work / 'peer.log').open('w')
        self.process = subprocess.Popen([str(binary), '-test.run', '^TestNativeKernelPeerFixture$', '-test.timeout', '%ds' % timeout_seconds],
                                        stdout=self.log, stderr=subprocess.STDOUT, env=env, cwd=self.work)
        ready = self.work / 'peer-ready.json'
        deadline = time.monotonic() + 60
        while not ready.exists():
            if self.process.poll() is not None or time.monotonic() > deadline:
                raise RuntimeError('the test device did not join the throwaway server')
            time.sleep(0.25)
        time.sleep(0.25)
        self.ip = json.loads(ready.read_text())['ipv4']

    def view(self, address):
        (self.work / 'screen-start').write_text(address + '\n')

    def _flags(self, name):
        try:
            value = json.loads((self.work / name).read_text())
        except (OSError, ValueError):
            return {}
        return value if isinstance(value, dict) else {}

    def saw_frame(self):
        return self._flags('screen-proof.json').get('one_decoded_frame') is True

    def view_attempts(self):
        """Counts only: connections that reached the phone's sharing port, and sessions let in."""
        flags = self._flags('screen-attempts.json')
        return {name: flags[name] for name in ('reached', 'admitted') if isinstance(flags.get(name), int)}

    def saw_connection(self):
        flags = self._flags('peer-packets.json')
        return flags.get('peerInboundSYN') is True and flags.get('peerOutboundSYNACK') is True

    def stop(self):
        stop_process(self.process)
        self.log.close()


def peer_waits(step_wait, screen_wait):
    """How long the test device waits for the viewing step, and how long it may run at all.

    The viewing step comes after two waits for the person (join, start sharing)
    and the checks between them; the device then stays up through leave and the
    second network. A test device that gave up early would fail the share step
    on a run that did nothing wrong.
    """
    start = 3 * step_wait + 300
    return start, start + screen_wait + 3 * step_wait + 600


def stop_process(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=10)


class Journey:
    """The steps, in order. Everything it touches is handed in, so a test can stand in for all of it."""

    def __init__(self, phone, control, peer, apk, output, port=8080, step_wait=300, screen_wait=180, camera=True,
                 keep_installed=False, replace_existing=False, show_qr=None, say=print, sleep=time.sleep,
                 clock=time.monotonic, poll=2.0, settle=20):
        self.phone, self.control, self.peer, self.apk = phone, control, peer, apk
        self.output, self.port = Path(output), port
        self.step_wait, self.screen_wait, self.camera = step_wait, screen_wait, camera
        self.keep_installed, self.replace_existing = keep_installed, replace_existing
        self.show_qr = show_qr
        self._say, self.sleep, self.clock, self.poll, self.settle = say, sleep, clock, poll, settle
        self.results, self.secrets = [], []
        self.installed = self.forwarded = False
        self.start_time = ''
        self.networks = {}
        self.node = None  # the phone as the server lists it on the first network

    # Reporting. A key never reaches the screen or a file, even by mistake.
    def clean(self, text):
        for secret in self.secrets:
            if secret:
                text = text.replace(secret, '[key removed]')
        return text

    def say(self, text):
        self._say(self.clean(text))

    def ask(self, text):
        self.say('\nON THE PHONE: ' + text)

    def record(self, status, step, detail):
        self.results.append({'step': step, 'status': status, 'detail': self.clean(detail)})
        self.say('%-7s %-15s %s' % (status, step, detail))

    def status(self, step):
        for result in self.results:
            if result['step'] == step:
                return result['status']
        return None

    def until(self, probe, seconds):
        """The first true value of probe within seconds, else None."""
        deadline = self.clock() + seconds
        while True:
            try:
                value = probe()
            except (OSError, ValueError, RuntimeError):
                value = None
            if value:
                return value
            if self.clock() >= deadline:
                return None
            self.sleep(self.poll)

    # What the phone says about itself.
    def foreground(self, service):
        code, text = self.phone.shell('dumpsys activity services ' + PACKAGE)
        ours = False
        for line in text.splitlines():
            if 'ServiceRecord{' in line:
                ours = ('/.' + service) in line
            elif ours and 'isForeground=true' in line:
                return True
        return False

    def in_front(self):
        code, text = self.phone.shell('dumpsys activity activities')
        return any('ResumedActivity' in line and (PACKAGE + '/') in line for line in text.splitlines())

    def has_address(self, address):
        for command in ('ip -4 -o addr show', 'ifconfig'):
            code, text = self.phone.shell(command)
            if re.search(r'(inet |addr:)' + re.escape(address) + r'(/|\s)', text):
                return True
        return False

    def notifications_allowed(self):
        code, text = self.phone.shell('dumpsys package ' + PACKAGE)
        for line in text.splitlines():
            if 'android.permission.POST_NOTIFICATIONS: granted=' in line:
                return 'granted=true' in line
        return True  # before Android 13 there is nothing to grant

    def notification_actions(self):
        """'stop', 'other' or 'none': what Mnet's notifications offer, as far as adb lists it."""
        code, text = self.phone.shell('dumpsys notification')
        ours = listed = stop = False
        for line in text.splitlines():
            if 'NotificationRecord(' in line:
                ours = ('pkg=' + PACKAGE + ' ') in line
            elif ours and re.match(r'^ *\[\d+\] "', line):
                listed = True
                stop = stop or '"Stop sharing"' in line
        return 'stop' if stop else 'other' if listed else 'none'

    def open_link(self, link):
        if not re.fullmatch(r"mnet://invite\?[A-Za-z0-9%&=._~-]+", link):
            raise RuntimeError('refusing to send an invite link with unexpected characters to the phone')
        # The link holds an invite key. Some phones' adbd log every command line they are given (a Galaxy
        # A12s does), so the command goes to the phone's shell on standard input, never as an argument.
        code, text = self.phone.run('shell', stdin="am start -W -a android.intent.action.VIEW -d '%s' %s\n" % (link, PACKAGE))
        return code == 0 and 'Error' not in text

    def joined(self, network):
        """The phone's node on network once it is approved and connected to the server."""
        for node in self.control.nodes(self.networks[network]):
            # The test device is on the first network only. Each network numbers its
            # devices from the start, so the same address on the second is the phone.
            if network == FIRST and node['ipv4'] == self.peer.ip:
                continue
            if node['approved'] and node['online']:
                return node
        return None

    def connected_faults(self, node):
        faults = []
        if not self.until(lambda: self.foreground('MnetVpnService'), self.settle):
            faults.append("Mnet's VPN service is not running in the foreground")
        if not self.until(lambda: self.has_address(node['ipv4']), self.settle):
            faults.append('no interface on the phone has the address the server gave it')
        return faults

    # The steps.
    def install(self):
        code, text = self.phone.shell("date '+%m-%d %H:%M:%S.000'")
        self.start_time = text.strip() if TIME_FORMAT.match(text.strip()) else ''
        if self.replace_existing and ('package:' + PACKAGE) in self.phone.shell('pm list packages')[1].splitlines():
            self.phone.run('uninstall', PACKAGE, timeout=120)
        code, text = self.phone.run('install', '-r', self.apk, timeout=300)
        if code != 0 or 'Success' not in text:
            return self.record('FAIL', 'install', 'adb could not install the test build')
        self.installed = True
        code, text = self.phone.run('reverse', 'tcp:%d' % self.port, 'tcp:%d' % self.port)
        if code != 0:
            return self.record('FAIL', 'install', 'adb could not forward port %d from the phone to this computer' % self.port)
        self.forwarded = True
        self.phone.shell('am start -W -n ' + ACTIVITY)
        if not self.until(self.in_front, self.settle):
            return self.record('FAIL', 'install', 'the test build is installed but Mnet did not come to the front')
        self.record('PASS', 'install', 'the test build is installed and Mnet is in front')

    def join(self):
        self.networks[FIRST] = self.control.network(FIRST) if FIRST not in self.networks else self.networks[FIRST]
        link, key = app_link(self.control.invite(self.networks[FIRST])['link'])
        self.secrets.append(key)
        if not self.open_link(link):
            return self.record('FAIL', 'join', 'the invite link could not be opened on the phone')
        self.ask('Mnet asks "Join %s?". Tap Join, then Agree, then allow Android\'s VPN request, '
                 'and allow notifications when asked. You have %d seconds.' % (FIRST, self.step_wait))
        node = self.until(lambda: self.joined(FIRST), self.step_wait)
        if not node:
            return self.record('FAIL', 'join', 'the server did not list the phone as approved and connected within %d seconds'
                               % self.step_wait)
        self.node = node
        faults = self.connected_faults(node)
        if faults:
            return self.record('FAIL', 'join', 'the server lists the phone, but ' + '; '.join(faults))
        self.record('PASS', 'join', 'the server lists the phone as approved and connected, the VPN service is in the '
                    'foreground and the phone has the address the server gave it')

    def tunnel(self):
        code, text = self.phone.shell('ping -c 3 -W 3 ' + self.peer.ip, timeout=40)
        found = re.search(r'(\d+)(?: packets)? received', text)
        answered = int(found.group(1)) if found else 0
        # A connection the phone opens to the test device, seen on the test device's side of the tunnel.
        self.phone.shell('toybox nc -w 3 %s %d </dev/null' % (self.peer.ip, PEER_PORT), timeout=20)
        seen = bool(self.until(self.peer.saw_connection, 6))
        if answered == 0 and not seen:
            return self.record('FAIL', 'tunnel', 'no ping to the test device was answered and it saw no connection from the phone')
        if answered == 0:
            return self.record('FAIL', 'tunnel', 'the test device saw a connection from the phone, but no ping to it was answered')
        self.record('PASS', 'tunnel', '%d of 3 pings to the test device were answered over the tunnel; the test device %s'
                    % (answered, 'saw a connection from the phone' if seen else 'saw no connection from the phone (not required)'))

    def share(self):
        self.ask('go to Mnet\'s first page, tap Share this screen, tap Start hosting and allow Android\'s screen '
                 'sharing request. You have %d seconds.' % self.step_wait)
        if not self.until(lambda: self.foreground('HostSessionService'), self.step_wait):
            return self.record('FAIL', 'share', 'no screen sharing start was seen within %d seconds' % self.step_wait)
        self.sleep(self.poll)
        notes, faults = [], []
        if not self.notifications_allowed():
            notes.append('notifications are not allowed on the phone, so the sharing notification was not checked')
        else:
            actions = self.notification_actions()
            if actions == 'stop':
                notes.append('its notification offers Stop sharing')
            elif actions == 'other':
                faults.append('its notifications list their actions and none is Stop sharing')
            else:
                notes.append('this Android build does not list notification actions over adb')
        self.peer.view(self.node['ipv4'])
        self.ask('Mnet asks whether %s may view this phone. Tap Allow viewing. If the question goes away, it comes '
                 'back within a few seconds. You have %d seconds.' % (PEER_NAME, self.screen_wait))
        if not self.until(self.peer.saw_frame, self.screen_wait + 15):
            attempts = self.peer.view_attempts()
            if attempts.get('admitted'):
                how = 'it was let in but got no picture'
            elif attempts.get('reached'):
                how = 'it reached the phone %d times and was not let in' % attempts['reached']
            else:
                how = "it never reached the phone's sharing port"
            faults.append('the test device decoded no picture of the screen within %d seconds (%s)' % (self.screen_wait, how))
        if faults:
            return self.record('FAIL', 'share', 'screen sharing is running, but ' + '; '.join(faults))
        self.record('PASS', 'share', 'screen sharing runs in the foreground and the test device decoded a picture of the '
                    'screen; ' + '; '.join(notes))

    def leave(self):
        self.ask('go back to Mnet\'s first page, tap View connection details, tap Leave this network, then Leave. '
                 'You have %d seconds.' % self.step_wait)
        gone = self.until(lambda: self.node['id'] not in [node['id'] for node in self.control.nodes(self.networks[FIRST])],
                          self.step_wait)
        if not gone:
            return self.record('FAIL', 'leave', 'the server still lists the phone after %d seconds' % self.step_wait)
        faults = []
        if not self.until(lambda: not self.has_address(self.node['ipv4']), self.settle):
            faults.append('the phone still has its tunnel address')
        leaves = self.control.leaves()
        if leaves != 1:
            faults.append('the server\'s audit log has %d leave records, not 1' % leaves)
        if faults:
            return self.record('FAIL', 'leave', 'the server no longer lists the phone, but ' + '; '.join(faults))
        self.record('PASS', 'leave', 'the server no longer lists the phone, its tunnel address is gone and the audit log '
                    'has one leave record')

    def second(self, step, by_camera):
        if SECOND not in self.networks:
            self.networks[SECOND] = self.control.network(SECOND)
        invite = self.control.invite(self.networks[SECOND])
        link, key = app_link(invite['link'])
        self.secrets.append(key)
        if by_camera:
            where = self.show_qr(invite['qr'])
            self.ask('open the camera and point it at the QR code %s. Open the link it offers, tap Open in Mnet, '
                     'then Join. You have %d seconds.' % (where, self.step_wait))
        else:
            if not self.open_link(link):
                return self.record('FAIL', step, 'the invite link could not be opened on the phone')
            self.ask('Mnet asks "Join %s?". Tap Join. You have %d seconds.' % (SECOND, self.step_wait))
        node = self.until(lambda: self.joined(SECOND), self.step_wait)
        if not node:
            return self.record('FAIL', step, 'the server did not list the phone on %s within %d seconds' % (SECOND, self.step_wait))
        faults = self.connected_faults(node)
        if faults:
            return self.record('FAIL', step, 'the server lists the phone on %s, but %s' % (SECOND, '; '.join(faults)))
        how = 'an invite that was only ever shown as a QR code' if by_camera else 'an invite link opened over adb'
        self.record('PASS', step, 'the phone joined %s with %s, and is connected with the address the server gave it' % (SECOND, how))

    def clean_log(self):
        if not self.start_time:
            return self.record('NOT-RUN', 'clean-log', 'the phone\'s time could not be read, so its log could not be bounded to this run')
        since = "-T '%s'" % self.start_time
        code, crash = self.phone.shell('logcat -d -b crash ' + since, timeout=120)
        code, events = self.phone.shell('logcat -d -b events ' + since, timeout=120)
        code, everything = self.phone.shell('logcat -d ' + since, timeout=180)
        lines = []
        for pid in sorted(set(re.findall(r' Process: %s, PID: (\d+)' % re.escape(PACKAGE), crash))):
            lines += [line for line in crash.splitlines() if len(line.split()) > 2 and line.split()[2] == pid]
        lines += [line for line in crash.splitlines() if ('Fatal signal' in line and '(%s)' % PACKAGE in line)
                  or '>>> %s <<<' % PACKAGE in line]
        lines += [line for line in events.splitlines() if 'am_anr' in line and PACKAGE in line]
        keys = sum(text.count(secret) for text in (crash, events, everything) for secret in self.secrets if secret)
        faults = []
        if lines:
            (self.output / 'crash-and-anr-lines.txt').write_text(self.clean('\n'.join(lines)) + '\n')
            faults.append('%d crash or not-responding lines for Mnet (crash-and-anr-lines.txt)' % len(lines))
        if keys:
            faults.append('an invite key appears %d times in the phone\'s log' % keys)
        if faults:
            return self.record('FAIL', 'clean-log', '; '.join(faults))
        self.record('PASS', 'clean-log', 'no crash or not-responding report for Mnet since the start, and no invite key '
                    'of this run in the phone\'s log')

    def cleanup(self):
        faults, notes = [], []
        if self.installed and self.keep_installed:
            notes.append('--keep-installed given, the test build stays on the phone')
        elif self.installed:
            code, text = self.phone.run('uninstall', PACKAGE, timeout=120)
            if code == 0 and 'Success' in text:
                self.installed = False
                notes.append('test build removed')
            else:
                faults.append('the test build could not be removed; remove Mnet from the phone by hand')
        if self.forwarded:
            code, text = self.phone.run('reverse', '--remove', 'tcp:%d' % self.port)
            if code == 0:
                self.forwarded = False
                notes.append('port forward removed')
            else:
                faults.append('the port forward could not be removed; it ends when the cable is unplugged')
        for name, thing in (('test device', self.peer), ('server', self.control)):
            try:
                thing.stop()
                notes.append(name + ' stopped')
            except (OSError, RuntimeError, subprocess.TimeoutExpired):
                faults.append('the %s on this computer could not be stopped' % name)
        if faults:
            return self.record('FAIL', 'cleanup', '; '.join(faults))
        self.record('PASS', 'cleanup', '; '.join(notes))

    def run(self):
        try:
            self.install()
            if self.status('install') == 'PASS':
                self.join()
            else:
                self.record('NOT-RUN', 'join', 'the test build is not ready on the phone')
            for step, action in (('tunnel', self.tunnel), ('share', self.share), ('leave', self.leave)):
                if self.status('join') == 'PASS':
                    action()
                else:
                    self.record('NOT-RUN', step, 'the phone did not join the first network')
            # A second network needs the phone to be off the first, or never on it.
            free = self.status('leave') == 'PASS' or (self.status('install') == 'PASS' and self.node is None)
            if not free:
                reason = ('the phone is still on the first network' if self.status('install') == 'PASS'
                          else 'the test build is not ready on the phone')
                self.record('NOT-RUN', 'qr-join', reason)
                self.record('NOT-RUN', 'second-network', reason)
            else:
                if self.camera:
                    self.second('qr-join', True)
                else:
                    self.record('NOT-RUN', 'qr-join', 'no camera step was asked for (--no-camera)')
                if self.status('qr-join') == 'PASS':
                    self.record('NOT-RUN', 'second-network', 'the QR code already joined the second network')
                else:
                    self.second('second-network', False)
            if self.status('install') == 'PASS':
                self.clean_log()
            else:
                self.record('NOT-RUN', 'clean-log', 'the test build is not ready on the phone')
        except KeyboardInterrupt:
            self.say('\ninterrupted; cleaning up')
        except (OSError, ValueError, RuntimeError) as failure:
            # A step this script could not carry out is a failure of the run, never a silent gap.
            self.record('FAIL', self.next_step(), 'the script could not carry out this step: ' + str(failure))
        finally:
            for step in STEPS[:-1]:
                if self.status(step) is None:
                    self.record('NOT-RUN', step, 'the run ended before this step')
            self.cleanup()
        return 1 if any(result['status'] == 'FAIL' for result in self.results) else 0

    def next_step(self):
        for step in STEPS:
            if self.status(step) is None:
                return step
        return 'cleanup'

    def write(self, facts):
        self.output.mkdir(parents=True, exist_ok=True)
        (self.output / 'results.txt').write_text(''.join('%-7s %-15s %s\n' % (r['status'], r['step'], r['detail'])
                                                         for r in self.results))
        (self.output / 'summary.json').write_text(json.dumps(dict(facts, steps=self.results), indent=2) + '\n')


def stop_on_signals():
    """End the run through its cleanup on any request to stop.

    Started in the background, a process ignores Ctrl-C's signal, and the
    usual way to stop one would skip the cleanup and leave the test build,
    the server and the test device behind.
    """
    def interrupt(number, frame):
        raise KeyboardInterrupt

    for name in ('SIGINT', 'SIGTERM', 'SIGHUP'):
        if hasattr(signal, name):  # Windows has no SIGHUP
            signal.signal(getattr(signal, name), interrupt)


def find_adb():
    if os.environ.get('ADB'):
        return os.environ['ADB']
    found = shutil.which('adb')
    if found:
        return found
    for home in (os.environ.get('ANDROID_HOME'), os.environ.get('ANDROID_SDK_ROOT')):
        if home and (Path(home) / 'platform-tools/adb').exists():
            return str(Path(home) / 'platform-tools/adb')
    return 'adb'


def main(argv=None):
    parser = argparse.ArgumentParser(description='Connected checks of Mnet on one attached phone. You do the taps.')
    parser.add_argument('--any-device', action='store_true', help='accept a non-Samsung device (the result is then not Samsung evidence)')
    parser.add_argument('--replace-existing', action='store_true', help='uninstall an installed au.fintex.mnet first; this erases its saved identity')
    parser.add_argument('--keep-installed', action='store_true', help='leave the test build on the phone at the end')
    parser.add_argument('--no-camera', action='store_true', help='skip the QR code step; the second invite is opened over adb')
    parser.add_argument('--output', help='evidence directory (default ./phone-journey-<time>)')
    parser.add_argument('--port', type=int, default=8080, help='port of the throwaway server on this computer and on the phone (default 8080)')
    parser.add_argument('--step-wait', type=int, default=300, help='seconds you have for each thing asked of you (default 300)')
    parser.add_argument('--apk', help='a test build made earlier by this script, instead of building one')
    parser.add_argument('--aar', help='engine library for the test build (default MNET_ANDROID_AAR, else mobile/mnet.aar when present, else built with gomobile)')
    parser.add_argument('--bin', help='directory with mnet-control and native-peer, instead of building them')
    args = parser.parse_args(argv)

    adb = find_adb()
    work = None
    control = peer = None
    try:
        serial = attached(adb)
        phone = Phone(adb, serial)
        facts = preflight(phone, args.any_device, args.replace_existing)
        if args.apk and not Path(args.apk).is_file():
            raise Refused('no app file at ' + args.apk)
        commit = quiet(['git', 'rev-parse', 'HEAD'], cwd=ROOT).strip()
        dirty = bool(quiet(['git', 'status', '--porcelain'], cwd=ROOT).strip())
        output = Path(args.output or time.strftime('./phone-journey-%Y%m%d-%H%M%S'))
        output.mkdir(parents=True, exist_ok=True)
        work = Path(tempfile.mkdtemp(prefix='mnet-phone-journey-'))
        os.chmod(work, 0o700)
        print('phone: %s %s, Android %s%s' % (facts['manufacturer'], facts['model'], facts['android_release'],
                                             ', One UI code ' + facts['one_ui'] if facts['one_ui'] else ''))
        print('source: commit %s%s' % (commit[:12], ' (uncommitted changes are NOT in the test build)' if dirty else ''))
        if args.bin:
            binaries = Path(args.bin)
        else:
            print('building the throwaway server and the test device')
            binaries = work / 'bin'
            binaries.mkdir()
            quiet(['go', 'build', '-o', binaries / 'mnet-control', './cmd/mnet-control'], cwd=ROOT, timeout=900)
            quiet(['go', 'test', '-c', '-o', binaries / 'native-peer', './cmd/mnetd'], cwd=ROOT, timeout=900)
        if args.apk:
            apk = Path(args.apk)
        else:
            sys.path.insert(0, str(Path(__file__).resolve().parent))
            import android_test_build
            aar = args.aar or os.environ.get('MNET_ANDROID_AAR')
            if not aar and (ROOT / 'mobile/mnet.aar').is_file():
                aar = ROOT / 'mobile/mnet.aar'
                print('engine library: mobile/mnet.aar from %s (delete it to have it rebuilt)'
                      % time.strftime('%Y-%m-%d %H:%M', time.localtime(aar.stat().st_mtime)))
            print('building the test build of the app' + ('' if aar else ' and its engine library (minutes)'))
            apk = android_test_build.build(ROOT, work / 'source', aar, quiet, timeout=1800) / 'mnet.apk'
        control = Control(binaries / 'mnet-control', work, args.port)
        first = control.network(FIRST)
        peer_key = control.authkey(first)
        start_seconds, timeout_seconds = peer_waits(args.step_wait, 180)
        peer = Peer(binaries / 'native-peer', work, control.base, FIRST, peer_key, 180, start_seconds, timeout_seconds)

        def show_qr(rows):
            (work / 'invite-qr.svg').write_text(qr_svg(rows))
            if sys.stdout.isatty():
                print('\n' + qr_text(rows) + '\n')
                return 'above (it is also the picture %s)' % (work / 'invite-qr.svg')
            return 'in the picture ' + str(work / 'invite-qr.svg') + ' (open it on this computer\'s screen)'

        journey = Journey(phone, control, peer, apk, output, port=args.port, step_wait=args.step_wait,
                          camera=not args.no_camera, keep_installed=args.keep_installed,
                          replace_existing=args.replace_existing, show_qr=show_qr)
        journey.secrets.append(peer_key)
        journey.networks[FIRST] = first
        print('\nYou will be asked for each tap on a line that starts with ON THE PHONE. Keep the phone unlocked.\n')
        stop_on_signals()
        started = time.strftime('%Y-%m-%dT%H:%M:%S%z')
        status = journey.run()
        control = peer = None  # stopped by the journey's cleanup
        journey.write(dict(facts, commit=commit, uncommitted_changes=dirty, started=started,
                           finished=time.strftime('%Y-%m-%dT%H:%M:%S%z'),
                           server='throwaway, on this computer, reached over adb reverse, plain HTTP',
                           samsung=facts['manufacturer'].lower() == 'samsung'))
        counts = {name: sum(r['status'] == name for r in journey.results) for name in ('PASS', 'FAIL', 'NOT-RUN')}
        print('\n%d passed, %d failed, %d not run. Results: %s' % (counts['PASS'], counts['FAIL'], counts['NOT-RUN'],
                                                                 output / 'results.txt'))
        return status
    except Refused as refusal:
        print('REFUSED: ' + str(refusal), file=sys.stderr)
        return 2
    except (OSError, RuntimeError, subprocess.TimeoutExpired) as failure:
        print('REFUSED: could not prepare the run: ' + str(failure), file=sys.stderr)
        return 2
    finally:
        for thing in (peer, control):
            if thing is not None:
                try:
                    thing.stop()
                except (OSError, RuntimeError, subprocess.TimeoutExpired):
                    pass
        if work is not None:
            shutil.rmtree(work, ignore_errors=True)


if __name__ == '__main__':
    sys.exit(main())
