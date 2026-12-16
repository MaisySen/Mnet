#!/usr/bin/env python3
"""Every word the Android emulator fixtures wait for or tap is still in the app.

The two emulator fixtures (ControlAcceptance and MeshInstrumentation) find the
app's controls and sentences by their words. When a label or sentence changes,
a fixture waits for words the app no longer shows, and the emulator workflow
fails later, one word at a time. This source check runs in the ordinary CI job
and fails at once instead.

- viewerState("X"): X must be part of a sentence ViewerActivity shows under the
  picture (the messages of applyControl).
- button("X"), clickText(..., "X"): X must be a whole label the app has, apart
  from Android's own buttons listed in SYSTEM.
- findAccessibilityNodeInfosByText("X") and captureSettledDialog's title: X
  must be part of some text in the app.
"""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]
APP = ROOT / 'android/app/src/main'
FIXTURES = [ROOT / 'android/instrumentation/au/fintex/mnet/fixture/ControlAcceptance.java',
            ROOT / 'android/instrumentation/au/fintex/mnet/fixture/MeshInstrumentation.java']

# Words on Android's own screens (VPN, screen sharing and Settings), not the app's.
SYSTEM = {'use mnet', 'downloaded apps', 'installed apps', 'share entire screen', 'entire screen',
          'share one app', 'start now', 'start', 'share screen'}

LITERAL = re.compile(r'"((?:[^"\\\n]|\\.)*)"')


def calls(source, name):
    """The argument text of each call to name(...), parentheses balanced."""
    out = []
    for match in re.finditer(r'\b' + re.escape(name) + r'\(', source):
        i, depth, quoted = match.end(), 1, False
        while i < len(source) and depth:
            c = source[i]
            if quoted:
                if c == '\\':
                    i += 1
                elif c == '"':
                    quoted = False
            elif c == '"':
                quoted = True
            elif c == '(':
                depth += 1
            elif c == ')':
                depth -= 1
            i += 1
        out.append(source[match.end():i - 1])
    return out


def top_level_args(args):
    parts, depth, quoted, start, i = [], 0, False, 0, 0
    while i < len(args):
        c = args[i]
        if quoted:
            if c == '\\':
                i += 1
            elif c == '"':
                quoted = False
        elif c == '"':
            quoted = True
        elif c in '([':
            depth += 1
        elif c in ')]':
            depth -= 1
        elif c == ',' and depth == 0:
            parts.append(args[start:i])
            start = i + 1
        i += 1
    parts.append(args[start:])
    return parts


def literals(text):
    return [bytes(s, 'utf-8').decode('unicode_escape') for s in LITERAL.findall(text)]


def wanted(source):
    """(kind, text) for every word a fixture waits for or taps."""
    found = []
    for args in calls(source, 'viewerState'):
        found += [('sentence', s) for s in literals(args)]
    for args in calls(source, 'button'):
        found += [('label', s) for s in literals(args)]
    for args in calls(source, 'clickText'):
        parts = top_level_args(args)
        for part in parts[1:]:
            found += [('label', s) for s in literals(part)]
    for args in calls(source, 'findAccessibilityNodeInfosByText'):
        found += [('text', s) for s in literals(args)]
    for args in calls(source, 'captureSettledDialog'):
        parts = top_level_args(args)
        if parts:
            found += [('text', s) for s in literals(parts[0])]
        for part in parts[2:]:
            found += [('label', s) for s in literals(part)]
    return found


def missing(found, app_texts, viewer_sentences):
    lowered = {t.lower() for t in app_texts}
    out = []
    for kind, text in found:
        if kind == 'sentence':
            ok = any(text in s for s in viewer_sentences)
        elif kind == 'label':
            ok = text.lower() in SYSTEM or text.lower() in lowered
        else:
            ok = any(text in t for t in app_texts)
        if not ok:
            out.append(f'{kind} "{text}"')
    return out


def app_texts():
    texts = []
    for path in sorted((APP / 'java').rglob('*.java')):
        texts += literals(path.read_text(encoding='utf-8'))
    strings = (APP / 'res/values/strings.xml').read_text(encoding='utf-8')
    texts += re.findall(r'<string[^>]*>([^<]*)</string>', strings)
    return texts


def viewer_sentences():
    source = (APP / 'java/au/fintex/mnet/ViewerActivity.java').read_text(encoding='utf-8')
    body = source[source.index('private void applyControl(String state,String reason)'):]
    body = body[:body.index('controlStatus.setText(message);')]
    sentences = []
    for statement in re.findall(r'message\s*=\s*([^;]+);', body):
        sentences += literals(statement)
    return sentences


class FixtureTextTests(unittest.TestCase):
    FIXTURE = '''
      viewerState("Ask the host");button("Allow control");
      clickText(getUiAutomation(x).getRootInActiveWindow(), "Agree");
      clickText(root, agree ? "Continue" : "Not now");clickText(root(),text);
      root.findAccessibilityNodeInfosByText("One last step");
      captureSettledDialog("wants to control your screen","fixture-consent.png","Allow control","View only");
      clickText(root, "Share screen");
    '''
    APP = ['Allow control', 'View only', 'Agree', 'Continue', 'Not now', 'One last step', ' wants to control your screen']
    VIEWER = ['View only. Ask the host before controlling this device.']

    def test_everything_present(self):
        self.assertEqual([], missing(wanted(self.FIXTURE), self.APP, self.VIEWER))

    def test_every_kind_is_found(self):
        kinds = {kind for kind, _ in wanted(self.FIXTURE)}
        self.assertEqual({'sentence', 'label', 'text'}, kinds)
        self.assertIn(('label', 'Not now'), wanted(self.FIXTURE))
        self.assertNotIn(('label', 'fixture-consent.png'), wanted(self.FIXTURE))

    def test_reworded_sentence_and_label_fail(self):
        lost = missing(wanted(self.FIXTURE), [t for t in self.APP if t != 'Not now'],
                       ['View only. Control is not available right now.'])
        self.assertEqual(['sentence "Ask the host"', 'label "Not now"'], lost)

    def test_a_label_is_matched_whole(self):
        self.assertEqual(['label "Allow"'], missing([('label', 'Allow')], ['Allow control'], []))


if __name__ == '__main__':
    result = unittest.TextTestRunner().run(unittest.defaultTestLoader.loadTestsFromTestCase(FixtureTextTests))
    if not result.wasSuccessful():
        raise SystemExit(1)
    texts, sentences = app_texts(), viewer_sentences()
    if not sentences:
        raise SystemExit('ViewerActivity.applyControl sentences not found')
    problems = []
    for fixture in FIXTURES:
        for problem in missing(wanted(fixture.read_text(encoding='utf-8')), texts, sentences):
            problems.append(f'{fixture.name}: {problem}')
    if problems:
        raise SystemExit('emulator fixtures wait for words the app no longer has:\n' + '\n'.join(problems))
    print('PASS every word the Android emulator fixtures wait for or tap is in the app or on an Android screen; source only')
