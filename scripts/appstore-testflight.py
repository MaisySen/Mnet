#!/usr/bin/env python3
"""Give one uploaded Mnet build to the app's internal TestFlight groups.

Apple does not always add a new build to a group that should get every build,
so a build can sit at "ready" with nobody able to install it. This waits until
Apple has finished processing the build, then adds it to each internal group
that does not hold it yet. External groups are never touched: they need Apple's
review and the owner's choice.

usage: appstore-testflight.py BUILD_NUMBER [--wait MINUTES]

Like appstore-check.py it prints Mnet's own entries only, and never a name, an
ID, a key, a token or Apple's raw reply: this repository's logs are public.
"""
import argparse, base64, importlib.util, json, os, sys, tempfile, time
import urllib.error, urllib.request

here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location('appstore_check', os.path.join(here, 'appstore-check.py'))
check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check)


def post(bearer, path, body):
    if not path.startswith('/v1/'):
        raise ValueError('unexpected address')
    request = urllib.request.Request(check.API + path, data=json.dumps(body).encode(), method='POST', headers={
        'Authorization': 'Bearer ' + bearer, 'Content-Type': 'application/json'})
    opener = urllib.request.build_opener(check.NoRedirect())
    with opener.open(request, timeout=20) as reply:
        return reply.status


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('build')
    parser.add_argument('--wait', type=int, default=0, help='minutes to wait for Apple to finish processing')
    args = parser.parse_args()
    if not args.build.replace('.', '').isdigit():
        print('the build number must be digits and dots')
        return 2
    with tempfile.TemporaryDirectory() as work:
        path = os.path.join(work, 'key.p8')
        with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'wb') as out:
            out.write(base64.b64decode(''.join(os.environ['ASC_KEY_BASE64'].split())))
        key = path
        apps = check.look('apps', lambda: check.rows(check.token(key), '/v1/apps', **{'filter[bundleId]': check.APP, 'fields[apps]': 'bundleId'}))
        if not apps:
            print('no app record for Mnet')
            return 1
        app = apps[0]['id']
        until = time.monotonic() + args.wait * 60
        while True:
            # A token lasts minutes only, so each round makes its own.
            bearer = check.token(key)
            builds = check.look('builds', lambda: check.rows(bearer, '/v1/builds', **{
                'filter[app]': app, 'filter[version]': args.build, 'fields[builds]': 'version,processingState'})) or []
            state = builds[0]['attributes']['processingState'] if builds else 'not uploaded yet'
            if state == 'VALID':
                # TestFlight's own record of the build comes a little after Apple calls it valid.
                beta = check.look('beta state', lambda: check.rows(bearer, '/v1/buildBetaDetails', **{'filter[build]': builds[0]['id']})) or []
                if beta and beta[0]['attributes'].get('internalBuildState') not in (None, 'PROCESSING'):
                    break
                state = 'valid, TestFlight not ready yet'
            if time.monotonic() >= until:
                break
            print(f'build {args.build}: {state}, waiting')
            time.sleep(60)
        if state != 'VALID':
            print(f'build {args.build}: {state}; nothing was given to testers')
            return 1
        build = builds[0]['id']
        groups = check.look('groups', lambda: check.rows(bearer, '/v1/betaGroups', **{
            'filter[app]': app, 'filter[isInternalGroup]': 'true', 'fields[betaGroups]': 'isInternalGroup,hasAccessToAllBuilds'})) or []
        given = 0
        for group in groups:
            if group['attributes'].get('hasAccessToAllBuilds'):
                continue  # Apple gives these every build itself, and refuses a hand-given one
            held = check.look('group builds', lambda: check.rows(bearer, f"/v1/betaGroups/{group['id']}/builds", **{'fields[builds]': 'version', 'limit': 200})) or []
            if any(b['id'] == build for b in held):
                continue
            try:
                status = post(bearer, f"/v1/betaGroups/{group['id']}/relationships/builds", {'data': [{'type': 'builds', 'id': build}]})
            except urllib.error.HTTPError as error:
                # Apple's error codes and titles are fixed wording, safe in a public log; the detail is not printed.
                try:
                    reasons = [f"{e.get('code')}: {e.get('title')}" for e in json.load(error).get('errors', [])]
                except Exception:
                    reasons = []
                print(f'give: refused by Apple, HTTP {error.code}', '; '.join(reasons))
                status = None
            if status in (200, 201, 204):
                given += 1
        # Apple sometimes leaves a new build out of a group that should get every
        # build, and then refuses to add it by hand. A second internal group,
        # filled by hand with the same testers, takes it instead.
        detail = check.look('beta state', lambda: check.rows(bearer, '/v1/buildBetaDetails', **{'filter[build]': build})) or []
        state = detail[0]['attributes'].get('internalBuildState') if detail else None
        manual = []
        if state != 'IN_BETA_TESTING' and all(g['attributes'].get('hasAccessToAllBuilds') for g in groups):
            testers = []
            for g in groups:
                testers += check.look('testers', lambda: check.rows(bearer, f"/v1/betaGroups/{g['id']}/betaTesters", **{'fields[betaTesters]': 'inviteType', 'limit': 200})) or []
            made = check.look('new group', lambda: create_group(bearer, app))
            if made:
                manual = [made]
                ids = sorted({t['id'] for t in testers})
                if ids:
                    check.look('add testers', lambda: post(bearer, f"/v1/betaGroups/{made['id']}/relationships/betaTesters", {'data': [{'type': 'betaTesters', 'id': i} for i in ids]}))
                print(f'made an internal group filled by hand, with {len(ids)} testers')
            for g in manual:
                try:
                    post(bearer, f"/v1/betaGroups/{g['id']}/relationships/builds", {'data': [{'type': 'builds', 'id': build}]})
                    given += 1
                except urllib.error.HTTPError as error:
                    try:
                        reasons = [f"{e.get('code')}: {e.get('title')}" for e in json.load(error).get('errors', [])]
                    except Exception:
                        reasons = []
                    print(f'give by hand: refused by Apple, HTTP {error.code}', '; '.join(reasons))
        # Each tester of the internal groups also gets the build directly, which
        # TestFlight honours even when a group's own list lags.
        people = set()
        for g in groups:
            people |= {t['id'] for t in check.look('testers', lambda: check.rows(bearer, f"/v1/betaGroups/{g['id']}/betaTesters", **{'fields[betaTesters]': 'state', 'limit': 200})) or []}
        direct = 0
        if people:
            try:
                post(bearer, f"/v1/builds/{build}/relationships/individualTesters", {'data': [{'type': 'betaTesters', 'id': i} for i in sorted(people)]})
                direct = len(people)
            except urllib.error.HTTPError as error:
                try:
                    reasons = [f"{e.get('code')}: {e.get('title')}" for e in json.load(error).get('errors', [])]
                except Exception:
                    reasons = []
                print(f'give directly: refused by Apple, HTTP {error.code}', '; '.join(reasons))
        print(f'build {args.build}: VALID, internal state {state}; internal groups {len(groups)}, newly given to {given}, testers given it directly {direct}')
        return 0


def create_group(bearer, app):
    request = urllib.request.Request(check.API + '/v1/betaGroups', method='POST', headers={
        'Authorization': 'Bearer ' + bearer, 'Content-Type': 'application/json'}, data=json.dumps({'data': {
            'type': 'betaGroups',
            'attributes': {'name': 'Mnet builds', 'isInternalGroup': True, 'hasAccessToAllBuilds': False},
            'relationships': {'app': {'data': {'type': 'apps', 'id': app}}}}}).encode())
    opener = urllib.request.build_opener(check.NoRedirect())
    with opener.open(request, timeout=20) as reply:
        return json.load(reply)['data']


if __name__ == '__main__':
    sys.exit(main())
