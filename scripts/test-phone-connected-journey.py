#!/usr/bin/env python3
"""Unit tests for scripts/phone-connected-journey.py against a stand-in adb.

No phone, emulator, server or real adb is involved. A scripted person answers
what the journey asks for. These tests establish what the journey refuses, the
commands it is willing to send, how each step passes and fails and that no key
reaches the screen or a file; they are not a device result.
"""
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import stat
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('phone_journey', ROOT / 'scripts/phone-connected-journey.py')
journey_module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(journey_module)

PACKAGE = 'au.fintex.mnet'
KEY_ONE, KEY_TWO, KEY_PEER = 'mnet_first-invite-key-0001', 'mnet_second-invite-key-0002', 'mnet_peer-key-0003'

FAKE_ADB = r'''#!/usr/bin/env python3
"""Scripted stand-in for adb. Records every invocation; models one phone."""
import json, os, sys
state_path, log_path = os.environ['FAKE_ADB_STATE'], os.environ['FAKE_ADB_LOG']
state = json.load(open(state_path))
args = sys.argv[1:]
with open(log_path, 'a') as log:
    log.write(json.dumps(args) + '\n')
def save():
    json.dump(state, open(state_path, 'w'))
def out(text=''):
    sys.stdout.write(text + '\n')
PKG = 'au.fintex.mnet'
if args == ['devices']:
    out('List of devices attached')
    for row in state['devices']:
        out(row)
    sys.exit(0)
if args[:1] != ['-s'] or args[1] != state['serial']:
    sys.exit('fake adb: no serial given')
args = args[2:]
if args[0] == 'install':
    if state.get('install_fails'):
        out('Failure [INSTALL_FAILED]'); sys.exit(1)
    state['installed'] = True; state['installs'] = state.get('installs', 0) + 1; save(); out('Success'); sys.exit(0)
if args[0] == 'uninstall':
    if state.get('uninstall_fails'):
        out('Failure [DELETE_FAILED_INTERNAL_ERROR]'); sys.exit(1)
    state['installed'] = False; state['foreground'] = []; state['addresses'] = []; save(); out('Success'); sys.exit(0)
if args[0] == 'reverse':
    state['reverse'] = args[1] != '--remove'; save(); sys.exit(0)
if args[0] != 'shell' or len(args) > 2:
    sys.exit('fake adb: unexpected ' + json.dumps(args))
if len(args) == 2:
    command = args[1]
else:
    # A command on standard input. Unlike an argument, a phone's adbd does not log it.
    command = sys.stdin.read().strip()
    state.setdefault('stdin', []).append(command); save()
if command.startswith('getprop '):
    out(state['props'].get(command.split()[1], ''))
elif command == 'pm list packages':
    out('package:com.android.settings')
    if state['installed']:
        out('package:' + PKG)
elif command.startswith('date '):
    out(state.get('time', '12-12 10:00:00.000'))
elif command == 'am start -W -n ' + PKG + '/.MainActivity':
    state['in_front'] = state['installed'] and not state.get('stays_behind'); save(); out('Status: ok')
elif command.startswith("am start -W -a android.intent.action.VIEW -d '") and command.endswith("' " + PKG):
    state['opened'].append(command.split("'")[1]); save(); out('Status: ok')
elif command == 'dumpsys activity activities':
    out('  ResumedActivity: ActivityRecord{1a2b u0 %s t7}' % (PKG + '/.MainActivity' if state.get('in_front') else 'com.sec.android.app.launcher/.Launcher'))
elif command == 'dumpsys activity services ' + PKG:
    for name in ('MnetVpnService', 'HostSessionService'):
        out('  * ServiceRecord{9f1 u0 %s/.%s}' % (PKG, name))
        out('    isForeground=%s foregroundId=1' % ('true' if name in state['foreground'] else 'false'))
elif command == 'ip -4 -o addr show':
    out('1: lo    inet 127.0.0.1/8 scope host lo')
    for address in state['addresses']:
        out('27: tun0    inet %s/32 scope global tun0' % address)
elif command == 'ifconfig':
    out('lo        Link encap:Local Loopback')
elif command.startswith('ping -c 3 -W 3 '):
    out('3 packets transmitted, %d received, 0%% packet loss' % state.get('ping', 3))
elif command.startswith('toybox nc -w 3 '):
    state['nc'] = True; save()
elif command == 'dumpsys package ' + PKG:
    out('      android.permission.POST_NOTIFICATIONS: granted=%s, flags=[ USER_SET ]' % ('true' if state.get('notifications', True) else 'false'))
elif command == 'dumpsys notification':
    out('    NotificationRecord(0x1 pkg=com.other.app user=UserHandle{0} id=4)')
    out('        [0] "Stop sharing" -> PendingIntent{1}')
    if 'HostSessionService' in state['foreground']:
        out('    NotificationRecord(0x2 pkg=%s user=UserHandle{0} id=2)' % PKG)
        for index, action in enumerate(state.get('actions', ['Stop sharing'])):
            out('        [%d] "%s" -> PendingIntent{2}' % (index, action))
elif command.startswith('logcat -d'):
    if "-T '12-12 10:00:00.000'" not in command:
        sys.exit('fake adb: log not bounded to the run')
    which = 'crash' if '-b crash' in command else 'events' if '-b events' in command else 'main'
    out(state.get('log_' + which, ''))
else:
    sys.exit('fake adb: unexpected ' + json.dumps(args))
'''


class FakeControl:
    def __init__(self):
        self.base = 'http://127.0.0.1:8080'
        self.by_network, self.names, self.leave_count, self.stopped = {}, {}, 0, False
        self.keys = {'home': KEY_ONE, 'office': KEY_TWO}
        self.invites = []

    def network(self, name):
        self.names['net-' + name] = name
        self.by_network.setdefault('net-' + name, [])
        return 'net-' + name

    def invite(self, network_id):
        name = self.names[network_id]
        self.invites.append(name)
        return {'link': '%s/invite#n=%s&k=%s' % (self.base, name, self.keys[name]),
                'qr': ['1' * 21 if row % 2 == 0 else '10' * 10 + '1' for row in range(21)]}

    def nodes(self, network_id):
        return [dict(node) for node in self.by_network[network_id]]

    def leaves(self):
        return self.leave_count

    def stop(self):
        self.stopped = True


class FakePeer:
    ip = '100.64.0.1'

    def __init__(self):
        self.viewing, self.frame, self.connection, self.stopped = None, False, False, False
        self.attempts = {}

    def view(self, address):
        self.viewing = address

    def saw_frame(self):
        return self.frame

    def saw_connection(self):
        return self.connection

    def view_attempts(self):
        return self.attempts

    def stop(self):
        self.stopped = True


class Case(unittest.TestCase):
    """One run of the journey. `person` names what the scripted person does; `phone` overrides the phone's state."""

    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory()
        self.addCleanup(self.scratch.cleanup)
        scratch = Path(self.scratch.name)
        self.adb = scratch / 'adb'
        self.adb.write_text(FAKE_ADB)
        self.adb.chmod(self.adb.stat().st_mode | stat.S_IXUSR)
        self.state_path, self.log_path = scratch / 'state.json', scratch / 'adb.log'
        self.log_path.write_text('')
        self.output = scratch / 'evidence'
        self.output.mkdir()
        self.old = {name: os.environ.get(name) for name in ('FAKE_ADB_STATE', 'FAKE_ADB_LOG', 'ADB')}
        os.environ.update(FAKE_ADB_STATE=str(self.state_path), FAKE_ADB_LOG=str(self.log_path), ADB=str(self.adb))
        self.addCleanup(self.restore)
        self.put({'serial': 'R58M000001', 'devices': ['R58M000001\tdevice'], 'installed': False, 'opened': [],
                  'foreground': [], 'addresses': [],
                  'props': {'ro.product.manufacturer': 'samsung', 'ro.product.model': 'SM-S911B',
                            'ro.build.version.release': '14', 'ro.build.version.sdk': '34',
                            'ro.build.version.oneui': '60101', 'ro.build.display.id': 'UP1A'}})

    def restore(self):
        for name, value in self.old.items():
            if value is None:
                os.environ.pop(name, None)
            else:
                os.environ[name] = value

    def state(self):
        return json.loads(self.state_path.read_text())

    def put(self, changes):
        state = self.state() if self.state_path.exists() else {}
        state.update(changes)
        self.state_path.write_text(json.dumps(state))

    def commands(self):
        return [json.loads(line) for line in self.log_path.read_text().splitlines()]

    def go(self, person=('join', 'share', 'allow', 'leave', 'scan', 'join-second'), phone=None, camera=True, **options):
        if phone:
            self.put(phone)
        self.control, self.peer = FakeControl(), FakePeer()
        self.said, self.now, self.person = [], [0.0], set(person)
        self.shown = []

        def show_qr(rows):
            self.shown.append(rows)
            return 'on the screen'

        def sleep(seconds):
            self.now[0] += seconds
            self.act()

        self.journey = journey_module.Journey(
            journey_module.Phone(self.adb, 'R58M000001'), self.control, self.peer, Path(self.scratch.name) / 'test.apk',
            self.output, step_wait=20, screen_wait=20, camera=camera, show_qr=show_qr, say=self.said.append,
            sleep=sleep, clock=lambda: self.now[0], poll=1, settle=3, **options)
        self.journey.secrets.append(KEY_PEER)
        self.exit = self.journey.run()
        self.journey.write({'model': 'SM-S911B'})
        self.results = {result['step']: (result['status'], result['detail']) for result in self.journey.results}
        return self.results

    def last_ask(self):
        asks = [line for line in self.said if 'ON THE PHONE' in line]
        return asks[-1] if asks else ''

    def connect(self, network, node_id, address):
        self.control.by_network['net-' + network].append(
            {'id': node_id, 'name': 'SM-S911B', 'ipv4': address, 'approved': True, 'online': True})
        if network == 'home':
            self.control.by_network['net-' + network].append(
                {'id': 'peer', 'name': 'userspace-peer', 'ipv4': '100.64.0.1', 'approved': True, 'online': True})
        state = self.state()
        if 'no-vpn' not in self.person:
            state['foreground'].append('MnetVpnService')
        if 'no-address' not in self.person:
            state['addresses'].append(address)
        self.put(state)

    def act(self):
        """The person at the phone, who does what the last request says, once."""
        ask, state = self.last_ask(), self.state()
        if 'interrupt' in self.person and 'Share this screen' in ask:
            self.person.discard('interrupt')
            raise KeyboardInterrupt
        if 'Join home?' in ask and 'join' in self.person and state['opened']:
            self.person.discard('join')
            self.connect('home', 'phone-1', '100.64.0.2')
        elif 'Share this screen' in ask and 'share' in self.person:
            self.person.discard('share')
            state['foreground'].append('HostSessionService')
            self.put(state)
        elif 'may view this phone' in ask and 'allow' in self.person and self.peer.viewing:
            self.person.discard('allow')
            self.peer.frame = True
        elif 'Leave this network' in ask and 'leave' in self.person:
            self.person.discard('leave')
            self.control.by_network['net-home'] = [n for n in self.control.by_network['net-home'] if n['id'] != 'phone-1']
            self.control.leave_count += 2 if 'leave-twice' in self.person else 1
            if 'keeps-address' not in self.person:
                state['addresses'], state['foreground'] = [], []
                self.put(state)
        elif 'QR code' in ask and 'scan' in self.person:
            self.person.discard('scan')
            self.connect('office', 'phone-2', '100.64.0.1')
        elif 'Join office?' in ask and 'join-second' in self.person and len(state['opened']) >= 2:
            self.person.discard('join-second')
            self.connect('office', 'phone-2', '100.64.0.1')

    def everything_said_and_stored(self):
        stored = ''.join(path.read_text() for path in self.output.iterdir())
        return '\n'.join(self.said) + stored


class Refusals(Case):
    def refused(self, *arguments):
        errors = io.StringIO()
        with contextlib.redirect_stderr(errors), contextlib.redirect_stdout(io.StringIO()):
            status = journey_module.main(list(arguments))
        self.assertEqual(status, 2)
        self.assertFalse([c for c in self.commands() if 'install' in c or 'uninstall' in c or 'reverse' in c])
        return errors.getvalue()

    def test_no_device(self):
        self.put({'devices': []})
        self.assertIn('REFUSED: no device attached', self.refused())

    def test_two_devices(self):
        self.put({'devices': ['R58M000001\tdevice', 'emulator-5554\tdevice']})
        self.assertIn('more than one device attached (2)', self.refused())

    def test_unauthorised_device(self):
        self.put({'devices': ['R58M000001\tunauthorized']})
        self.assertIn('the attached device is unauthorized', self.refused())

    def test_not_a_samsung(self):
        state = self.state()
        state['props']['ro.product.manufacturer'] = 'Google'
        self.put(state)
        self.assertIn('this is not a Samsung device (manufacturer: Google). Pass --any-device', self.refused())

    def test_installed_copy_is_not_replaced_unasked(self):
        self.put({'installed': True})
        self.assertIn('already installed', self.refused())
        self.assertTrue(self.state()['installed'])


class Passing(Case):
    def test_every_step_with_a_person_who_does_what_is_asked(self):
        results = self.go()
        self.assertEqual([r['step'] for r in self.journey.results], journey_module.STEPS)
        for step in ('install', 'join', 'tunnel', 'share', 'leave', 'qr-join', 'clean-log', 'cleanup'):
            self.assertEqual(results[step][0], 'PASS', (step, results[step]))
        self.assertEqual(results['second-network'], ('NOT-RUN', 'the QR code already joined the second network'))
        self.assertEqual(self.exit, 0)
        self.assertIn('its notification offers Stop sharing', results['share'][1])
        self.assertEqual(self.peer.viewing, '100.64.0.2')
        # The second invite was only ever drawn: one link went to the phone, the first.
        self.assertEqual(len(self.state()['opened']), 1)
        self.assertEqual(len(self.shown), 1)
        self.assertEqual(self.control.invites, ['home', 'office'])
        state = self.state()
        self.assertFalse(state['installed'])
        self.assertFalse(state['reverse'])
        self.assertTrue(self.control.stopped and self.peer.stopped)

    def test_it_never_taps_types_or_changes_the_phone(self):
        self.go()
        allowed = ('getprop ', 'pm list packages', 'date ', 'am start -W ', 'dumpsys ', 'ip -4 -o addr show', 'ifconfig',
                   'ping -c 3 ', 'toybox nc ', 'logcat -d')
        typed = iter(self.state().get('stdin', []))
        for command in self.commands():
            command = command[2:]
            if command[0] == 'shell':
                text = command[1] if len(command) > 1 else next(typed)
                self.assertTrue(text.startswith(allowed), command)
                for forbidden in ('input ', 'settings put', 'pm clear', 'pm grant', 'screencap', 'uiautomator', 'su ', 'logcat -c'):
                    self.assertNotIn(forbidden, text)
            else:
                self.assertIn(command[0], ('install', 'uninstall', 'reverse'), command)

    def test_no_key_is_said_or_stored(self):
        self.go(phone={'log_main': 'nothing of note'})
        text = self.everything_said_and_stored()
        for key in (KEY_ONE, KEY_TWO, KEY_PEER):
            self.assertNotIn(key, text)
        self.assertEqual(sorted(path.name for path in self.output.iterdir()), ['results.txt', 'summary.json'])
        summary = json.loads((self.output / 'summary.json').read_text())
        self.assertEqual([step['step'] for step in summary['steps']], journey_module.STEPS)
        # The link that went to the phone carried the first key, in the form the invite page builds.
        self.assertEqual(self.state()['opened'],
                         ['mnet://invite?s=http%3A%2F%2F127.0.0.1%3A8080&n=home&k=' + KEY_ONE])

    def test_no_key_is_put_on_adbs_command_line(self):
        # A Galaxy A12s's adbd writes each command line it is given to the phone's log, so an invite link
        # sent as an argument put this run's key in that log and failed clean-log. Both links go over adb here.
        self.go(phone={'log_main': 'nothing of note'}, camera=False)
        self.assertEqual(len(self.state()['opened']), 2)
        arguments = self.log_path.read_text()
        for key in (KEY_ONE, KEY_TWO):
            self.assertNotIn(key, arguments)

    def test_without_the_camera_the_second_invite_is_opened_over_adb(self):
        results = self.go(camera=False)
        self.assertEqual(results['qr-join'], ('NOT-RUN', 'no camera step was asked for (--no-camera)'))
        self.assertEqual(results['second-network'][0], 'PASS')
        self.assertIn('an invite link opened over adb', results['second-network'][1])
        self.assertEqual(len(self.state()['opened']), 2)
        self.assertEqual(self.shown, [])
        self.assertEqual(self.exit, 0)

    def test_an_installed_copy_is_removed_first_when_asked(self):
        self.go(phone={'installed': True}, replace_existing=True)
        moves = [c[2] for c in self.commands() if c[2] in ('install', 'uninstall')]
        self.assertEqual(moves, ['uninstall', 'install', 'uninstall'])

    def test_keep_installed(self):
        results = self.go(keep_installed=True)
        self.assertTrue(self.state()['installed'])
        self.assertIn('--keep-installed given', results['cleanup'][1])

    def test_notifications_not_allowed_is_said_and_does_not_fail(self):
        results = self.go(phone={'notifications': False})
        self.assertEqual(results['share'][0], 'PASS')
        self.assertIn('notifications are not allowed on the phone', results['share'][1])


class Failing(Case):
    def test_install_refused_by_the_phone(self):
        results = self.go(phone={'install_fails': True})
        self.assertEqual(results['install'], ('FAIL', 'adb could not install the test build'))
        for step in ('join', 'tunnel', 'share', 'leave', 'qr-join', 'second-network', 'clean-log'):
            self.assertEqual(results[step][0], 'NOT-RUN', step)
        self.assertEqual(self.exit, 1)
        self.assertEqual(self.state()['opened'], [])

    def test_nobody_taps_join(self):
        results = self.go(person=('scan',))
        self.assertEqual(results['join'], ('FAIL', 'the server did not list the phone as approved and connected within 20 seconds'))
        for step in ('tunnel', 'share', 'leave'):
            self.assertEqual(results[step], ('NOT-RUN', 'the phone did not join the first network'))
        # The phone never joined, so the second network can still be tried.
        self.assertEqual(results['qr-join'][0], 'PASS')
        self.assertEqual(results['cleanup'][0], 'PASS')
        self.assertEqual(self.exit, 1)

    def test_joined_on_the_server_but_no_vpn_on_the_phone(self):
        results = self.go(person=('join', 'no-vpn', 'no-address'))
        self.assertEqual(results['join'][0], 'FAIL')
        self.assertIn("Mnet's VPN service is not running in the foreground", results['join'][1])
        self.assertIn('no interface on the phone has the address the server gave it', results['join'][1])
        self.assertEqual(results['qr-join'], ('NOT-RUN', 'the phone is still on the first network'))
        self.assertEqual(results['second-network'], ('NOT-RUN', 'the phone is still on the first network'))

    def test_pings_unanswered(self):
        results = self.go(phone={'ping': 0})
        self.assertEqual(results['tunnel'], ('FAIL', 'no ping to the test device was answered and it saw no connection from the phone'))
        self.assertEqual(results['share'][0], 'PASS')
        self.assertEqual(self.exit, 1)

    def test_sharing_never_started(self):
        results = self.go(person=('join', 'leave', 'scan'))
        self.assertEqual(results['share'], ('FAIL', 'no screen sharing start was seen within 20 seconds'))
        self.assertIsNone(self.peer.viewing)
        self.assertEqual(results['leave'][0], 'PASS')

    def test_sharing_notification_without_stop(self):
        results = self.go(phone={'actions': ['Open']})
        self.assertEqual(results['share'][0], 'FAIL')
        self.assertIn('none is Stop sharing', results['share'][1])

    def test_another_apps_stop_sharing_does_not_count(self):
        results = self.go(phone={'actions': []})
        self.assertEqual(results['share'][0], 'PASS')
        self.assertIn('does not list notification actions over adb', results['share'][1])

    def test_viewing_never_allowed(self):
        results = self.go(person=('join', 'share', 'leave', 'scan'))
        self.assertEqual(results['share'][0], 'FAIL')
        self.assertIn('decoded no picture of the screen within 20 seconds', results['share'][1])
        self.assertIn('it never reached the phone', results['share'][1])

    def test_a_share_failure_says_how_far_the_test_device_got(self):
        cases = [({'reached': 3, 'admitted': 0}, 'it reached the phone 3 times and was not let in'),
                 ({'reached': 1, 'admitted': 1}, 'it was let in but got no picture')]
        for attempts, said in cases:
            self.setUp()
            original = FakePeer.__init__

            def init(peer, attempts=attempts):
                original(peer)
                peer.attempts = attempts
            FakePeer.__init__ = init
            try:
                results = self.go(person=('join', 'share', 'leave', 'scan'))
            finally:
                FakePeer.__init__ = original
            self.assertIn(said, results['share'][1])

    def test_server_still_lists_the_phone(self):
        results = self.go(person=('join', 'share', 'allow'))
        self.assertEqual(results['leave'], ('FAIL', 'the server still lists the phone after 20 seconds'))
        self.assertEqual(results['qr-join'][0], 'NOT-RUN')

    def test_leave_recorded_twice_or_address_kept(self):
        results = self.go(person=('join', 'share', 'allow', 'leave', 'leave-twice', 'keeps-address'))
        self.assertEqual(results['leave'][0], 'FAIL')
        self.assertIn('the phone still has its tunnel address', results['leave'][1])
        self.assertIn('2 leave records, not 1', results['leave'][1])

    def test_camera_never_joins_then_the_link_is_tried(self):
        results = self.go(person=('join', 'share', 'allow', 'leave', 'join-second'))
        self.assertEqual(results['qr-join'], ('FAIL', 'the server did not list the phone on office within 20 seconds'))
        self.assertEqual(results['second-network'][0], 'PASS')
        self.assertEqual(self.exit, 1)

    def test_crash_of_mnet_fails_and_other_apps_do_not(self):
        other = '12-12 10:00:05.000  900  900 E AndroidRuntime: Process: com.other.app, PID: 900\n'
        results = self.go(phone={'log_crash': other})
        self.assertEqual(results['clean-log'][0], 'PASS')
        self.assertFalse((self.output / 'crash-and-anr-lines.txt').exists())

    def test_crash_and_anr_lines_are_kept_without_keys(self):
        crash = ('12-12 10:00:05.000  4242  4242 E AndroidRuntime: Process: au.fintex.mnet, PID: 4242\n'
                 '12-12 10:00:05.001  4242  4242 E AndroidRuntime: java.lang.IllegalStateException: ' + KEY_ONE + '\n')
        events = '12-12 10:00:09.000  1000  1000 I am_anr  : [0,4242,au.fintex.mnet,1,Input dispatching timed out]\n'
        results = self.go(phone={'log_crash': crash, 'log_events': events})
        self.assertEqual(results['clean-log'][0], 'FAIL')
        self.assertIn('3 crash or not-responding lines for Mnet', results['clean-log'][1])
        self.assertIn('an invite key appears 1 times', results['clean-log'][1])
        kept = (self.output / 'crash-and-anr-lines.txt').read_text()
        self.assertIn('[key removed]', kept)
        self.assertNotIn(KEY_ONE, self.everything_said_and_stored())

    def test_key_in_the_log_is_counted_not_shown(self):
        results = self.go(phone={'log_main': 'D Mnet: joining with ' + KEY_TWO + ' and again ' + KEY_TWO})
        self.assertEqual(results['clean-log'], ('FAIL', "an invite key appears 2 times in the phone's log"))
        self.assertNotIn(KEY_TWO, self.everything_said_and_stored())

    def test_log_is_not_read_when_the_phones_time_is_unknown(self):
        results = self.go(phone={'time': 'Sat Dec 12 10:00:00 AEDT 2026'})
        self.assertEqual(results['clean-log'][0], 'NOT-RUN')
        shell = [c[3] for c in self.commands() if c[2] == 'shell' and len(c) > 3] + self.state().get('stdin', [])
        self.assertFalse([text for text in shell if text.startswith('logcat')])

    def test_interrupted_run_still_cleans_up(self):
        results = self.go(person=('join', 'interrupt'))
        self.assertEqual(results['join'][0], 'PASS')
        for step in ('share', 'leave', 'qr-join', 'second-network', 'clean-log'):
            self.assertEqual(results[step], ('NOT-RUN', 'the run ended before this step'))
        self.assertEqual(results['cleanup'][0], 'PASS')
        self.assertFalse(self.state()['installed'])
        self.assertTrue(self.control.stopped and self.peer.stopped)

    def test_test_build_that_cannot_be_removed(self):
        results = self.go(phone={'uninstall_fails': True})
        self.assertEqual(results['cleanup'][0], 'FAIL')
        self.assertIn('remove Mnet from the phone by hand', results['cleanup'][1])
        self.assertEqual(self.exit, 1)

    def test_mnet_does_not_come_to_the_front(self):
        results = self.go(phone={'stays_behind': True})
        self.assertEqual(results['install'], ('FAIL', 'the test build is installed but Mnet did not come to the front'))
        self.assertEqual(results['join'][0], 'NOT-RUN')
        self.assertFalse(self.state()['installed'])


class Pieces(unittest.TestCase):
    def test_app_link_is_the_invite_pages_form(self):
        link, key = journey_module.app_link('http://127.0.0.1:8080/invite#n=home&k=mnet_abc-DEF_123')
        self.assertEqual(link, 'mnet://invite?s=http%3A%2F%2F127.0.0.1%3A8080&n=home&k=mnet_abc-DEF_123')
        self.assertEqual(key, 'mnet_abc-DEF_123')
        page = (ROOT / 'internal/control/invite_page.go').read_text()
        self.assertIn("'mnet://invite?s='+encodeURIComponent(invite.origin)+'&n='+encodeURIComponent(invite.network)+'&k='+encodeURIComponent(invite.key)", page)
        with self.assertRaises(RuntimeError):
            journey_module.app_link('http://127.0.0.1:8080/somewhere-else')

    def test_a_link_with_shell_characters_is_not_sent(self):
        journey = journey_module.Journey(None, None, None, None, '.')
        for link in ("mnet://invite?s=a&n=b&k=c' ; reboot '", 'mnet://invite?s=a&n=$(id)&k=c', 'https://example.org/'):
            with self.assertRaises(RuntimeError):
                journey.open_link(link)

    def test_qr_pictures_hold_every_module(self):
        rows = ['101', '010', '111']
        svg = journey_module.qr_svg(rows)
        self.assertEqual(svg.count('<rect x='), 6)
        self.assertIn('viewBox="0 0 11 11"', svg)
        self.assertIn('<rect x="4" y="4" width="1" height="1"/>', svg)
        text = journey_module.qr_text(rows)
        lines = text.split('\n')
        self.assertEqual(len(lines), 6)  # 11 module rows, two to a line
        self.assertTrue(all(line.count('▀') == 11 for line in lines))
        # Module row 4 is the top half of the third line: dark, light, dark from column 4.
        cells = lines[2].split('▀')
        self.assertTrue(cells[4].endswith('\033[30;107m'))
        self.assertTrue(cells[5].endswith('\033[97;40m'))

    def test_without_sighup_the_other_stop_signals_still_end_the_run_through_its_cleanup(self):
        # Windows has no SIGHUP. The journey must still start and still end through its cleanup.
        import types
        installed = {}
        stand_in = types.SimpleNamespace(SIGINT=2, SIGTERM=15,
                                         signal=lambda number, handler: installed.__setitem__(number, handler))
        real = journey_module.signal
        journey_module.signal = stand_in
        try:
            journey_module.stop_on_signals()
        finally:
            journey_module.signal = real
        self.assertEqual(sorted(installed), [2, 15])
        for handler in installed.values():
            with self.assertRaises(KeyboardInterrupt):
                handler(2, None)

    @unittest.skipIf(os.name == 'nt', 'on Windows os.kill ends the process instead of sending it a signal')
    def test_a_stop_signal_ends_the_run_through_its_cleanup(self):
        import signal
        before = {number: signal.getsignal(number) for number in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)}
        try:
            # Started in the background, a process has SIGINT ignored, and SIGTERM would skip the cleanup.
            signal.signal(signal.SIGINT, signal.SIG_IGN)
            journey_module.stop_on_signals()
            for number in before:
                with self.assertRaises(KeyboardInterrupt):
                    os.kill(os.getpid(), number)
                    time.sleep(0.5)
        finally:
            for number, handler in before.items():
                signal.signal(number, handler)
        self.assertIn('stop_on_signals()', (ROOT / 'scripts/phone-connected-journey.py').read_text().split('def main(')[1])

    def test_the_peer_waits_for_the_viewing_step_as_long_as_the_run_can_take(self):
        # The viewing step comes after up to two waits for the person and the steps between.
        for step_wait in (60, 300, 900):
            start, timeout = journey_module.peer_waits(step_wait, 180)
            self.assertGreaterEqual(start, 3 * step_wait + 300)
            # The test device stays up through leave and the second network too.
            self.assertGreaterEqual(timeout, start + 180 + 3 * step_wait + 300)
        source = (ROOT / 'scripts/phone-connected-journey.py').read_text()
        self.assertIn("'StartSeconds': start_seconds", source)
        self.assertNotIn("'-test.timeout', '60m'", source)

    def test_the_peer_is_started_view_only_and_only_for_this_script(self):
        source = (ROOT / 'scripts/phone-connected-journey.py').read_text()
        peer = (ROOT / 'cmd/mnetd/native_peer_test.go').read_text()
        self.assertIn("env['MNET_NATIVE_PEER_OPERATOR_RUN'] = '1'", source)
        self.assertIn("'ViewOnly': True", source)
        self.assertIn('env("MNET_NATIVE_PEER_OPERATOR_RUN") == "1"', peer)
        self.assertIn('if !viewOnly && (', peer)
        # The admin password is made here, kept out of the command line and never printed.
        self.assertIn("env['MNET_ADMIN_PASSWORD'] = password", source)
        self.assertNotIn("'-admin-password'", source)
        self.assertNotIn('print(password', source)


if __name__ == '__main__':
    unittest.main()
