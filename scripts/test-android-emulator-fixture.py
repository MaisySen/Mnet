#!/usr/bin/env python3
"""Fixture guard/diagnostic source checks, not an emulator execution."""
import importlib.util
from pathlib import Path
import sys
import unittest
ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('android_fixture', ROOT / 'scripts/android-emulator-validation.py')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
class Guards(unittest.TestCase):
    def test_primary_dns_failure_cannot_pass_but_does_not_hide_other_checks(self):
        source=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        self.assertEqual(source.count('            verifyDNSPreservingFailure();'),2)
        self.assertIn('deferredDNS+=',source)
        self.assertLess(source.index('nonDNSChecksCompleted=true;'),source.index('if(dnsFailures>0)'))
        self.assertLess(source.index('if(dnsFailures>0)'),source.index('result.putString("summary", "PASS'))
        self.assertIn('checkpoint("dns-validation-failed");throw new IOException',source)
    def test_unconnected_diagnostic_never_replaces_failed_proof(self):
        source=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        self.assertLess(source.index('dnsFailures++;'),source.index('DNSProof.verifyUnconnected('))
        self.assertLess(source.index('DNSProof.failureDiagnostics(failure)'),source.index('DNSProof.verifyUnconnected('))
        diagnostic=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/DNSProof.java').read_text().split('private static void verifyDatagramContrast(')[1].split('static void verifySystem(')[0]
        self.assertIn('network.bindSocket(socket)',diagnostic)
        self.assertIn('socket.bind(new InetSocketAddress(InetAddress.getByName(meshSource),0))',diagnostic)
        self.assertIn('if(connected)socket.connect(',diagnostic)
        self.assertIn('verifyDatagramContrast(expected,network,meshSource,false);',(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/DNSProof.java').read_text())
        self.assertLess(source.index('DNSProof.verifyConnectedContrast('),source.index('DNSProof.verifyUnconnected('))
        self.assertIn('response.getPort()!=53',diagnostic)
    def test_test_build_marks_only_a_copy_of_the_manifest(self):
        import tempfile
        import android_test_build
        tracked = ROOT / 'android/app/src/main/AndroidManifest.xml'
        before = tracked.read_text()
        self.assertNotIn('usesCleartextTraffic="true"', before)
        self.assertNotIn('debuggable', before)
        with tempfile.TemporaryDirectory() as scratch:
            copy = Path(scratch) / 'AndroidManifest.xml'
            copy.write_text(before)
            android_test_build.allow_local_http(copy)
            after = copy.read_text()
        self.assertIn('usesCleartextTraffic="true"', after)
        self.assertIn('debuggable="true"', after)
        self.assertEqual(before, tracked.read_text())
    def test_child_failure_does_not_echo_captured_data(self):
        with self.assertRaisesRegex(RuntimeError, '^fixture child command failed$'):
            module.run([sys.executable, '-c', "raise SystemExit('synthetic-private-marker')"])
    def test_subprocess_output_is_captured(self):
        self.assertEqual('fixture-result\n', module.run([sys.executable, '-c', "print('fixture-result')"]))
    def test_gate_requires_disposable_runner(self):
        code = (ROOT / 'scripts/android-emulator-validation.py').read_text()
        self.assertIn("os.environ.get('GITHUB_ACTIONS') != 'true'", code)
        build = (ROOT / 'scripts/android_test_build.py').read_text()
        self.assertIn("android_test_build.build(ROOT, staged, os.environ['MNET_ANDROID_AAR'], run)", code)
        self.assertIn("env.pop('MNET_RELEASE_KEYSTORE', None)", build)
        self.assertIn("['git', 'archive', 'HEAD']", build)
        self.assertIn("shutil.rmtree(root)", code)
    def test_artifact_allowlist_excludes_installable_and_state(self):
        workflow = (ROOT / '.github/workflows/android-emulator.yml').read_text()
        outputs = workflow.split('path: |')[1]
        self.assertNotIn('*', outputs)
        self.assertEqual({'app-socket-correlation.json', 'kernel-observation.json', 'summary.json', 'instrumentation.txt', 'launch.png', 'privacy.png', 'vpn-disclosure.png', 'consent.png', 'consent.mp4'}, {x.strip().split('/')[-1] for x in outputs.splitlines() if x.strip()})
        self.assertIn('runs-on: ubuntu-latest', workflow)
    def test_kernel_observer_exports_only_reconstructed_diagnostics(self):
        source=(ROOT / 'scripts/android-emulator-validation.py').read_text()
        observer=(ROOT / 'scripts/android-kernel-observer.c').read_text()
        self.assertIn("type(row.get(k)) is t",source)
        self.assertIn("observed['kernel'].append(safe_row)",source)
        self.assertNotIn("observed['kernel'].append(row)",source)
        self.assertIn('capture_drops',source)
        self.assertIn('u16(q+8)==0x4d4e',observer)
        self.assertIn('dns_events<128',observer)
        self.assertIn('nflows<32',observer)
        self.assertNotIn('fwrite(',observer)
        self.assertNotIn('setenforce',source)
        self.assertNotIn('tcpdump',source)
    def test_network_observation_does_not_change_vpn_readiness(self):
        source=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        observe=source.split('private void observeNetwork(String point)')[1].split('private void verifyDNSPreservingFailure')[0]
        for forbidden in ('bindSocket(', 'requestNetwork(', 'Thread.sleep(', 'SystemClock.sleep(', 'await('):
            self.assertNotIn(forbidden,observe)
        self.assertIn('Observer must never change original verdict',observe)
        self.assertIn('networkObservations.toString()',observe)
    def test_real_consent_and_no_protection_disable(self):
        source = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        self.assertIn('com.android.vpndialogs', source)
        self.assertIn('if (!consentClicked)', source)
        self.assertIn('root.findAccessibilityNodeInfosByViewId("android:id/button1")', source)
        self.assertNotIn('package_verifier_enable', source)
        self.assertNotIn('verifier_verify_adb_installs', source)
    def test_vpn_disclosure_decline_is_captured_before_enrollment(self):
        source = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        self.assertLess(source.index('vpnDisclosure(false, true);'), source.index('set(R.id.auth_key,'))
        self.assertIn('vpn-disclosure-decline-stays-off', source)
        self.assertIn('vpnDisclosure(true, false);', source)
        self.assertIn('MnetVpnService.currentNode() == null', source)
    def test_boot_diagnostics_are_fixed_categories_only(self):
        source = (ROOT / 'scripts/android-emulator-validation.py').read_text()
        self.assertIn("'missing_shared_library':", source)
        self.assertIn("'emulator_exited': emulator.poll() is not None", source)
        self.assertIn("'pre_boot_free_mib': free_mib", source)
        self.assertIn("'not enough space'", source)
        self.assertIn("'-partition-size', '2048'", source)
    def test_avd_creation_and_boot_share_explicit_home(self):
        source = (ROOT / '.github/workflows/android-emulator.yml').read_text()
        self.assertIn('ANDROID_AVD_HOME=$RUNNER_TEMP/mnet-avd', source)
        self.assertIn('--path "$ANDROID_AVD_HOME/mnet-fixture.avd"', source)
        self.assertIn('test -s "$ANDROID_AVD_HOME/mnet-fixture.ini"', source)
        self.assertIn('-list-avds', source)
    def test_current_target_and_actual_runtime_matrix(self):
        source = (ROOT / 'scripts/android-emulator-validation.py').read_text()
        workflow = (ROOT / '.github/workflows/android-emulator.yml').read_text()
        test = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        self.assertIn('api: [34, 36]', workflow)
        self.assertIn('targetSdkVersion != 36', test)
        self.assertIn('first-layout', test)
        self.assertEqual(2, test.count('            osVpnReady();'))
        self.assertIn('TRANSPORT_VPN', test)
        self.assertLess(source.index('screenshot = subprocess.run'), source.index('safe = [line for line'))
        self.assertIn('summary=PASS self-bound target36 runtimeAPI=', source)
    def test_independent_app_has_no_source_bind(self):
        test = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture/IndependentAppInstrumentation.java').read_text()
        source = (ROOT / 'scripts/android-emulator-validation.py').read_text()
        self.assertNotIn('socket.bind(', test)
        self.assertNotIn('MnetVpnService', test)
        self.assertIn('android:targetPackage="au.fintex.mnet.fixture"', source)
        self.assertIn('<uses-permission android:name="android.permission.INTERNET"/>', source)
        self.assertIn('fixture-peer-ready', source)
        self.assertIn('fixture-peer-done', source)
        self.assertIn("stage = 'independent-app-unbound-tcp'", source)
        self.assertIn("'force-stop', 'au.fintex.mnet'", source)
    def test_own_process_dns_source_is_explicit_without_changing_independent_path(self):
        helper=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/DNSProof.java').read_text()
        primary=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        self.assertIn('verify(expected,null,null)',helper)
        self.assertIn('new DatagramSocket(null)',helper)
        self.assertIn('socket.bind(new InetSocketAddress(local,0))',helper)
        self.assertIn('getActiveNetwork(),MnetVpnService.currentNode().meshIPv4()',primary)
        self.assertIn('assigned mesh source required',helper)
    def test_independent_dns_failure_still_tests_tcp_but_cannot_pass(self):
        fixture=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/IndependentAppInstrumentation.java').read_text()
        self.assertIn('if(dnsFailure!=null){stage="os-udp-tcp-dns";throw dnsFailure;}',fixture)
        self.assertIn('independentTCPPassed=',fixture)
        self.assertIn('independentDNSPassed=',fixture)
        self.assertIn('independentOSDNSPassed=',fixture)
        self.assertIn('DNSProof.verifySystem(peer,null)',fixture)
        self.assertLess(fixture.index('hashRoundTrip();hashRoundTrip();'),fixture.index('if(dnsFailure!=null)'))
        # The timing measurements describe a refusal. They run after the
        # failure is recorded and the lookup itself is still tried once.
        self.assertEqual(1,fixture.count('DNSProof.verify(peer)'))
        self.assertLess(fixture.index('dnsFailure=failure;'),fixture.index('measureSendAllowed();\n'))
        self.assertLess(fixture.index('measureSendAllowed();\n'),fixture.index('if(dnsFailure!=null){stage="os-udp-tcp-dns";throw dnsFailure;}'))
        listen=fixture.split('private void watchNetwork(){')[1].split('private void awaitAllowed(){')[0]
        for forbidden in ('bindSocket(','bindProcessToNetwork','sleep(','await('):
            self.assertNotIn(forbidden,listen)
        # Readiness is Android's own report that this process is not
        # blocked. It is bounded, sends nothing, and comes before the one
        # lookup; it is not a second try after a refusal.
        wait=fixture.split('private void awaitAllowed(){')[1].split('private void measureSendAllowed(){')[0]
        self.assertIn('unblockedMs<0&&SystemClock.elapsedRealtime()<deadline',wait)
        for forbidden in ('DNSProof','Socket','send(','throw '):
            self.assertNotIn(forbidden,wait)
        self.assertEqual(1,fixture.count('awaitAllowed();'))
        self.assertLess(fixture.index('watchNetwork();awaitAllowed();'),fixture.index('DNSProof.verify(peer)'))
    def test_runners_do_not_add_a_permission_the_app_already_declares(self):
        # The app itself declares ACCESS_NETWORK_STATE since it started telling
        # the engine about network changes. A runner that still adds it to the
        # staged manifest would install an app that names it twice.
        manifest=(ROOT / 'android/app/src/main/AndroidManifest.xml').read_text()
        self.assertEqual(manifest.count('"android.permission.ACCESS_NETWORK_STATE"'),1)
        for name in ['android-emulator-validation.py','android-control-acceptance.py']:
            runner=(ROOT / 'scripts' / name).read_text()
            self.assertNotIn("ET.SubElement(tree.getroot(), 'uses-permission'",runner,name)
    def test_independent_network_snapshot_is_passive_and_redacted(self):
        source=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/NetworkSnapshot.java').read_text()
        fixture=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/IndependentAppInstrumentation.java').read_text()
        runner=(ROOT / 'scripts/android-emulator-validation.py').read_text()
        self.assertIn('android.permission.ACCESS_NETWORK_STATE',runner)
        self.assertIn('NetworkSnapshot.capture(getTargetContext())',fixture)
        self.assertIn('candidate.matches(resolver)',source)
        self.assertIn('TRANSPORT_VPN',source)
        self.assertIn('getDnsServers().contains(resolver)',source)
        self.assertNotIn('bindSocket',source)
        self.assertNotIn('bindProcessToNetwork',source)
        self.assertNotIn('requestNetwork',source)
        self.assertNotIn('getHostAddress',source)
        self.assertNotIn('toString()',source)
        self.assertNotIn('getMessage()',source)
        self.assertNotIn('Thread.sleep',source)
        self.assertEqual(fixture.count('DNSProof.verify(peer)'),1)
    def test_screen_proof_requires_real_consent_and_peer_decode(self):
        test = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        peer = (ROOT / 'cmd/mnetd/native_peer_test.go').read_text()
        self.assertIn('screen-projection-consent', test)
        self.assertIn('screen-viewer-consent', test)
        self.assertIn('accessibility-decline-stays-in-app', test)
        self.assertIn('accessibility-reopen-disclosure', test)
        self.assertIn('screen-stop-closed-peer', test)
        self.assertIn('jpeg.Decode(', peer)
        self.assertIn('frames.Load() >= 2', peer)
        self.assertIn('remote-mesh-gesture-click', test)
        self.assertIn('viewer.SendInput', peer)
        self.assertIn('FLAG_DONT_SUPPRESS_ACCESSIBILITY_SERVICES', test)
        self.assertNotIn('enabled_accessibility_services', test)
        self.assertLess(test.index('fixture-record-stop'),test.index('activity.finish()'))
        self.assertLess(test.index('HostingActivity.class).addFlags'),test.index('fixture-record-start'))
        self.assertNotIn('os.WriteFile(filepath.Join(root, "frame', peer)
    def test_actual_control_is_separately_declined_approved_and_revoked(self):
        test=(ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        host=(ROOT / 'android/app/src/main/java/au/fintex/mnet/HostSessionService.java').read_text()
        self.assertIn('clickText(root, "Allow viewing")',test)
        self.assertIn('screen-control-decline',test)
        self.assertIn('screen-control-approval',test)
        self.assertIn('screen-control-revoke',test)
        self.assertIn('!control.allowed()',host)
        self.assertIn('control.end()',host)
        self.assertIn('captureSettledDialog("Allow remote control?"',test)
        self.assertIn('captureSettledDialog("Revoke remote control?"',test)
        self.assertIn('input remained active in host controls',test)
    def test_fixtures_click_labels_the_app_really_has(self):
        # Both fixtures press buttons by their exact text. A label that only
        # resembles the app's (a card title, an older wording) is never found
        # on a device, and the run ends without saying which word was wrong.
        import re
        labels = set()
        for path in (ROOT / 'android/app/src/main/java/au/fintex/mnet').glob('*.java'):
            for line in path.read_text().splitlines():
                if re.search(r'AppUi\.button\(|set(Positive|Negative|Neutral)Button\(|\.setText\(', line):
                    labels |= set(re.findall(r'"((?:[^"\\]|\\.)*)"', line))
        self.assertGreaterEqual(len(labels), 30)
        # Words on Android's own screens (VPN, capture and accessibility prompts).
        system = {'Allow', 'Downloaded apps', 'Entire screen', 'Installed apps', 'Share entire screen',
                  'Share one app', 'Share screen', 'Start', 'Start now', 'Use Mnet', 'Mnet'}
        for name in ['ControlAcceptance.java', 'MeshInstrumentation.java']:
            source = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture' / name).read_text()
            clicked = set(re.findall(r'button\("([^"]+)"\)', source))
            clicked |= set(re.findall(r'clickText\([^;]*?,\s*(?:\w+\s*\?\s*)?"([^"]+)"', source))
            clicked |= set(re.findall(r'clickText\([^;]*?\?\s*"[^"]+"\s*:\s*"([^"]+)"', source))
            clicked.discard('button-')
            self.assertGreaterEqual(len(clicked), 15, name)
            self.assertEqual(sorted(clicked - labels - system), [], name + ' presses text the app does not have')

    def test_sampled_walkthrough_stops_before_return_to_keys(self):
        source = (ROOT / 'scripts/android-emulator-validation.py').read_text()
        self.assertIn("['exec-out', 'screencap', '-p']", source)
        self.assertIn('recorder_stop.set()', source)
        self.assertLess(source.index('recording.join(timeout=15)'), source.index("'files/fixture-record-stopped'"))
        self.assertIn('sampled walkthrough', source)
        workflow = (ROOT / '.github/workflows/android-emulator.yml').read_text()
        self.assertIn('install --no-install-recommends -y ffmpeg', workflow)
    def test_dialog_capture_waits_for_compositor_and_actions(self):
        fixture = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        runner = (ROOT / 'scripts/android-emulator-validation.py').read_text()
        self.assertIn('node.isVisibleToUser() && !bounds.isEmpty()', fixture)
        self.assertIn('Bitmap.createBitmap(current, crop.left, crop.top, crop.width(), crop.height())', fixture)
        self.assertIn('stage.equals("dialog-ready-fixture-consent.png")', fixture)
        self.assertIn('previous.sameAs(sample)', fixture)
        self.assertIn('equalFrames >= 3', fixture)
        self.assertIn('captureSettledDialog("Privacy and support"', fixture)
        self.assertIn('captureSettledDialog("VPN data disclosure"', fixture)
        self.assertIn("'window_animation_scale', 'transition_animation_scale', 'animator_duration_scale'", runner)
        app = (ROOT / 'android/app/src/main/java/au/fintex/mnet/MainActivity.java').read_text()
        self.assertNotIn('animation_scale', app)
    def test_hash_before_and_after_real_reconnect(self):
        source = (ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java').read_text()
        self.assertEqual(2, source.count('            hashRoundTrip();'))
        self.assertIn('MessageDigest.getInstance("SHA-256")', source)
        self.assertIn('worker-exit-before-reconnect', source)
        self.assertLess(source.index('takeScreenshot()'), source.index('set(R.id.auth_key'))
if __name__ == '__main__': unittest.main()
