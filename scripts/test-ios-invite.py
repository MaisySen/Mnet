#!/usr/bin/env python3
"""Source contract for the iOS invite flow. Swift is compiled and its tests
run separately on macOS CI; nothing here launches an app or joins anything."""
from pathlib import Path
import plistlib
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]
LITERAL = re.compile(r'"((?:[^"\\]|\\.)*)"')


def links(text):
    return {found for found in LITERAL.findall(text) if "://" in found}


class IosInvite(unittest.TestCase):
    def setUp(self):
        self.view = (ROOT / 'ios/ContentView.swift').read_text()
        self.reader = (ROOT / 'ios/Invite.swift').read_text()
        self.table = (ROOT / 'ios-tests/InviteTest.swift').read_text()

    def test_same_cases_as_the_go_reader(self):
        go = links((ROOT / 'internal/invite/invite_test.go').read_text())
        self.assertGreaterEqual(len(go), 40)
        missing = sorted(go - links(self.table))
        self.assertEqual(missing, [], "links the Go reader is tested with and the Swift one is not")
        java = (ROOT / 'android/app/src/main/java/au/fintex/mnet/Invite.java').read_text()
        refusal = re.search(r'REFUSAL = "([^"]+)"', java).group(1)
        self.assertIn('"%s"' % refusal, self.reader)

    def test_reader_has_no_effects(self):
        self.assertIn('import Foundation', self.reader)
        for effect in ['import SwiftUI', 'import UIKit', 'UserDefaults', 'URLSession', 'NetworkExtension',
                       'print(', 'NSLog', 'os_log', 'Logger(']:
            self.assertNotIn(effect, self.reader)

    def test_app_registers_only_the_invite_scheme(self):
        with (ROOT / 'ios/Mnet-Info.plist').open('rb') as stream:
            info = plistlib.load(stream)
        self.assertEqual([entry['CFBundleURLSchemes'] for entry in info['CFBundleURLTypes']], [['mnet']])

    def test_a_link_only_asks(self):
        # Opening or pasting a link may read it and put the question up.
        # Only the person's own Join button may save or connect.
        self.assertIn('.onOpenURL { url in offer(url.absoluteString) }', self.view)
        offer = self.view.split('private func offer(', 1)[1].split('private func join(', 1)[0]
        for effect in ['connect()', 'save()', 'startVPNTunnel', 'saveToPreferences', 'server =', 'network =', 'authKey =']:
            self.assertNotIn(effect, offer)
        self.assertIn('MnetInvite.parse(', offer)
        self.assertEqual(self.view.count('join(pending)'), 1)
        alert = self.view.split('.alert(', 1)[1].split('.onAppear', 1)[0]
        self.assertIn('Button("Join") { join(pending) }', alert)
        self.assertIn('role: .cancel', alert)
        join = self.view.split('private func join(', 1)[1].split('private func save()', 1)[0]
        self.assertLess(join.index('authKey = pending.key'), join.index('connect()'))

    def test_key_is_not_saved_logged_or_shown(self):
        self.assertNotIn('print(', self.view)
        self.assertNotIn('pending.key)', self.view.replace('authKey = pending.key', ''))
        panel = (ROOT / 'ios/MnetConnectionPanel.swift').read_text()
        field = panel.split('Join with an invite', 1)[1].split('Set up this device', 1)[0]
        self.assertIn('SecureField(', field)
        self.assertNotIn('TextField(', field)

    def test_sources_are_compiled_and_tested(self):
        self.assertIn('- path: Invite.swift', (ROOT / 'ios/project.yml').read_text())
        checks = (ROOT / 'scripts/test-ios-source.sh').read_text()
        self.assertIn('"$ROOT/ios/Invite.swift" "$ROOT/ios-tests/InviteTest.swift"', checks)
        self.assertRegex(checks, r'-typecheck[^\n]*\\\n[^\n]*"\$ROOT/ios/Invite\.swift"')
        self.assertIn('test-ios-invite.py', checks)


if __name__ == '__main__':
    unittest.main()
