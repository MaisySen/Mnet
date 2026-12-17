#!/usr/bin/env python3
"""Fill in Mnet's TestFlight test information that is not personal.

Sets, in every beta localization the app already has: the description, the
feedback email and the privacy policy address. Sets the review notes for
Apple's beta review. Sets "What to Test" for the builds named on the command
line. The review contact (name, email, phone) and the sign-in for Apple's
reviewer are the owner's to enter in App Store Connect, and are never touched.

usage: appstore-testinfo.py [BUILD_NUMBER ...]

Like appstore-check.py it prints counts only: no names, IDs, keys or Apple's
raw replies, because this repository's logs are public.
"""
import base64, importlib.util, json, os, sys, tempfile
import urllib.error, urllib.request

here = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location('appstore_check', os.path.join(here, 'appstore-check.py'))
check = importlib.util.module_from_spec(spec)
spec.loader.exec_module(check)

DESCRIPTION = ("Mnet lets members of a Multies workspace reach each other's computers and phones over an "
               "encrypted network, and view or control a screen when its owner allows it.")
FEEDBACK = 'contact@fintex.au'
PRIVACY = 'https://multies.si/mnet/privacy'
REVIEW_NOTES = """Mnet is for teams that use Multies. To test:
1. Open Mnet, tap Continue with Multies, sign in with the account provided, and tap Allow.
2. Allow the VPN configuration when iOS asks. Mnet uses it only to reach devices in the same workspace. Other internet traffic does not go through it.
3. Home lists this iPhone under My devices.

Viewing or controlling a screen needs a second device in the same workspace, and its owner allows each session on that device. Email contact@fintex.au and we will put a test device online during your review. Another person cannot view an iPhone's own screen in this version.

The account belongs to a workspace made only for this review. It holds no customer data."""
WHAT_TO_TEST = """Viewing another device, and coming back after leaving the app.
1. On an Android phone in your workspace, open Mnet, tap Show my screen now, then Start sharing.
2. On this iPhone, open that phone and tap View screen. Someone at the phone taps Allow.
3. Go to another app for a minute, then come back to Mnet. The session carries on without asking again.
Also new: who can see, view or control each device (tap a device, then Who can use this), and the new Mnet icon."""


def send(bearer, method, path, body):
    if not path.startswith('/v1/'):
        raise ValueError('unexpected address')
    request = urllib.request.Request(check.API + path, data=json.dumps(body).encode(), method=method, headers={
        'Authorization': 'Bearer ' + bearer, 'Content-Type': 'application/json'})
    opener = urllib.request.build_opener(check.NoRedirect())
    try:
        with opener.open(request, timeout=20) as reply:
            return reply.status
    except urllib.error.HTTPError as error:
        # Apple's error codes and titles are fixed wording; the detail is not printed.
        try:
            reasons = [f"{e.get('code')}: {e.get('title')}" for e in json.load(error).get('errors', [])]
        except Exception:
            reasons = []
        print(f'  refused by Apple, HTTP {error.code}', '; '.join(reasons))
        return None


def ok(status):
    return status in (200, 201, 204)


def main():
    builds_wanted = [b for b in sys.argv[1:] if b.replace('.', '').isdigit()]
    with tempfile.TemporaryDirectory() as work:
        path = os.path.join(work, 'key.p8')
        with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'wb') as out:
            out.write(base64.b64decode(''.join(os.environ['ASC_KEY_BASE64'].split())))
        bearer = check.token(path)
    apps = check.look('apps', lambda: check.rows(bearer, '/v1/apps', **{'filter[bundleId]': check.APP, 'fields[apps]': 'bundleId'}))
    if not apps:
        print('no app record for Mnet')
        return 1
    app = apps[0]['id']

    locales = check.look('beta localizations', lambda: check.rows(bearer, '/v1/betaAppLocalizations', **{'filter[app]': app})) or []
    done = sum(ok(send(bearer, 'PATCH', f"/v1/betaAppLocalizations/{loc['id']}", {'data': {
        'type': 'betaAppLocalizations', 'id': loc['id'],
        'attributes': {'description': DESCRIPTION, 'feedbackEmail': FEEDBACK, 'privacyPolicyUrl': PRIVACY}}})) for loc in locales)
    print(f'description, feedback email and privacy address: {done} of {len(locales)} localizations')
    languages = sorted({loc['attributes']['locale'] for loc in locales}) or ['en-AU']

    # Apple saves review notes only together with a contact. The contact is the
    # owner's, so it comes from a repository secret ("first|last|email|phone",
    # the phone in international form) and is never written to this public
    # repository or its logs.
    attributes = {'notes': REVIEW_NOTES}
    contact = os.environ.get('MNET_REVIEW_CONTACT', '').split('|')
    if len(contact) == 4 and all(part.strip() for part in contact):
        first, last, email, phone = (part.strip() for part in contact)
        attributes.update({'contactFirstName': first, 'contactLastName': last, 'contactEmail': email, 'contactPhone': phone})
    review = check.look('review details', lambda: check.rows(bearer, '/v1/betaAppReviewDetails', **{'filter[app]': app})) or []
    for detail in review:
        status = send(bearer, 'PATCH', f"/v1/betaAppReviewDetails/{detail['id']}", {'data': {
            'type': 'betaAppReviewDetails', 'id': detail['id'], 'attributes': attributes}})
        print('review notes' + (' and contact' if 'contactPhone' in attributes else '') + ':', 'set' if ok(status) else 'not set')

    for number in builds_wanted:
        found = check.look('builds', lambda: check.rows(bearer, '/v1/builds', **{'filter[app]': app, 'filter[version]': number, 'fields[builds]': 'version'})) or []
        if not found:
            print(f'build {number}: not found')
            continue
        build = found[0]['id']
        have = check.look('build notes', lambda: check.rows(bearer, '/v1/betaBuildLocalizations', **{'filter[build]': build})) or []
        by_locale = {h['attributes']['locale']: h for h in have}
        written = 0
        for language in languages:
            if language in by_locale:
                status = send(bearer, 'PATCH', f"/v1/betaBuildLocalizations/{by_locale[language]['id']}", {'data': {
                    'type': 'betaBuildLocalizations', 'id': by_locale[language]['id'], 'attributes': {'whatsNew': WHAT_TO_TEST}}})
            else:
                status = send(bearer, 'POST', '/v1/betaBuildLocalizations', {'data': {
                    'type': 'betaBuildLocalizations', 'attributes': {'locale': language, 'whatsNew': WHAT_TO_TEST},
                    'relationships': {'build': {'data': {'type': 'builds', 'id': build}}}}})
            written += ok(status)
        print(f'build {number}: What to Test in {written} of {len(languages)} languages')
    return 0


if __name__ == '__main__':
    sys.exit(main())
