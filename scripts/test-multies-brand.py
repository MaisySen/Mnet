#!/usr/bin/env python3
"""Source/provenance checks, not visual acceptance or runtime integration."""
from pathlib import Path
import hashlib,json,re,unittest,xml.etree.ElementTree as ET
ROOT=Path(__file__).resolve().parents[1]
class BrandTests(unittest.TestCase):
 def test_copied_brand_assets_remain_exact(self):
  root=ROOT/'brand/multies';provenance=json.loads((root/'provenance.json').read_text())
  for name,digest in provenance['copied_sha256'].items():
   self.assertEqual(hashlib.sha256((root/name).read_bytes()).hexdigest(),digest)
  # Mnet's app and notification icons are its own now (scripts/test-mnet-brand.py
  # pins them to brand/mnet); the Multies artwork is not shipped as Mnet's.
  self.assertNotIn('android_artwork_sha256',provenance)
  for name in ['multies_launcher.png','multies_notification.png']:
   self.assertFalse((ROOT/'android/app/src/main/res/drawable'/name).exists(),name)
 def test_default_multies_palette_not_independent_teal(self):
  tokens=json.loads((ROOT/'brand/multies/tokens.json').read_text())
  self.assertEqual(tokens['color']['light']['accent'],'#0066CC')
  self.assertEqual(tokens['color']['light']['background'],'#F5F5F7')
  native=json.loads((ROOT/'brand/multies/provenance.json').read_text())['native_mapping']
  self.assertEqual(native['background'],'#F2F2F7')
  self.assertEqual(native['card_radius'],18)
  self.assertEqual(native['control_radius'],12)
  for name in ['internal/control/account_page.go','internal/control/dashboard.go']:
   text=(ROOT/name).read_text()
   for color in ['#0066cc','#0058b0','#f5f5f7','#1d1d1f','#5a5a5f','#e8e8ed']:
    self.assertIn(color,text)
   for retired in ['#086963','#f4f7f6','#b66022','#4d6269']:
    self.assertNotIn(retired,text)
 def test_prototype_uses_pinned_brand_and_keeps_simulation_boundary(self):
  css=(ROOT/'prototype/style.css').read_text()
  for token in ['#0066cc','#0058b0','#f5f5f7','#1d1d1f','#5a5a5f','#e8e8ed']:
   self.assertIn(token,css)
  self.assertNotIn('#773ec8',css)
  html=(ROOT/'prototype/index.html').read_text()
  self.assertIn('Sample data only. No sign-in, VPN or remote-control action is real.',html)
  # Multies' own pages keep the Multies mark, exactly.
  app=(ROOT/'prototype/app.mjs').read_text(encoding='utf-8')
  mark=re.search(r"const MULTIES_MARK = '(.*?)';",app).group(1)
  self.assertIn('<polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="currentColor" stroke-width="21" stroke-linecap="round" stroke-linejoin="round"/><circle cx="50" cy="20" r="11" fill="#FF6A1A"/>',mark)
  self.assertEqual(app.count('MULTIES_MARK'),2)
  for page in ['data-key="signin">${multiesTile(','data-key="allow-none">${multiesTile(']:
   self.assertIn(page,app)
  self.assertNotIn('points="20,79 20,39 50,67 80,39 80,79"',html)
  # A code on Multies' own pages keeps the Multies mark in its middle.
  qr=(ROOT/'prototype/qr.mjs').read_text(encoding='utf-8')
  self.assertIn("export function qrSvg(seedText, label, brand = 'multies')",qr)
  self.assertIn('<polyline points="20,79 20,39 50,67 80,39 80,79" fill="none" stroke="#fff" stroke-width="21"',qr)
  self.assertEqual(len(re.findall(r"qrSvg\(d\.code, '[^']*'\)",app)),2)
 def test_android_mark_geometry_preserved(self):
  tree=ET.parse(ROOT/'android/app/src/main/res/drawable/multies_mark.xml')
  ns='{http://schemas.android.com/apk/res/android}'
  group=tree.getroot().find('group');self.assertEqual(group.attrib[ns+'translateY'],'0.75')
  m,spark=group.findall('path')
  self.assertEqual(m.attrib[ns+'pathData'],'M20,79 L20,39 L50,67 L80,39 L80,79')
  self.assertEqual(m.attrib[ns+'strokeWidth'],'21')
  self.assertEqual(m.attrib[ns+'strokeLineCap'],'round')
  self.assertEqual(m.attrib[ns+'strokeLineJoin'],'round')
  self.assertEqual(m.attrib[ns+'strokeColor'],'#1D1D1F')
  self.assertEqual(spark.attrib[ns+'fillColor'],'#FF6A1A')
 def test_orange_confined_to_logo_geometry(self):
  for name in ['internal/control/account_page.go','internal/control/dashboard.go','internal/control/invite_page.go','internal/control/notfound.go','internal/control/oidchttp.go','internal/control/network_sso.go']:
   text=(ROOT/name).read_text()
   without_svg=re.sub(r'<svg\b.*?</svg>','',text,flags=re.S)
   self.assertNotIn('#ff6a1a',without_svg.lower())
 def test_native_tokens_and_mark_not_runtime_auth(self):
  android=(ROOT/'android/app/src/main/java/au/fintex/mnet/AppUi.java').read_text()
  for token in ['Color.rgb(29, 29, 31)','Color.rgb(0, 102, 204)','Color.rgb(242, 242, 247)','g.setCornerRadius(dp(c, 12))']:
   self.assertIn(token,android)
  # The app draws Mnet's own mark (scripts/test-mnet-brand.py); the unused Multies mark helper is gone.
  self.assertNotIn('R.drawable.multies_mark',android)
  swift=(ROOT/'ios/Style.swift').read_text(encoding='utf-8')
  self.assertIn('pair(0x0066CC, 0x0071E3)',swift)
  # The welcome mark is Mnet's own (scripts/test-mnet-brand.py); the Multies
  # mark is no longer drawn as Mnet's logo.
  self.assertNotIn('points="20,79',swift)
  self.assertNotIn('CGPoint(x: 50, y: 67)',swift)
  # Continue with Multies keeps its name on both phones.
  self.assertIn('"Continue with Multies"',(ROOT/'ios/Pages.swift').read_text(encoding='utf-8'))
  self.assertIn('"Continue with Multies"',(ROOT/'android/app/src/main/java/au/fintex/mnet/MainActivity.java').read_text(encoding='utf-8'))
  self.assertNotIn('UserDefaults',swift)
if __name__=='__main__':unittest.main()
