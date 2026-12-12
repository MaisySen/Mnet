#!/usr/bin/env python3
"""Guard the separated acceptance boundary without launching a device/run."""
from pathlib import Path
import ast
import unittest
import yaml
import tempfile
import subprocess

ROOT = Path(__file__).resolve().parents[1]
RUNNER = ROOT / 'scripts/android-control-acceptance.py'
WORKFLOW = ROOT / '.github/workflows/android-control-acceptance.yml'
JAVA = ROOT / 'android/instrumentation/au/fintex/mnet/fixture/ControlAcceptance.java'

class ControlAcceptanceSafety(unittest.TestCase):
    def test_manual_standard_runner_only(self):
        data = yaml.safe_load(WORKFLOW.read_text())
        triggers = data.get('on', data.get(True))
        self.assertEqual({'workflow_dispatch': None}, triggers)
        job = data['jobs']['attended-control']
        self.assertEqual('ubuntu-latest', job['runs-on'])
        self.assertEqual([34, 36], job['strategy']['matrix']['api'])
        self.assertLessEqual(job['timeout-minutes'], 25)
        self.assertFalse(job['strategy']['fail-fast'])
    def test_no_combined_diagnostics(self):
        for source in [RUNNER.read_text(), JAVA.read_text(), WORKFLOW.read_text()]:
            for forbidden in ['DNSProof', 'hashRoundTrip(', 'verifyDNS', 'android-emulator-validation.py',
                              'android-kernel-observer', 'android-app-correlation', 'adb root',
                              'bindSocket(', 'bindProcessToNetwork', '4MiB']:
                self.assertNotIn(forbidden, source)
    def test_allowlisted_artifacts_only(self):
        data = yaml.safe_load(WORKFLOW.read_text())
        upload = data['jobs']['attended-control']['steps'][-1]
        paths = upload['with']['path'].splitlines()
        self.assertEqual(14, len(paths))
        for path in paths:
            self.assertNotIn('*', path)
            self.assertTrue(path.endswith(('.png', '/summary.json')))
            self.assertIn('/mnet-control-artifacts/', path)
    def test_disposable_guard_and_cleanup(self):
        s = RUNNER.read_text()
        ast.parse(s)
        for required in ["os.environ.get('GITHUB_ACTIONS') != 'true'", "Path('/dev/kvm').exists()",
                         "env.pop('MNET_RELEASE_KEYSTORE', None)", 'shutil.rmtree(root)',
                         "config.chmod(0o600)", '720', "verdict = 'passed' if passed else 'blocked'"]:
            self.assertIn(required, s)
    def test_both_real_orientations_and_no_grant_shortcut(self):
        s = JAVA.read_text()
        for required in ['hostLeg();viewerLeg();', 'startActivitySync', 'Allow viewing', 'Allow control',
                         'actual-accessibility-gesture', 'viewer-bound-input-received',
                         'viewing-after-revoke', 'stale_refused', 'unsupported-viewing-frame',
                         'viewer-large-font', 'injectInputEvent']:
            self.assertIn(required, s)
        self.assertNotIn('.inject(', s)
        self.assertNotIn('setHosting(true)', s)
        self.assertNotIn('getUiAutomation()', s)

    def test_recreation_predicate_rejects_blank_or_stale_activity(self):
        source=ROOT / 'android/instrumentation/au/fintex/mnet/fixture/ControlAcceptanceState.java'
        with tempfile.TemporaryDirectory() as tmp:
            test=Path(tmp)/'StateTest.java'
            test.write_text('''package au.fintex.mnet.fixture;
public class StateTest{
 static void no(boolean value){if(value)throw new AssertionError("false recovery");}
 public static void main(String[] args){Object old=new Object(),now=new Object();
  no(ControlAcceptanceState.fontViewingReady(old,old,1.3f,320,"unavailable",0,true));
  no(ControlAcceptanceState.fontViewingReady(old,now,1.3f,0,"unavailable",0,true));
  no(ControlAcceptanceState.fontViewingReady(old,now,1f,320,"unavailable",0,true));
  no(ControlAcceptanceState.fontViewingReady(old,now,1.3f,320,"allowed",0,true));
  no(ControlAcceptanceState.fontViewingReady(old,now,1.3f,320,"unavailable",1,true));
  no(ControlAcceptanceState.fontViewingReady(old,now,1.3f,320,"unavailable",0,false));
  if(!ControlAcceptanceState.fontViewingReady(old,now,1.3f,320,"unavailable",0,true))throw new AssertionError("ready refused");
  for(String state:new String[]{"no-authorized-peer","tcp-dial-failed","hello-failed"})if(!ControlAcceptanceState.admissionFailed(state))throw new AssertionError(state);
  for(String state:new String[]{"queued","dialing","hello-pending","admitted",""})no(ControlAcceptanceState.admissionFailed(state));
 }
}''')
            subprocess.run(['javac','-d',tmp,str(source),str(test)],check=True,capture_output=True)
            subprocess.run(['java','-cp',tmp,'au.fintex.mnet.fixture.StateTest'],check=True,capture_output=True)
    def test_recreation_and_admission_readiness_wiring(self):
        s=JAVA.read_text()
        for required in ['prerequisite-host-listener-resumed','prerequisite-current-authorized-peer',
                         'admissionPending();button("Allow viewing")','accept-next-unsupported',
                         'registerActivityLifecycleCallbacks','large-font-recreated-viewing-ready',
                         'viewerBounds(current)','viewer.controlStatus()']:
            self.assertIn(required,s)
        self.assertNotIn('SystemClock.sleep(1500);shot("viewer-large-font")',s)
    def test_large_font_check_scrolls_the_control_card_into_view(self):
        # The viewer page scrolls. At 320 by 800 with text at 1.3 the control
        # card starts partly below the fold, so the fixture has to ask for it
        # before it measures what is visible.
        s=JAVA.read_text()
        body=s[s.index('private boolean viewerBounds('):s.index('private boolean fontRecovered(')]
        self.assertIn('requestRectangleOnScreen',body)
        self.assertLess(body.index('requestRectangleOnScreen'),body.index('getGlobalVisibleRect'))
        layout=(ROOT/'android/framework-tests/layout-tests/au/fintex/mnet/LayoutRenderTest.java').read_text()
        self.assertIn('viewerControlCardReachableAtJourneySize',layout)
        self.assertIn('w320dp-h800dp-mdpi',layout)
    def test_admission_diagnostics_are_an_allowlist_and_never_a_verdict(self):
        import importlib.util
        spec=importlib.util.spec_from_file_location('control_runner',RUNNER)
        runner=importlib.util.module_from_spec(spec);spec.loader.exec_module(runner)
        text=('INSTRUMENTATION_RESULT: stage=prerequisite-admission-tcp-dial-failed\n'
              'INSTRUMENTATION_RESULT: diagnostics={"peer_dial_error":"timeout","peer_redial_seconds":17,'
              '"peer_endpoint_before":"public","phone_syn_during_dial":false,"phone_handshake_age":3,'
              '"peer_dial_error_text":"dial tcp 100.64.0.2:5909","key":"secret","peer_endpoint_at_failure":"203.0.113.9:41641",'
              '"phone_peer_count":true,"peer_handshake_age_before":123456}\n')
        self.assertEqual({'peer_dial_error':'timeout','peer_redial_seconds':17,'peer_endpoint_before':'public',
                          'phone_syn_during_dial':False,'phone_handshake_age':3},runner.admission_diagnostics(text))
        self.assertEqual({},runner.admission_diagnostics('INSTRUMENTATION_RESULT: diagnostics={not json}\n'))
        self.assertEqual({},runner.admission_diagnostics('INSTRUMENTATION_RESULT: stage=complete\n'))
        for kind in runner.DIAGNOSTICS.values():
            self.assertTrue(kind in (bool,int) or all(word.isalpha() and word.islower() for word in kind))
        # The description is printed after the verdict is fixed. Nothing reads
        # it back, and the peer and the fixture record it only on a failure.
        source=RUNNER.read_text()
        self.assertLess(source.index("verdict = 'passed' if passed else"),source.index("summary['diagnostics'] = diagnostics"))
        self.assertEqual(2,source.count('diagnostics = admission_diagnostics(text)')+source.count("summary['diagnostics'] = diagnostics"))
        java=JAVA.read_text()
        self.assertIn('if(stage.startsWith("prerequisite-admission-"))result.putString("diagnostics",admissionDiagnostics());',java)
        self.assertEqual(1,java.count('result.putString("acceptance","passed")'))
        peer=(ROOT/'cmd/mnetd/control_acceptance_test.go').read_text()
        body=peer[peer.index('func (p *acceptancePeer) connectViewer()'):peer.index('func (p *acceptancePeer) describeDialFailure(')]
        self.assertIn('context.WithTimeout(context.Background(), 8*time.Second)',body)
        self.assertLess(body.index('p.describeDialFailure(err, before, target)'),body.index('p.setAdmission("tcp-dial-failed")'))
        describe=peer[peer.index('func (p *acceptancePeer) describeDialFailure('):peer.index('func (p *acceptancePeer) hostListener()')]
        self.assertNotIn('setAdmission',describe)
        self.assertNotIn('p.mux',describe)

if __name__ == '__main__':
    unittest.main()
