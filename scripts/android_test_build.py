"""The throwaway test build of the Android app.

The emulator fixture and the phone journey both install a build that may talk
plain HTTP to a server on this computer. It is made from a copy of the
committed source, never from the working tree, and nothing in the tree is
changed. It is signed with the repository's debug key and is never shipped.
"""
import os
from pathlib import Path
import subprocess
import xml.etree.ElementTree as ET

ANDROID = '{http://schemas.android.com/apk/res/android}'


def stage_source(repo, staged, run):
    """Copy the committed source of repo into the new directory staged."""
    staged.mkdir()
    archive = subprocess.Popen(['git', 'archive', 'HEAD'], cwd=repo, stdout=subprocess.PIPE)
    run(['tar', '-x', '-C', staged], stdin=archive.stdout)
    archive.stdout.close()
    if archive.wait() != 0:
        raise RuntimeError('source archive failed')


def allow_local_http(manifest):
    """Mark the staged manifest as a test build: plain HTTP allowed, debuggable."""
    tree = ET.parse(manifest)
    app = tree.getroot().find('application')
    app.set(ANDROID + 'usesCleartextTraffic', 'true')
    app.set(ANDROID + 'debuggable', 'true')
    tree.write(manifest, encoding='utf-8', xml_declaration=True)


def build(repo, staged, aar, run, timeout=180):
    """Build the test app in staged and return its output directory.

    aar is the engine library to use. With None, android/build.sh builds one
    with gomobile, which takes minutes.
    """
    stage_source(repo, staged, run)
    allow_local_http(staged / 'android/app/src/main/AndroidManifest.xml')
    env = os.environ.copy()
    # No production manifest or keystore is involved in a test build.
    env.pop('MNET_RELEASE_KEYSTORE', None)
    env.pop('MNET_RELEASE_PASS_FILE', None)
    command = ['sh', staged / 'android/build.sh']
    if aar is not None:
        command.append(Path(aar))
    run(command, cwd=staged, env=env, timeout=timeout)
    return staged / 'android/out'
