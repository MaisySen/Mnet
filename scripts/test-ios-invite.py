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
        self.mesh = (ROOT / 'ios/Mesh.swift').read_text(encoding='utf-8')
        self.pages = (ROOT / 'ios/Pages.swift').read_text(encoding='utf-8')
        self.reader = (ROOT / 'ios/Invite.swift').read_text(encoding='utf-8')
        self.table = (ROOT / 'ios-tests/InviteTest.swift').read_text(encoding='utf-8')

    def test_same_cases_as_the_go_reader(self):
        go = links((ROOT / 'internal/invite/invite_test.go').read_text(encoding='utf-8'))
        self.assertGreaterEqual(len(go), 40)
        missing = sorted(go - links(self.table))
        self.assertEqual(missing, [], "links the Go reader is tested with and the Swift one is not")
        java = (ROOT / 'android/app/src/main/java/au/fintex/mnet/Invite.java').read_text(encoding='utf-8')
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
        # Only the person's own Join button may join.
        self.assertIn('.onOpenURL { mesh.open($0.absoluteString) }', (ROOT / 'ios/MnetApp.swift').read_text(encoding='utf-8'))
        opened = self.mesh.split('func open(', 1)[1].split('func join(', 1)[0]
        self.assertIn('pendingInvite = invite', opened)
        self.assertNotIn('prepare(', opened)
        self.assertEqual(self.pages.count('mesh.join('), 1)
        self.assertIn('Button("Join") { mesh.join(invite) }', self.pages)

    def test_key_is_not_saved_logged_or_shown(self):
        # Its one use is the join itself.
        self.assertEqual(self.mesh.count('invite.key'), 1)
        self.assertIn('authKey: invite.key, error: failure)', self.mesh)
        self.assertNotIn('.key)"', self.pages)
        self.assertNotIn('invite.key', self.pages)
        field = self.pages.split('Join with an invite link', 1)[1].split('Paste the link an admin', 1)[0]
        self.assertIn('SecureField(', field)
        self.assertNotIn('TextField(', field)

    def test_sources_are_compiled_and_tested(self):
        self.assertIn('- path: Invite.swift', (ROOT / 'ios/project.yml').read_text(encoding='utf-8'))
        checks = (ROOT / 'scripts/test-ios-source.sh').read_text(encoding='utf-8')
        self.assertIn('"$ROOT/ios/Invite.swift" "$ROOT/ios-tests/InviteTest.swift"', checks)
        self.assertIn('"$ROOT/ios/Invite.swift" "$ROOT/ios/TunnelManagerPolicy.swift"', checks)
        self.assertIn('test-ios-invite.py', checks)


if __name__ == '__main__':
    unittest.main()
