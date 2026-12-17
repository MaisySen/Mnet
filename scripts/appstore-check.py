#!/usr/bin/env python3
"""Read-only look at what App Store Connect already holds for Mnet.

Makes GET requests only. This repository's logs are public, so it prints Mnet's
own entries only: nothing about the account's other apps, not even a count, and
never a key, token or Apple's raw reply.
"""
import base64, json, os, re, subprocess, sys, tempfile, time
import urllib.error, urllib.parse, urllib.request

API = 'https://api.appstoreconnect.apple.com'
APP, TUNNEL, TEAM = 'au.fintex.mnet', 'au.fintex.mnet.tunnel', 'B85KQRQZW7'


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise ValueError('unexpected redirect')


def b64(data):
    return base64.urlsafe_b64encode(data).decode().rstrip('=')


def raw_signature(der):
    """DER ECDSA signature to the fixed 64 bytes a JWT needs."""
    pos, out = 2, b''
    for _ in range(2):
        size = der[pos + 1]
        out += der[pos + 2:pos + 2 + size].lstrip(b'\0').rjust(32, b'\0')
        pos += 2 + size
    if len(out) != 64:
        raise ValueError('signature')
    return out


def token(key_path):
    now = int(time.time())
    part = lambda value: b64(json.dumps(value, separators=(',', ':')).encode())
    text = part({'alg': 'ES256', 'kid': os.environ['ASC_KEY_ID'].strip(), 'typ': 'JWT'}) + '.' + part(
        {'iss': os.environ['ASC_ISSUER_ID'].strip(), 'iat': now, 'exp': now + 600, 'aud': 'appstoreconnect-v1'})
    der = subprocess.run(['openssl', 'dgst', '-sha256', '-sign', key_path], input=text.encode(),
                         capture_output=True, check=True, timeout=10).stdout
    return text + '.' + b64(raw_signature(der))


def rows(bearer, path, **query):
    url = API + path + '?' + urllib.parse.urlencode(query)
    opener = urllib.request.build_opener(NoRedirect())
    found = []
    while url:
        if not url.startswith(API + '/v1/'):
            raise ValueError('unexpected address')
        request = urllib.request.Request(url, headers={'Authorization': 'Bearer ' + bearer})
        with opener.open(request, timeout=20) as reply:
            page = json.load(reply)
        found += page['data']
        url = (page.get('links') or {}).get('next')
    return found


def look(label, call):
    try:
        return call()
    except urllib.error.HTTPError as error:
        print(f'{label}: refused by Apple, HTTP {error.code}')
    except Exception as error:  # the type only: the text could carry a reply
        print(f'{label}: failed, {type(error).__name__}')
    return None


def main():
    with tempfile.TemporaryDirectory() as work:
        path = os.path.join(work, 'key.p8')
        with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'wb') as out:
            out.write(base64.b64decode(''.join(os.environ['ASC_KEY_BASE64'].split())))
        bearer = look('key', lambda: token(path))
    if not bearer:
        return 1

    ours = lambda text: bool(re.search('mnet', text or '', re.I))
    apps = look('apps', lambda: rows(bearer, '/v1/apps', **{'fields[apps]': 'bundleId,name', 'limit': 200}))
    if apps is not None:
        mine = [a for a in apps if ours(a['attributes']['bundleId']) or ours(a['attributes']['name'])]
        print(f'apps for Mnet: {len(mine)}')
        for a in mine:
            print('  app', a['attributes']['bundleId'], '|', a['attributes']['name'])
            builds = look('  builds', lambda: rows(bearer, '/v1/builds', **{
                'filter[app]': a['id'], 'fields[builds]': 'version,processingState,usesNonExemptEncryption,expired,minOsVersion,uploadedDate', 'limit': 200}))
            for b in builds or []:
                at = b['attributes']
                # TestFlight's own state: an internal tester sees the build only when READY or IN_BETA_TESTING.
                detail = look('    beta state', lambda: rows(bearer, '/v1/buildBetaDetails', **{'filter[build]': b['id']}))
                state = detail[0]['attributes'].get('internalBuildState', '-') if detail else '-'
                outside = detail[0]['attributes'].get('externalBuildState', '-') if detail else '-'
                notify = detail[0]['attributes'].get('autoNotifyEnabled', '-') if detail else '-'
                print('    build', at['version'], at['processingState'], 'encryption', at.get('usesNonExemptEncryption'), 'expired', at.get('expired'),
                      'min iOS', at.get('minOsVersion'), 'uploaded', (at.get('uploadedDate') or '')[:16], 'internal', state, 'external', outside, 'notify', notify)
            groups = look('  beta groups', lambda: rows(bearer, '/v1/betaGroups', **{
                'filter[app]': a['id'], 'fields[betaGroups]': 'name,isInternalGroup,hasAccessToAllBuilds', 'limit': 50}))
            for g in groups or []:
                at = g['attributes']
                inside = look('      group builds', lambda: rows(bearer, f"/v1/betaGroups/{g['id']}/builds", **{'fields[builds]': 'version', 'limit': 50}))
                testers = look('      group testers', lambda: rows(bearer, f"/v1/betaGroups/{g['id']}/betaTesters", **{'fields[betaTesters]': 'inviteType,state', 'limit': 200}))
                print('    group internal' if at.get('isInternalGroup') else '    group external', 'all builds' if at.get('hasAccessToAllBuilds') else 'chosen builds',
                      '| builds', ','.join(sorted(x['attributes']['version'] for x in inside or [])) or '-', '| testers', len(testers or []),
                      '| tester states', ','.join(sorted(f"{t['attributes'].get('inviteType')}/{t['attributes'].get('state')}" for t in testers or [])) or '-')

    ids = look('bundle ids', lambda: rows(bearer, '/v1/bundleIds', **{'limit': 200}))
    if ids is not None:
        mine = [i for i in ids if ours(i['attributes']['identifier']) or ours(i['attributes']['name'])]
        teams = {i['attributes'].get('seedId') for i in ids}
        print(f'bundle ids for Mnet: {len(mine)}; expected team: {TEAM in teams}')
        for i in mine:
            caps = look('  capabilities', lambda: rows(bearer, f"/v1/bundleIds/{i['id']}/bundleIdCapabilities"))
            kinds = sorted(c['attributes']['capabilityType'] for c in caps or [])
            print('  id', i['attributes']['identifier'], i['attributes']['platform'], ','.join(kinds) or '-')

    ready = apps is not None and any(a['attributes']['bundleId'] == APP for a in apps)
    print('RESULT:', 'app record found' if ready else f'no app record for {APP}')
    return 0


if __name__ == '__main__':
    sys.exit(main())
