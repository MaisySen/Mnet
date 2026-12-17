#!/usr/bin/env python3
"""Manifest source checks for the invite app link. Not an installed-app or browser test."""
from pathlib import Path
import unittest
import xml.etree.ElementTree as ET
ROOT=Path(__file__).resolve().parents[1]
A='{http://schemas.android.com/apk/res/android}'
# ACCESS_NETWORK_STATE: the VPN service hears when the phone changes network (Wi-Fi to mobile data), so the engine reconnects at once.
# It reads no network names or addresses. Adding a permission here is a decision, not a fix for a failing check.
PERMISSIONS={'android.permission.INTERNET','android.permission.ACCESS_NETWORK_STATE','android.permission.FOREGROUND_SERVICE','android.permission.FOREGROUND_SERVICE_SPECIAL_USE',
    'android.permission.FOREGROUND_SERVICE_MEDIA_PROJECTION','android.permission.POST_NOTIFICATIONS','au.fintex.mnet.permission.PRIVATE_STATUS',
    # Device permissions (December 2026): Android's own fingerprint, face or screen lock check before
    # Always allow is turned on or back on, and before a device that opens without asking is opened.
    # A normal permission: nothing is asked, and nothing is read but "confirmed".
    'android.permission.USE_BIOMETRIC',
    # The screen (December 2026): on, and kept on, while a viewer who came in without asking or came
    # back is viewing, and on for a moment when a question for the person arrives with it dark. Every
    # hold has a time limit. A normal permission: nothing is asked.
    'android.permission.WAKE_LOCK'}
class InviteLink(unittest.TestCase):
    def setUp(self):
        self.manifest=ET.parse(ROOT/'android/app/src/main/AndroidManifest.xml').getroot()
        self.activities={a.get(A+'name'):a for a in self.manifest.find('application').findall('activity')}
        self.main=self.activities['.MainActivity']
    def filters(self,action):
        return [f for f in self.main.findall('intent-filter') if action in {a.get(A+'name') for a in f.findall('action')}]
    def test_home_page_opens_mnet_invite_and_multies_links_from_a_browser(self):
        # Two VIEW filters since Mnet for Multies: the invite link, and the two
        # Multies links (the sign-in answer and the add-a-device QR code).
        views=self.filters('android.intent.action.VIEW')
        self.assertEqual(2,len(views),'exactly two VIEW filters')
        for view in views:
            self.assertEqual({'android.intent.category.DEFAULT','android.intent.category.BROWSABLE'},{c.get(A+'name') for c in view.findall('category')})
            # The https form of an invite is a web page. The app claims no web address.
            self.assertIsNone(view.get(A+'autoVerify'))
        datas=[[d.attrib for d in view.findall('data')] for view in views]
        self.assertIn([{A+'scheme':'mnet',A+'host':'invite'}],datas)
        self.assertIn([{A+'scheme':'mnet',A+'host':'multies',A+'path':'/callback'},{A+'scheme':'mnet',A+'host':'multies',A+'path':'/add'}],datas)
    def test_a_second_invite_reaches_the_open_page_instead_of_stacking_another(self):
        self.assertEqual('singleTop',self.main.get(A+'launchMode'))
        self.assertEqual('true',self.main.get(A+'exported'))
    def test_launcher_entry_is_unchanged(self):
        launch=self.filters('android.intent.action.MAIN')
        self.assertEqual(1,len(launch))
        self.assertEqual({'android.intent.category.LAUNCHER'},{c.get(A+'name') for c in launch[0].findall('category')})
    def test_nothing_else_is_opened_to_other_apps_and_no_permission_is_added(self):
        for name,activity in self.activities.items():
            if name!='.MainActivity':self.assertEqual('false',activity.get(A+'exported'),name)
        for receiver in self.manifest.find('application').findall('receiver'):
            self.assertEqual('false',receiver.get(A+'exported'),receiver.get(A+'name'))
        self.assertEqual(PERMISSIONS,{p.get(A+'name') for p in self.manifest.findall('uses-permission')})
    def test_page_reads_the_link_when_created_and_when_already_open(self):
        source=(ROOT/'android/app/src/main/java/au/fintex/mnet/MainActivity.java').read_text()
        self.assertTrue('protected void onNewIntent(Intent' in source,'a link opened while the page is open is not read')
        self.assertTrue('Invite.parse(' in source,'the page does not read invite links')
        self.assertTrue('MultiesLink.kind(' in source,'the page does not check Multies links before using them')
        self.assertTrue('askAboutAdd(' in source,'an add link is used without asking')
if __name__=='__main__':unittest.main()
