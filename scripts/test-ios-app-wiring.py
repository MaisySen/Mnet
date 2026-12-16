#!/usr/bin/env python3
"""Source rules for the iPhone app that a compiler does not check."""
from pathlib import Path
import plistlib
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]


def read(name):
    return (ROOT / 'ios' / name).read_text(encoding='utf-8')


class AppWiring(unittest.TestCase):
    def test_every_source_file_is_built(self):
        project = read('project.yml')
        for source in (ROOT / 'ios').glob('*.swift'):
            self.assertIn('- path: ' + source.name, project)

    def test_identity_goes_only_to_the_extension(self):
        mesh = read('Mesh.swift')
        self.assertEqual(1, mesh.count('"identity": identity'))
        self.assertIn('startVPNTunnel(options: ["identity": identity as NSObject])', mesh)
        # What is kept in preferences is only what the pages show.
        for key in re.findall(r'defaults\.set\((\w+)', mesh):
            self.assertIn(key, ['name', 'device', 'true', 'false'])
        for source in (ROOT / 'ios').glob('*.swift'):
            text = source.read_text(encoding='utf-8')
            for leak in ['print(', 'NSLog(', 'os_log', 'Logger(']:
                self.assertNotIn(leak, text, source.name)

    def test_identity_is_not_backed_up(self):
        for name in ['Mesh.swift', 'PacketTunnelProvider.swift']:
            self.assertIn('isExcludedFromBackup = true', read(name))

    def test_links_ask_before_they_join(self):
        mesh, pages = read('Mesh.swift'), read('Pages.swift')
        opened = mesh.split('func open(', 1)[1].split('\n    }\n', 1)[0]
        for effect in ['MobileMultiesAddDevice', 'MobileNewNode', 'turnOn()', ' join(', ' add(']:
            self.assertNotIn(effect, opened)
        self.assertIn('Button("Add") { mesh.add(link, name: name) }', pages)
        self.assertIn('Button("Join") { mesh.join(invite) }', pages)

    def test_only_our_vpn_profile_is_used(self):
        mesh = read('Mesh.swift')
        self.assertIn('TunnelManagerPolicy.selectedIndex(in: ids)', mesh)
        self.assertEqual(1, mesh.count('loadAllFromPreferences'))
        stop = mesh.split('private func stop()', 1)[1].split('\n    }\n', 1)[0]
        self.assertLess(stop.index('isOnDemandEnabled = false'), stop.index('stopVPNTunnel'))

    def test_both_parts_may_use_the_tunnel(self):
        for name in ['Mnet.entitlements', 'MnetTunnel.entitlements']:
            with (ROOT / 'ios' / name).open('rb') as stream:
                self.assertEqual({'com.apple.developer.networking.networkextension': ['packet-tunnel-provider']}, plistlib.load(stream))

    def test_encryption_answer_is_left_to_the_owner(self):
        # A declaration to Apple about export rules. App Store Connect asks the account holder.
        for name in ['Mnet-Info.plist', 'MnetTunnel-Info.plist']:
            with (ROOT / 'ios' / name).open('rb') as stream:
                self.assertNotIn('ITSAppUsesNonExemptEncryption', plistlib.load(stream))


if __name__ == '__main__':
    unittest.main()
