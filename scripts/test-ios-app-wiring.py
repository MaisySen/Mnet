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

    def test_face_id_is_explained(self):
        with (ROOT / 'ios' / 'Mnet-Info.plist').open('rb') as stream:
            reason = plistlib.load(stream).get('NSFaceIDUsageDescription', '')
        self.assertIn('Face ID', reason)

    def test_user_verified_only_from_a_fresh_confirmation(self):
        # The host lets a viewer in without asking anyone because of this word.
        viewer = read('Viewer.swift')
        self.assertEqual(1, viewer.count('userVerified:'))
        self.assertIn('let verified = ticket == nil && UserCheck.shared.isFresh', viewer)
        self.assertIn('userVerified: verified', viewer)
        self.assertNotIn('connect(withControl', viewer)
        check = read('SharingStore.swift')
        self.assertIn('.deviceOwnerAuthentication', check)
        self.assertIn('ContinuousClock', check)  # counts on while the phone sleeps
        self.assertEqual(1, check.count('confirmed = .now'))

    def test_leaving_the_app_does_not_end_viewing(self):
        viewer = read('Viewer.swift')
        self.assertNotIn('dismiss() }\n        }', viewer.split('onChange(of: phase)', 1)[-1][:80])
        self.assertIn('didEnterBackgroundNotification', viewer)
        self.assertIn('beginBackgroundTask', viewer)
        self.assertIn('endBackgroundTask', viewer)
        # Only End says goodbye: one Close of a session, and one of a session
        # that arrived after End.
        self.assertEqual(1, viewer.count('old.close()'))
        self.assertEqual(1, viewer.count('session.close() // it arrived after End'))
        self.assertIn('if phase != .active || model.covered { cover }', viewer)

    def test_pictures_exist_only_in_debug_builds(self):
        # Sample data for the simulator pictures must never reach a release build.
        pictures = read('Pictures.swift').strip().splitlines()
        self.assertEqual('#if DEBUG', pictures[0])
        self.assertEqual('#endif', pictures[-1])
        self.assertEqual(2, sum(1 for line in pictures if line.startswith('#')), 'one #if DEBUG block, no #else')
        words = ['Pictures.', 'PictureScreen', 'ViewerPicture', 'mnet-preview', 'picturing', 'pictureCovered', 'samplePicture']
        for source in (ROOT / 'ios').glob('*.swift'):
            if source.name == 'Pictures.swift':
                continue
            debug = False
            for number, line in enumerate(source.read_text(encoding='utf-8').splitlines(), 1):
                bare = line.strip()
                if bare == '#if DEBUG':
                    debug = True
                elif bare in ('#else', '#endif'):
                    debug = False
                elif any(word in line for word in words):
                    self.assertTrue(debug, f'{source.name}:{number} outside #if DEBUG')
        # The picture step launches the debug build only.
        workflow = (ROOT / '.github/workflows/ios.yml').read_text(encoding='utf-8')
        pictures_step = workflow.split('Pictures of the pages in a simulator', 1)[1].split('- uses:', 1)[0]
        self.assertIn('-configuration Debug', pictures_step)
        self.assertIn('-mnet-preview', pictures_step)
        # A picture is taken once the page says it is on the screen, and a blank one fails.
        self.assertIn('mnet-picture-ready', read('Pictures.swift'))
        self.assertIn('mnet-picture-ready', pictures_step)
        self.assertNotIn('sleep 4', pictures_step)
        self.assertIn('build/check-pictures "build/pages/', pictures_step)
        self.assertIn('.modifier(PictureReady())', read('Pages.swift'))

    def test_input_goes_out_on_one_queue(self):
        # Taps, fingers, buttons and typing go out in order, off the main
        # thread, on the viewer's one input queue (TouchForwarder.swift).
        viewer = read('Viewer.swift')
        self.assertEqual(1, viewer.count('sendInputJSON('))
        send = viewer.split('private func sendInput(', 1)[1].split('\n    }\n', 1)[0]
        self.assertIn('input.send(json, move: move)', send)
        self.assertIn('sendInputJSON(event)', send)
        self.assertIn('DispatchQueue(label: "au.fintex.mnet.input"', read('TouchForwarder.swift'))

    def test_fingers_let_go_before_the_session_goes(self):
        # A finger down on the other phone is let go while there is still a
        # session to tell, whichever way viewing stops.
        viewer = read('Viewer.swift')
        release = viewer.split('case .release:', 1)[1].split('case .close:', 1)[0]
        self.assertLess(release.index('liftFingers()'), release.index('session = nil'))
        close = viewer.split('private func closeAll()', 1)[1].split('\n    }\n', 1)[0]
        self.assertLess(close.index('liftFingers()'), close.index('session = nil'))
        sent = viewer.split('private func send(_ event: ViewerEvent)', 1)[1].split('\n    }\n', 1)[0]
        self.assertLess(sent.index('settleOffer()'), sent.index('perform(effect)'))
        overlay = read('ControlOverlay.swift')
        for leaving in ['func touchesCancelled', 'static func dismantleUIView(_ surface', 'func willMove(toWindow']:
            self.assertIn('letGo()', overlay.split(leaving, 1)[1].split('\n    }\n', 1)[0], leaving)

    def test_sharing_calls_stay_off_the_main_thread(self):
        store = read('SharingStore.swift')
        self.assertEqual(1, store.count('MobileNewSharing('))
        inside = store.split('queue.async {', 1)[1].split('\n            }\n        }', 1)[0]
        self.assertIn('MobileNewSharing(', inside)
        self.assertIn('try work(s)', inside)
        self.assertIn('s.view()', inside)

    def test_encryption_answer_is_left_to_the_owner(self):
        # A declaration to Apple about export rules. App Store Connect asks the account holder.
        for name in ['Mnet-Info.plist', 'MnetTunnel-Info.plist']:
            with (ROOT / 'ios' / name).open('rb') as stream:
                self.assertNotIn('ITSAppUsesNonExemptEncryption', plistlib.load(stream))


if __name__ == '__main__':
    unittest.main()
