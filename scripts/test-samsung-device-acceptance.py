#!/usr/bin/env python3
"""Unit tests for scripts/samsung-device-acceptance.sh against a fake adb.

No phone, emulator or real adb is involved. These tests establish the runner's
refusal logic, the commands it is willing to send and how it reports; they are
not a device result.
"""
from pathlib import Path
import json
import os
import shutil
import stat
import subprocess
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[1]
RUNNER = ROOT / 'scripts/samsung-device-acceptance.sh'
PACKAGE = 'au.fintex.mnet'
# Nobody's invite: a host that cannot exist and a label where a key would be.
DUMMY_LINK = 'mnet://invite?s=https%3A%2F%2Facceptance.invalid&n=acceptance&k=mnet_acceptance-dummy-not-a-key'

FAKE_ADB = r'''#!/usr/bin/env python3
"""Scripted stand-in for adb. Records every invocation; models one small app."""
import json, os, sys
state_path, log_path = os.environ['FAKE_ADB_STATE'], os.environ['FAKE_ADB_LOG']
state = json.load(open(state_path))
args = sys.argv[1:]
with open(log_path, 'a') as log:
    log.write(json.dumps(args) + '\n')
if args[:1] == ['-s']:
    args = args[2:]
def save():
    json.dump(state, open(state_path, 'w'))
def out(text=''):
    sys.stdout.write(text + '\n')
PKG = 'au.fintex.mnet'
W, H = (2340, 1080) if state['settings']['system:user_rotation'] == '1' else (1080, 2340)
# Sideways, a phone with the camera cutout on that side starts the window beside it (a Galaxy A12s: 43 px).
LEFT = 43 if state.get('side_cutout') and state['settings']['system:user_rotation'] == '1' else 0
def node(text='', rid='', cls='android.widget.TextView', pkg=PKG, password=False, bounds=(0, 0, 10, 10), close=True):
    return ('<node index="0" text="%s" resource-id="%s" class="%s" package="%s" content-desc="" checkable="false" '
            'checked="false" clickable="true" enabled="true" focusable="true" focused="false" scrollable="false" '
            'long-clickable="false" password="%s" selected="false" bounds="[%d,%d][%d,%d]"%s>' % (
                text, rid, cls, pkg, 'true' if password else 'false', bounds[0], bounds[1], bounds[2], bounds[3],
                ' /' if close else ''))
def button(text, rid, row):
    return node(text, PKG + ':id/' + rid if rid else '', 'android.widget.Button', bounds=(60, 300 + row * 200, W - 60, 440 + row * 200))
def screen_nodes():
    screen = state['screen']
    if screen == 'launcher':
        return [node('Apps', pkg='com.sec.android.app.launcher')], 'com.sec.android.app.launcher'
    if screen == 'system-capture':
        return [node('Start recording or casting?', pkg='com.android.systemui')], 'com.android.systemui'
    if screen == 'home':
        scrolled = state.get('scroll', 0)
        # Before a network is joined there is no device list, and so no view_peer_button.
        if state.get('invite_open'):
            top = [node('Not connected'),
                   node(state.get('invite_text', ''), PKG + ':id/invite_link', 'android.widget.EditText', bounds=(60, 300, W - 60, 440)),
                   button('Paste', 'invite_paste_button', 1), button('Continue', 'invite_continue_button', 2)]
        else:
            top = [node('Not connected'), button('Join with an invite', 'connect_button', 0)]
        # Share this screen is offered only once the phone has joined a network.
        # A build from before that rule shows it on the first page.
        low = [button('Advanced: set up manually', '', 1), button('Privacy and support', 'privacy_support_button', 2)]
        if state.get('old_build'):
            low.insert(0, button('Share this screen', 'host_session_button', 0))
        if state.get('setup_open'):
            low += [node('', PKG + ':id/server_url', 'android.widget.EditText', bounds=(60, 900, W - 60, 1000)),
                    node(state.get('typed_key', ''), PKG + ':id/auth_key', 'android.widget.EditText', password=True, bounds=(60, 1050, W - 60, 1150))]
        return (low if scrolled else top), PKG
    if screen == 'privacy':
        return [node('Privacy and support', 'android:id/alertTitle'), node('Close', 'android:id/button2', 'android.widget.Button', bounds=(100, 1500, 400, 1600))], PKG
    if screen == 'invite-question':
        return [node('Join acceptance?', 'android:id/alertTitle'),
                node('Not now', 'android:id/button2', 'android.widget.Button', bounds=(100, 1500, 400, 1600)),
                node('Join', 'android:id/button1', 'android.widget.Button', bounds=(500, 1500, 900, 1600))], PKG
    if screen == 'system-vpn':
        return [node('Connection request', pkg='com.android.vpndialogs')], 'com.android.vpndialogs'
    if screen == 'hosting':
        status = 'Connect to your network first' if state.get('host_refused') else 'Not sharing'
        return [node('Share this screen'), node(status), button('Start hosting', 'start_hosting_button', 1), button('Stop hosting', '', 6)], PKG
    raise SystemExit('fake adb: unknown screen ' + screen)
def dump():
    nodes, package = screen_nodes()
    return ("<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation=\"0\">"
            + node(cls='android.widget.FrameLayout', pkg=package, bounds=(LEFT, 0, W, H), close=False)
            + ''.join(nodes) + ''.join(beside_cutout(package)) + '</node></hierarchy>')
def beside_cutout(package):
    # As that phone dumps it: the bar backgrounds follow the page, and the navigation bar's is empty at 0,0.
    if not LEFT:
        return []
    return [node('', 'android:id/statusBarBackground', 'android.view.View', pkg=package, bounds=(LEFT, 0, W, 45)),
            node('', 'android:id/navigationBarBackground', 'android.view.View', pkg=package, bounds=(0, 0, 0, 0))]
def tapped(x, y):
    import re
    nodes, package = screen_nodes()
    for item in nodes:
        m = re.search(r'text="([^"]*)" resource-id="([^"]*)".*bounds="\[(\d+),(\d+)\]\[(\d+),(\d+)\]"', item)
        l, t, r, b = map(int, m.groups()[2:])
        if l <= x < r and t <= y < b:
            return m.group(1), m.group(2), package
    return None, None, package
def tap(x, y):
    text, rid, package = tapped(x, y)
    state.setdefault('taps', []).append([state['screen'], text, rid, package])
    screen = state['screen']
    if package != PKG:
        state['foreign_taps'] = state.get('foreign_taps', 0) + 1
    elif screen == 'home':
        if rid.endswith('privacy_support_button'): state['screen'] = 'privacy'
        elif rid.endswith('connect_button'): state['invite_open'] = True
        elif rid.endswith('host_session_button'): state['screen'] = 'hosting'
        elif text == 'Advanced: set up manually': state['setup_open'] = True
        # A build that takes any text for an invite asks about it.
        elif rid.endswith('invite_continue_button') and state.get('accepts_anything'): state['screen'] = 'invite-question'
    elif screen == 'invite-question' and rid == 'android:id/button1':
        state['vpn'] = True; state['screen'] = 'home'
    elif screen == 'invite-question' and rid == 'android:id/button2':
        state['screen'] = 'home'
    elif screen == 'privacy' and rid == 'android:id/button2':
        state['screen'] = 'home'
    elif screen == 'hosting' and rid.endswith('start_hosting_button'):
        if state.get('old_build'): state['screen'] = 'system-capture'
        else: state['host_refused'] = True
    state['scroll'] = 0 if state['screen'] != 'home' else state.get('scroll', 0)
def shell(cmd):
    words = cmd.split()
    if words[0] == 'getprop':
        out(state['props'].get(words[1], '')); return
    if words[:2] == ['settings', 'get']:
        out(state['settings'].get(words[2] + ':' + words[3], 'null')); return
    if words[:2] == ['settings', 'put']:
        state['settings'][words[2] + ':' + words[3]] = words[4]; save(); return
    if words[:2] == ['wm', 'size']: out('Physical size: 1080x2340'); return
    if words[:2] == ['wm', 'density']: out('Physical density: 450'); return
    if words[:3] == ['pm', 'list', 'packages']:
        for package in state['packages']:
            if len(words) == 3 or words[3] in package: out('package:' + package)
        return
    if words[0] == 'date': out('12-11 10:00:00.000'); return
    if words[:2] == ['am', 'start'] and 'android.intent.action.VIEW' in words:
        state.setdefault('links', []).append(cmd)
        if PKG not in state['packages'] or state.get('no_invite_filter'):
            out('Error: Activity not started, unable to resolve Intent'); save(); return
        # A build that acts on a link without asking: Android's VPN request appears, or it just connects.
        if state.get('link_joins') == 'prompt': state['screen'] = 'system-vpn'
        elif state.get('link_joins') == 'silently': state['vpn'] = True
        else: state['screen'] = 'invite-question'
        # Asks, and connects behind the question.
        if state.get('link_joins') == 'after-asking': state['vpn'] = True
        save(); out('Status: ok'); return
    if words[:2] == ['am', 'start']:
        if PKG not in state['packages']: out('Error: Activity class does not exist.'); sys.exit(1)
        if state.get('locked'): out('Status: ok'); return
        state.update(screen='home', scroll=0, setup_open=False, host_refused=False, invite_open=False); state['pid'] = state.get('pid', 4000) + 1
        save(); out('Status: ok'); out('LaunchState: COLD'); return
    if words[:2] == ['am', 'force-stop']:
        state['screen'] = 'launcher'; save(); return
    if words[:2] == ['am', 'get-standby-bucket']: out(state.get('bucket', '10')); return
    if words[0] == 'pidof':
        if state['screen'] != 'launcher' or state.get('vpn'): out(str(state.get('pid', 4000)))
        else: sys.exit(1)
        return
    if words[:2] == ['input', 'tap']:
        tap(int(words[2]), int(words[3])); save(); return
    if words[:2] == ['input', 'swipe']:
        # A finger moving up reveals the lower part of the page. A swipe that starts outside the window moves nothing.
        x0, y0, x1, y1 = map(int, words[2:6])
        if LEFT <= x0 < W and 0 <= y0 < H and y1 != y0:
            state['scroll'] = 1 if y1 < y0 else 0
        save(); return
    if words[:2] == ['input', 'keyevent']:
        back = {'privacy': 'home', 'invite-question': 'home', 'system-vpn': 'home', 'hosting': 'home', 'system-capture': 'hosting', 'home': 'launcher'}
        state['screen'] = back.get(state['screen'], state['screen']); state['scroll'] = 0; save(); return
    if words[:2] == ['input', 'text']:
        state['invite_text'] = words[2]; save(); return
    if words[0] == 'dumpsys':
        if words[1] == 'deviceidle': out('system-excidle,com.android.providers.downloads,10100'); return
        if words[1] == 'package': out('      android.permission.POST_NOTIFICATIONS: granted=%s' % ('true' if state.get('notifications', True) else 'false')); return
        if words[1] == 'activity' and words[2] == 'services':
            state['service_polls'] = state.get('service_polls', 0) + 1; save()
            if state.get('vpn'): out('  * ServiceRecord{1 u0 au.fintex.mnet/.MnetVpnService}'); out('    isForeground=true foregroundId=1 types=0x40000000')
            if state.get('hosting'):
                out('  * ServiceRecord{4 u0 au.fintex.mnet/.HostSessionService}'); out('    isForeground=true foregroundId=2 types=0x20')
            if state.get('hosting_fgs'):
                out('  * ServiceRecord{2 u0 au.fintex.mnet/.MnetVpnService}'); out('    isForeground=false foregroundId=0')
                out('  * ServiceRecord{3 u0 au.fintex.mnet/.HostSessionService}'); out('    isForeground=true foregroundId=2 types=0x20')
            return
        if words[1] == 'notification':
            listed = not state.get('no_action_dump')
            # Another app's notification, with the very action Mnet is checked for.
            out('    NotificationRecord(0x9: pkg=com.example.other user=UserHandle{0} id=7')
            out('      actions={'); out('        [0] "Stop sharing" -> PendingIntent{9: PendingIntentRecord{9 com.example.other startService}}'); out('      }')
            if state.get('vpn') and state.get('notifications', True):
                out('    NotificationRecord(0x1: pkg=au.fintex.mnet user=UserHandle{0} id=1 secret-text=100.64.0.7')
                if listed: out('      actions={'); out('        [0] "Disconnect" -> PendingIntent{1: PendingIntentRecord{1 au.fintex.mnet startService}}'); out('      }')
            if state.get('hosting') and state.get('notifications', True):
                out('    NotificationRecord(0x2: pkg=au.fintex.mnet user=UserHandle{0} id=2 secret-text=office-laptop')
                if listed and state.get('stop_action', True):
                    out('      actions={'); out('        [0] "Stop sharing" -> PendingIntent{2: PendingIntentRecord{2 au.fintex.mnet startService}}'); out('      }')
            return
        return
    if words[:3] == ['cmd', 'appops', 'get']: out('RUN_ANY_IN_BACKGROUND: allow'); return
    if words[0] == 'uiautomator':
        open('/dev/null', 'w').close(); out('UI hierchary dumped to: ' + words[2]); return
    if words[0] in ('cat', 'rm'): return
    raise SystemExit('fake adb: unsupported shell command: ' + cmd)
if args[:1] == ['version']: out('Android Debug Bridge version 1.0.41')
elif args[:1] == ['devices']:
    out('List of devices attached')
    for serial, kind in state['devices']: out(serial + '\t' + kind)
    out('')
elif args[:1] == ['install']:
    if state.get('install_fails'): out('Failure [INSTALL_FAILED_VERIFICATION_FAILURE]'); sys.exit(1)
    state['packages'].append(state.get('apk_package', PKG)); save(); out('Success')
elif args[:1] == ['uninstall']:
    if args[1] in state['packages']: state['packages'].remove(args[1]); state['vpn'] = False; state['screen'] = 'launcher'; save(); out('Success')
    else: out('Failure [DELETE_FAILED_INTERNAL_ERROR]'); sys.exit(1)
elif args[:1] == ['logcat']:
    if '-c' in args: raise SystemExit('fake adb: runner must not clear logcat')
    if 'crash' in args and state.get('crash'):
        out('12-11 10:00:05.000  4001  4001 E AndroidRuntime: FATAL EXCEPTION: main')
        out('12-11 10:00:05.000  4001  4001 E AndroidRuntime: Process: au.fintex.mnet, PID: 4001')
        out('12-11 10:00:05.000  9999  9999 E AndroidRuntime: Process: com.example.other, PID: 9999')
    if 'crash' in args and state.get('native_crash'):
        out('12-11 10:00:07.000  4001  4020 F libc    : Fatal signal 6 (SIGABRT), code -1 (SI_QUEUE) in tid 4020 (au.fintex.mnet), pid 4001 (au.fintex.mnet)')
        out('12-11 10:00:07.100  5005  5005 F DEBUG   : pid: 4001, tid: 4020, name: au.fintex.mnet  >>> au.fintex.mnet <<<')
        out('12-11 10:00:07.100  6006  6006 F DEBUG   : pid: 7001, tid: 7001, name: other  >>> com.example.other <<<')
    if 'events' in args and state.get('anr'):
        out('12-11 10:00:06.000  1000  1000 I am_anr  : [0,4001,au.fintex.mnet,0,Input dispatching timed out]')
elif args[:1] == ['exec-out']:
    if args[1] == 'screencap':
        sys.stdout.buffer.write(b'\x89PNG\r\n\x1a\nfake-' + state['screen'].encode())
    elif args[1] == 'uiautomator':
        if state.get('locked'): sys.stdout.write('ERROR: null root node returned by UiTestAutomationBridge.\n')
        else: sys.stdout.write(dump() + 'UI hierchary dumped to: /dev/tty\n')
    else: raise SystemExit('fake adb: unsupported exec-out')
elif args[:1] == ['shell']:
    shell(' '.join(args[1:]))
else:
    raise SystemExit('fake adb: unsupported command: ' + ' '.join(args))
'''


def base_state():
    return {
        'devices': [['R58M12345AB', 'device']],
        'props': {'ro.product.manufacturer': 'samsung', 'ro.product.model': 'SM-S911B',
                  'ro.build.version.release': '15', 'ro.build.version.sdk': '35',
                  'ro.build.version.oneui': '70000'},
        'settings': {'system:font_scale': '1.1', 'system:accelerometer_rotation': '1', 'system:user_rotation': '0'},
        'packages': ['com.sec.android.app.launcher'],
        'screen': 'launcher',
    }


class SamsungAcceptanceRunner(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix='mnet-samsung-runner-test-'))
        self.addCleanup(shutil.rmtree, self.tmp, True)
        fake = self.tmp / 'bin'
        fake.mkdir()
        adb = fake / 'adb'
        adb.write_text(FAKE_ADB)
        adb.chmod(adb.stat().st_mode | stat.S_IXUSR)
        self.adb = adb
        self.apk = self.tmp / 'mnet-debug.apk'
        self.apk.write_bytes(b'PK\x03\x04 not a real package')
        self.state = self.tmp / 'state.json'
        self.log = self.tmp / 'adb.log'
        self.out = self.tmp / 'evidence'

    def run_runner(self, *args, state=None, env=None, apk=True, vpn_wait='0', hosting_wait='0'):
        data = base_state()
        data.update(state or {})
        self.state.write_text(json.dumps(data))
        self.log.write_text('')
        environment = {'PATH': str(self.adb.parent) + os.pathsep + '/usr/bin:/bin', 'HOME': str(self.tmp),
                       'FAKE_ADB_STATE': str(self.state), 'FAKE_ADB_LOG': str(self.log),
                       'MNET_ACCEPTANCE_POLL_SECONDS': '0', 'MNET_ACCEPTANCE_SETTLE_SECONDS': '0'}
        environment.update(env or {})
        command = ['sh', str(RUNNER), '--output', str(self.out), '--vpn-wait', vpn_wait, '--hosting-wait', hosting_wait, *args]
        if apk:
            command.append(str(self.apk))
        return subprocess.run(command, capture_output=True, text=True, env=environment, timeout=120)

    def calls(self):
        return [json.loads(line) for line in self.log.read_text().splitlines() if line]

    def flat(self):
        return [' '.join(call[2:] if call[:1] == ['-s'] else call) for call in self.calls()]

    def final(self):
        return json.loads(self.state.read_text())

    def assert_refused(self, result, text):
        self.assertEqual(2, result.returncode, result.stdout + result.stderr)
        self.assertIn(text, result.stdout + result.stderr)
        mutating = [c for c in self.flat() if c.startswith(('install', 'uninstall', 'shell am ', 'shell input', 'shell settings put'))]
        self.assertEqual([], mutating, 'a refused run must not touch the phone')

    # Refusals

    def test_syntax_is_posix_sh(self):
        self.assertTrue(RUNNER.exists(), 'runner script missing')
        subprocess.run(['sh', '-n', str(RUNNER)], check=True)
        self.assertTrue(RUNNER.read_text().startswith('#!/bin/sh\n'))
        if shutil.which('shellcheck'):
            subprocess.run(['shellcheck', '--shell=sh', str(RUNNER)], check=True)

    def test_refuses_without_apk_argument(self):
        self.assert_refused(self.run_runner(apk=False), 'APK')

    def test_refuses_missing_apk_file(self):
        self.apk.unlink()
        self.assert_refused(self.run_runner(), 'not a readable file')

    def test_refuses_unknown_option(self):
        self.assert_refused(self.run_runner('--root'), 'unknown option')

    def test_refuses_when_adb_is_missing(self):
        self.assert_refused(self.run_runner(env={'ADB': str(self.tmp / 'absent-adb')}), 'adb')

    def test_refuses_zero_devices(self):
        self.assert_refused(self.run_runner(state={'devices': []}), 'no device')

    def test_refuses_more_than_one_device(self):
        result = self.run_runner(state={'devices': [['R58M12345AB', 'device'], ['emulator-5554', 'device']]})
        self.assert_refused(result, 'more than one device')

    def test_second_unauthorized_device_still_counts(self):
        result = self.run_runner(state={'devices': [['R58M12345AB', 'device'], ['R3CN000000', 'unauthorized']]})
        self.assert_refused(result, 'more than one device')

    def test_refuses_unauthorized_or_offline_device(self):
        for kind in ('unauthorized', 'offline'):
            with self.subTest(kind):
                self.assert_refused(self.run_runner(state={'devices': [['R58M12345AB', kind]]}), kind)

    def test_refuses_non_samsung_without_override(self):
        state = base_state()
        state['props']['ro.product.manufacturer'] = 'Google'
        self.assert_refused(self.run_runner(state=state), 'not a Samsung device')

    def test_any_device_override_is_labelled_not_samsung_evidence(self):
        state = base_state()
        state['props']['ro.product.manufacturer'] = 'Google'
        result = self.run_runner('--any-device', state=state)
        self.assertIn(result.returncode, (0, 1), result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'NOT-RUN\s+preflight-samsung')
        self.assertIn('not Samsung evidence', result.stdout)

    def test_refuses_existing_install_to_protect_saved_identity(self):
        state = base_state()
        state['packages'].append(PACKAGE)
        result = self.run_runner(state=state)
        self.assert_refused(result, 'already installed')
        self.assertIn(PACKAGE, self.final()['packages'])

    def test_replace_existing_uninstalls_first_and_says_what_it_erases(self):
        state = base_state()
        state['packages'].append(PACKAGE)
        result = self.run_runner('--replace-existing', state=state)
        self.assertIn(result.returncode, (0, 1), result.stdout + result.stderr)
        flat = self.flat()
        self.assertLess(flat.index('uninstall ' + PACKAGE), next(i for i, c in enumerate(flat) if c.startswith('install')))
        self.assertIn('erases', result.stdout)

    # A complete scripted run

    def test_scripted_run_reports_every_step_and_restores_the_phone(self):
        result = self.run_runner()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        for step in ('preflight-single-device', 'preflight-samsung', 'device-info', 'install', 'launch-home',
                     'screen-home', 'screen-setup-form', 'screen-privacy-dialog',
                     'rotation-landscape', 'font-scale-1.3', 'screen-invite-field',
                     'screen-invite-refused', 'screen-invite-link', 'standby-bucket', 'no-crash-or-anr', 'uninstall'):
            self.assertRegex(result.stdout, r'(?m)^PASS\s+' + step + r'\b', step + '\n' + result.stdout)
        # The sharing page is reached from a button that a phone which has not
        # joined does not show, and this run never joins.
        for step in ('screen-hosting', 'hosting-start-without-network', 'vpn-foreground-service', 'vpn-notification',
                     'hosting-notification-stop', 'viewing-request-notification'):
            self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+' + step + r'\b')
        self.assertRegex(result.stdout, r'(?m)^PASS\s+screen-home .*Share this screen is not offered')
        self.assertFalse([tap for tap in self.final()['taps'] if tap[2].endswith('host_session_button')])
        self.assertNotRegex(result.stdout, r'(?m)^FAIL\b')
        self.assertIn('NOT-RUN steps are not evidence', result.stdout)
        final = self.final()
        self.assertEqual({'system:font_scale': '1.1', 'system:accelerometer_rotation': '1', 'system:user_rotation': '0'}, final['settings'])
        self.assertNotIn(PACKAGE, final['packages'])
        self.assertEqual(0, final.get('foreign_taps', 0))
        for name in ('device-info.txt', 'results.txt', '01-home.png', '01-home.xml', '08-invite-field.png',
                     '09-invite-refused.png', '10-invite-question.png', '10-invite-question.xml'):
            self.assertTrue((self.out / name).is_file(), name)
        self.assertIn('Join acceptance?', (self.out / '10-invite-question.xml').read_text())
        # The question is answered with Not now. Join is never tapped, on any page.
        taps = final['taps']
        self.assertIn(['invite-question', 'Not now', 'android:id/button2', PACKAGE], taps)
        self.assertFalse([tap for tap in taps if tap[1] == 'Join'], taps)
        self.assertFalse(final.get('vpn'), 'the scripted part of a run must not connect')
        info = (self.out / 'device-info.txt').read_text()
        for expected in ('SM-S911B', 'One UI 7.0', 'Android 15', 'font scale: 1.1', '1080x2340', 'battery'):
            self.assertIn(expected, info)
        self.assertNotIn('R58M12345AB', info + result.stdout, 'full device serial must not be recorded')
        self.assertTrue((self.out / '01-home.png').read_bytes().startswith(b'\x89PNG'))

    def test_landscape_beside_a_side_cutout_is_still_scrolled(self):
        # Sideways on a Galaxy A12s the window starts beside the camera cutout, and the only node at 0,0
        # is an empty navigation bar background. Both physical runs failed here on the swipe, not the app.
        result = self.run_runner(state={'side_cutout': True})
        self.assertRegex(result.stdout, r'(?m)^PASS\s+rotation-landscape\b', result.stdout)
        swipes = [call.split() for call in self.flat() if call.startswith('shell input swipe')]
        self.assertTrue(swipes)
        self.assertFalse([swipe for swipe in swipes if int(swipe[3]) < 43], swipes)

    def test_only_allowlisted_commands_reach_the_phone(self):
        self.run_runner()
        allowed_settings = {'system font_scale', 'system accelerometer_rotation', 'system user_rotation'}
        for call in self.flat():
            self.assertNotRegex(call, r'\b(root|remount|su|reboot|push|sideload|disable-verity|tcpip|backup|restore)\b', call)
            self.assertNotIn('pm clear', call)
            self.assertNotIn('pm grant', call)
            self.assertNotIn('pm disable', call)
            self.assertNotIn('logcat -c', call)
            self.assertNotIn('deviceidle whitelist +', call)
            if call.startswith('shell settings put'):
                self.assertIn(' '.join(call.split()[3:5]), allowed_settings, call)
            if call.startswith('shell input text'):
                self.assertEqual('shell input text not-an-invite-link', call)
            if call.startswith('shell am start'):
                # The launcher start, or the one fixed link that is nobody's invite.
                self.assertIn(call, ('shell am start -W -a android.intent.action.MAIN -c android.intent.category.LAUNCHER -n ' + PACKAGE + '/.MainActivity',
                                     "shell am start -W -a android.intent.action.VIEW -d '" + DUMMY_LINK + "' -p " + PACKAGE), call)
            if call.startswith('uninstall'):
                self.assertEqual('uninstall ' + PACKAGE, call)
        self.assertEqual(1, len([c for c in self.flat() if 'android.intent.action.VIEW' in c]))
        self.assertTrue(all(call[:2] == ['-s', 'R58M12345AB'] for call in self.calls()[2:] if call[0] != 'devices'))

    def test_no_settings_changes_option_skips_rotation_and_font(self):
        result = self.run_runner('--no-settings-changes')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+rotation-landscape')
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+font-scale-1.3')
        self.assertFalse([c for c in self.flat() if c.startswith('shell settings put')])

    def test_keep_installed_leaves_the_package(self):
        result = self.run_runner('--keep-installed')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn(PACKAGE, self.final()['packages'])
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+uninstall')

    # Failures and safety

    def test_password_field_text_is_never_stored(self):
        result = self.run_runner(state={'typed_key': 'tskey-fixture-SECRET'})
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        stored = b''.join(path.read_bytes() for path in self.out.iterdir() if path.is_file())
        self.assertNotIn(b'tskey-fixture-SECRET', stored)
        self.assertNotIn('tskey-fixture-SECRET', result.stdout + result.stderr)
        self.assertIn(b'[redacted]', (self.out / '02-setup-form.xml').read_bytes())

    # Invite links

    def test_the_fixed_link_is_an_invite_by_the_apps_rules_and_nobodys(self):
        self.assertIn("DUMMY_LINK='" + DUMMY_LINK + "'", RUNNER.read_text())
        self.assertRegex(DUMMY_LINK, r'^mnet://invite\?s=https%3A%2F%2F[a-z0-9.-]+\.invalid&n=[a-z0-9-]+&k=mnet_[A-Za-z0-9_-]{16,128}$')
        self.assertIn('not-a-key', DUMMY_LINK)

    def test_text_that_is_not_an_invite_must_not_open_the_question(self):
        result = self.run_runner(state={'accepts_anything': True})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+screen-invite-refused')
        self.assertFalse([tap for tap in self.final()['taps'] if tap[1] == 'Join'])

    def test_a_link_that_cannot_be_opened_fails(self):
        result = self.run_runner(state={'no_invite_filter': True})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+screen-invite-link')

    def test_a_link_that_joins_without_asking_fails_and_no_system_dialog_is_tapped(self):
        for how in ('prompt', 'silently', 'after-asking'):
            with self.subTest(how):
                result = self.run_runner(state={'link_joins': how})
                self.assertEqual(1, result.returncode, result.stdout + result.stderr)
                self.assertRegex(result.stdout, r'(?m)^FAIL\s+screen-invite-link')
                self.assertEqual(0, self.final().get('foreign_taps', 0), 'tapped outside Mnet')

    def test_operator_is_told_the_names_the_app_shows(self):
        result = self.run_runner(vpn_wait='1')
        for words in ('Join with an invite', 'Advanced: set up manually', 'Connect with these details'):
            self.assertIn(words, ' '.join(result.stdout.split()), words)
        self.assertNotIn('Edit connection settings', result.stdout)
        self.assertNotIn('Review & connect', result.stdout)

    def test_crash_and_anr_lines_fail_and_keep_only_this_package(self):
        result = self.run_runner(state={'crash': True, 'anr': True})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+no-crash-or-anr')
        kept = (self.out / 'crash-and-anr-lines.txt').read_text()
        self.assertIn('Process: au.fintex.mnet', kept)
        self.assertIn('am_anr', kept)
        self.assertNotIn('com.example.other', kept)

    def test_native_engine_abort_fails_the_crash_step(self):
        # The Go engine ends the process with a signal, not a Java exception.
        result = self.run_runner(state={'native_crash': True})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+no-crash-or-anr')
        kept = (self.out / 'crash-and-anr-lines.txt').read_text()
        self.assertIn('Fatal signal 6', kept)
        self.assertIn('>>> au.fintex.mnet <<<', kept)
        self.assertNotIn('com.example.other', kept)

    def test_install_failure_stops_before_launch_and_reports_not_run(self):
        result = self.run_runner(state={'install_fails': True})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+install')
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+launch-home')
        self.assertFalse([c for c in self.flat() if c.startswith(('shell am start', 'shell input', 'uninstall'))])

    def test_wrong_package_apk_is_removed_and_fails(self):
        result = self.run_runner(state={'apk_package': 'com.example.notmnet'})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+install')
        self.assertNotIn('com.example.notmnet', self.final()['packages'])

    def test_locked_or_dark_screen_fails_without_tapping(self):
        result = self.run_runner(state={'locked': True})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+launch-home')
        self.assertFalse([c for c in self.flat() if c.startswith('shell input tap')])
        self.assertNotIn(PACKAGE, self.final()['packages'])

    def test_share_offered_before_joining_fails_and_the_sharing_page_is_never_opened(self):
        # An older build offers Share this screen on the first page, where it
        # cannot work, and asks Android for capture consent without a network.
        result = self.run_runner(state={'old_build': True})
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+screen-home .*Share this screen')
        for step in ('screen-hosting', 'hosting-start-without-network'):
            self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+' + step + r'\b')
        final = self.final()
        self.assertFalse([tap for tap in final['taps'] if tap[0] in ('hosting', 'system-capture') or tap[2].endswith('host_session_button')], final['taps'])
        self.assertEqual(0, final.get('foreign_taps', 0), 'tapped outside Mnet')
        self.assertEqual({'system:font_scale': '1.1', 'system:accelerometer_rotation': '1', 'system:user_rotation': '0'}, final['settings'])

    # Operator-attended VPN step

    def test_vpn_step_passes_only_when_the_service_is_foreground(self):
        result = self.run_runner(state={'vpn': True}, vpn_wait='5')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^PASS\s+vpn-foreground-service')
        self.assertRegex(result.stdout, r'(?m)^PASS\s+vpn-notification')
        stored = b''.join(path.read_bytes() for path in self.out.iterdir() if path.is_file())
        self.assertNotIn(b'secret-text', stored, 'notification contents must not be stored')
        self.assertNotIn('secret-text', result.stdout)
        flat = self.flat()
        # The last launch hands the phone to the operator.
        waited = max(i for i, c in enumerate(flat) if c.startswith('shell am start'))
        self.assertTrue([c for c in flat[waited:] if c.startswith('shell dumpsys activity services')])
        self.assertFalse([c for c in flat[waited:] if 'screencap' in c or 'uiautomator' in c or c.startswith('shell input')],
                         'no capture or input once enrollment details may be on screen')

    def test_vpn_step_times_out_as_not_run_not_fail(self):
        result = self.run_runner(vpn_wait='1')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+vpn-foreground-service')
        self.assertGreaterEqual(self.final().get('service_polls', 0), 1)

    def test_another_mnet_foreground_service_is_not_taken_for_the_vpn(self):
        result = self.run_runner(state={'hosting_fgs': True}, vpn_wait='1')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+vpn-foreground-service')

    def test_vpn_notification_hidden_by_denied_permission_is_not_run(self):
        result = self.run_runner(state={'vpn': True, 'notifications': False}, vpn_wait='5')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^PASS\s+vpn-foreground-service')
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+vpn-notification')

    # Operator-attended screen sharing step

    def hosting_run(self, **state):
        merged = {'vpn': True, 'hosting': True}
        merged.update(state)
        return self.run_runner(state=merged, vpn_wait='5', hosting_wait='5')

    def test_hosting_notification_with_a_stop_action_passes(self):
        result = self.hosting_run()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^PASS\s+hosting-notification-stop')
        self.assertIn('Start hosting', result.stdout, 'the operator must be told what to do on the phone')
        stored = b''.join(path.read_bytes() for path in self.out.iterdir() if path.is_file())
        self.assertNotIn(b'secret-text', stored, 'notification contents must not be stored')
        self.assertNotIn('secret-text', result.stdout + result.stderr)
        flat = self.flat()
        # The last launch hands the phone to the operator.
        waited = max(i for i, c in enumerate(flat) if c.startswith('shell am start'))
        self.assertTrue([c for c in flat[waited:] if c.startswith('shell dumpsys activity services')])
        self.assertFalse([c for c in flat[waited:] if 'screencap' in c or 'uiautomator' in c or c.startswith('shell input')],
                         'no capture or input while the operator is using the phone: the system capture prompt is theirs to answer')

    def test_hosting_notification_without_a_stop_action_fails(self):
        # Another app's "Stop sharing" action must not be taken for Mnet's.
        result = self.hosting_run(stop_action=False)
        self.assertEqual(1, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^FAIL\s+hosting-notification-stop')

    def test_hosting_notification_is_not_run_when_actions_cannot_be_read(self):
        result = self.hosting_run(no_action_dump=True)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+hosting-notification-stop .*by hand')

    def test_hosting_notification_is_not_run_when_sharing_never_starts(self):
        result = self.hosting_run(hosting=False)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+hosting-notification-stop')

    def test_hosting_notification_is_not_run_without_a_connection_or_notifications(self):
        result = self.run_runner(state={'hosting': True}, vpn_wait='1', hosting_wait='5')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+hosting-notification-stop')
        self.assertNotIn('Start hosting', result.stdout, 'sharing needs the connection that was not observed')
        result = self.hosting_run(notifications=False)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+hosting-notification-stop .*not allowed')

    def test_hosting_wait_zero_skips_the_step(self):
        result = self.run_runner(state={'vpn': True, 'hosting': True}, vpn_wait='5', hosting_wait='0')
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+hosting-notification-stop .*--hosting-wait 0')
        self.assert_refused(self.run_runner('--hosting-wait', 'soon'), 'whole seconds')

    def test_viewing_request_notification_is_never_claimed_from_one_phone(self):
        for state in ({}, {'vpn': True, 'hosting': True}):
            with self.subTest(state):
                result = self.run_runner(state=state, vpn_wait='5' if state else '0', hosting_wait='5' if state else '0')
                self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+viewing-request-notification .*second device')

    # Standby bucket

    def test_restricted_standby_bucket_warns_without_failing(self):
        for bucket in ('45', '50'):
            with self.subTest(bucket):
                result = self.run_runner(state={'bucket': bucket})
                self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                self.assertRegex(result.stdout, r'(?m)^WARN\s+standby-bucket .*' + bucket)
                self.assertIn('WARN', (self.out / 'results.txt').read_text())
                self.assertNotRegex(result.stdout, r'(?m)^(PASS|FAIL)\s+standby-bucket')

    def test_ordinary_standby_bucket_passes_and_unreadable_is_not_run(self):
        result = self.run_runner(state={'bucket': '40'})
        self.assertRegex(result.stdout, r'(?m)^PASS\s+standby-bucket .*40')
        result = self.run_runner(state={'bucket': 'Error: unknown command'})
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertRegex(result.stdout, r'(?m)^NOT-RUN\s+standby-bucket')

    def test_source_never_claims_a_device_result(self):
        source = RUNNER.read_text()
        for forbidden in ('adb root', 'su -c', 'pm clear', 'logcat -c', 'pm grant', 'reboot'):
            self.assertNotIn(forbidden, source)
        self.assertIn('NOT-RUN steps are not evidence', source)


if __name__ == '__main__':
    unittest.main()
