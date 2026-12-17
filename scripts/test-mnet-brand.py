#!/usr/bin/env python3
"""Mnet's own identity (the Portal kit in brand/mnet) where the product shows it.

Source and file checks only, with no image library: the kit files are byte
exact, every platform copy keeps the kit's geometry and colours, the icons
have the sizes and channels their stores and systems ask for, and Multies
keeps its own mark wherever Multies is meant. Not visual or device acceptance.
"""
import base64
import hashlib
import json
import math
import re
import struct
import unittest
import xml.etree.ElementTree as ET
import zlib
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
KIT = ROOT / 'brand/mnet'
RES = ROOT / 'android/app/src/main/res'
JAVA = ROOT / 'android/app/src/main/java/au/fintex/mnet'
ASSETS = ROOT / 'ios/Assets.xcassets'
SVG_NS = '{http://www.w3.org/2000/svg}'
A = '{http://schemas.android.com/apk/res/android}'
PALETTE = {'#1D1D1F', '#FFFFFF', '#FF6A1A'}
MULTIES_POLYLINE = 'points="20,79 20,39 50,67 80,39 80,79"'


def sha(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def provenance():
    return json.loads((KIT / 'provenance.json').read_text(encoding='utf-8'))


# ---- A small PNG reader: header, and decoded rows for 8-bit pictures --------

def png_header(path):
    data = Path(path).read_bytes()
    assert data[:8] == b'\x89PNG\r\n\x1a\n', f'{path} is not a PNG'
    width, height, depth, colour, _, _, interlace = struct.unpack('>IIBBBBB', data[16:29])
    return {'width': width, 'height': height, 'depth': depth, 'colour': colour, 'interlace': interlace}


def png_rows(path):
    """Yield (channels, row bytes) for a non-interlaced 8-bit gray, RGB or RGBA PNG."""
    data = Path(path).read_bytes()
    head = png_header(path)
    channels = {0: 1, 2: 3, 4: 2, 6: 4}[head['colour']]
    assert head['depth'] == 8 and head['interlace'] == 0, f'{path}: only 8-bit non-interlaced is read'
    idat, pos = b'', 8
    while pos < len(data):
        length, kind = struct.unpack('>I4s', data[pos:pos + 8])
        if kind == b'IDAT':
            idat += data[pos + 8:pos + 8 + length]
        pos += 12 + length
    raw = zlib.decompress(idat)
    stride = head['width'] * channels
    prev = bytearray(stride)
    for y in range(head['height']):
        start = y * (stride + 1)
        kind, line = raw[start], bytearray(raw[start + 1:start + 1 + stride])
        if kind == 1:
            for i in range(channels, stride):
                line[i] = (line[i] + line[i - channels]) & 255
        elif kind == 2:
            for i in range(stride):
                line[i] = (line[i] + prev[i]) & 255
        elif kind == 3:
            for i in range(stride):
                left = line[i - channels] if i >= channels else 0
                line[i] = (line[i] + ((left + prev[i]) >> 1)) & 255
        elif kind == 4:
            for i in range(stride):
                a = line[i - channels] if i >= channels else 0
                b, c = prev[i], prev[i - channels] if i >= channels else 0
                p = a + b - c
                pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
                line[i] = (line[i] + (a if pa <= pb and pa <= pc else b if pb <= pc else c)) & 255
        yield channels, bytes(line)
        prev = line


# ---- Kit geometry -----------------------------------------------------------

def svg_drawing(path):
    """(scale, background fill, [path attributes]) of a kit mark or icon file."""
    root = ET.parse(path).getroot()
    scale, background, paths = 1.0, None, []
    for node in root.iter():
        tag = node.tag.replace(SVG_NS, '')
        if tag == 'g':
            m = re.fullmatch(r'translate\(50 50\) scale\(([\d.]+)\) translate\(-50 -50\)', node.get('transform', ''))
            assert m, f'{path}: unexpected transform'
            scale = float(m.group(1))
        elif tag == 'rect':
            background = node.get('fill')
        elif tag == 'path':
            paths.append(node.attrib)
    return scale, background, paths


def sample(d, step=0.25):
    """Points along an absolute M/H/V/L/Q path, every `step` units or closer."""
    tokens = re.findall(r'[MHVLQ]|-?\d+(?:\.\d+)?', d)
    pts, i, x, y, cmd = [], 0, 0.0, 0.0, None
    while i < len(tokens):
        if tokens[i] in 'MHVLQ':
            cmd = tokens[i]
            i += 1
        def num():
            nonlocal i
            i += 1
            return float(tokens[i - 1])
        if cmd == 'M':
            x, y = num(), num()
            pts.append((x, y))
            cmd = 'L'
            continue
        if cmd in 'HVL':
            nx = num() if cmd in 'HL' else x
            ny = num() if cmd in 'VL' else y
            n = max(1, math.ceil(math.hypot(nx - x, ny - y) / step))
            pts += [(x + (nx - x) * k / n, y + (ny - y) * k / n) for k in range(1, n + 1)]
            x, y = nx, ny
        elif cmd == 'Q':
            cx, cy, nx, ny = num(), num(), num(), num()
            n = 200
            for k in range(1, n + 1):
                t = k / n
                pts.append(((1 - t) ** 2 * x + 2 * (1 - t) * t * cx + t * t * nx,
                            (1 - t) ** 2 * y + 2 * (1 - t) * t * cy + t * t * ny))
            x, y = nx, ny
        else:
            raise AssertionError(f'path command {cmd!r} is not checked here')
    return pts


def reach(paths, scale):
    """The farthest any stroke reaches from the centre, in viewport units."""
    far = 0.0
    for p in paths:
        half = float(p['stroke-width']) / 2
        for x, y in sample(p['d']):
            far = max(far, math.hypot(x - 50, y - 50) + half)
    return far * scale


def vector_paths(path):
    root = ET.parse(path).getroot()
    out, scale, background = [], 1.0, None
    for node in root.iter():
        if node.tag == 'group':
            assert node.get(A + 'pivotX') == '50' and node.get(A + 'pivotY') == '50'
            assert node.get(A + 'scaleX') == node.get(A + 'scaleY')
            scale = float(node.get(A + 'scaleX'))
        elif node.tag == 'path' and node.get(A + 'strokeColor') is None:
            background = node.get(A + 'fillColor')
            assert node.get(A + 'pathData') == 'M0,0 H100 V100 H0 Z'
        elif node.tag == 'path':
            assert node.get(A + 'fillColor') == '#00000000'
            out.append({'d': node.get(A + 'pathData'), 'stroke': node.get(A + 'strokeColor'),
                        'stroke-width': node.get(A + 'strokeWidth'), 'stroke-linecap': node.get(A + 'strokeLineCap'),
                        'stroke-linejoin': node.get(A + 'strokeLineJoin')})
    return root, scale, background, out


KEYS = ('d', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin')


class KitTests(unittest.TestCase):
    def test_kit_files_are_byte_exact(self):
        record = provenance()
        copied = record['copied_sha256']
        present = sorted(p.name for p in KIT.glob('Mnet-Portal-*'))
        self.assertEqual(present, sorted(copied))
        self.assertEqual(len(present), 22)
        for name, digest in copied.items():
            self.assertEqual(sha(KIT / name), digest, name)
        self.assertRegex(record['source']['archive_sha256'], r'^[0-9a-f]{64}$')
        self.assertEqual(record['palette'], {'charcoal': '#1D1D1F', 'white': '#FFFFFF', 'spark': '#FF6A1A'})

    def test_svgs_hold_only_drawing(self):
        tags = {'svg', 'g', 'path', 'rect', 'circle', 'polyline', 'text'}
        attrs = {'xmlns', 'viewBox', 'width', 'height', 'd', 'fill', 'stroke', 'stroke-width', 'stroke-linecap',
                 'stroke-linejoin', 'transform', 'x', 'y', 'rx', 'cx', 'cy', 'r', 'points', 'font-family',
                 'font-size', 'font-weight', 'text-anchor'}
        files = list(KIT.glob('*.svg')) + list(ASSETS.glob('**/*.svg'))
        self.assertGreaterEqual(len(files), 12)
        for path in files:
            text = path.read_text(encoding='utf-8')
            for banned in ['<!', '<?', 'href', 'url(', 'javascript:', '<style', '<script', '<image', '<use', '<foreignObject']:
                self.assertNotIn(banned, text, f'{path.name}: {banned}')
            for node in ET.fromstring(text).iter():
                self.assertIn(node.tag.replace(SVG_NS, ''), tags, path.name)
                for key in node.attrib:
                    self.assertIn(key, attrs, f'{path.name}: {key}')
                    self.assertFalse(key.lower().startswith('on'), path.name)

    def test_marks_use_only_the_palette(self):
        for name in ['Mark', 'Mark-Dark', 'Mark-Mono', 'Tile', 'AppIcon', 'Adaptive-Foreground',
                     'Adaptive-Background', 'Logo-Light', 'Logo-Dark']:
            text = (KIT / f'Mnet-Portal-{name}.svg').read_text(encoding='utf-8')
            colours = set(re.findall(r'(?:fill|stroke)="(#[0-9A-Fa-f]{6})"', text))
            self.assertTrue(colours and colours <= PALETTE, f'{name}: {colours}')

    def test_derived_pictures_are_the_committed_ones(self):
        derived = provenance()['derived']
        self.assertEqual(len(derived), 9)
        for name, entry in derived.items():
            self.assertEqual(sha(ROOT / name), entry['sha256'], name)


class AndroidTests(unittest.TestCase):
    VECTORS = {
        'drawable/mnet_mark.xml': 'Mark.svg',
        'drawable-night/mnet_mark.xml': 'Mark-Dark.svg',
        'drawable/mnet_notification.xml': 'Mark-Mono.svg',
        'drawable/ic_launcher_foreground.xml': 'Adaptive-Foreground.svg',
        'drawable/ic_launcher_background.xml': 'Adaptive-Background.svg',
    }

    def test_vectors_carry_the_kit_geometry_exactly(self):
        for vector, source in self.VECTORS.items():
            _, scale, background, paths = vector_paths(RES / vector)
            k_scale, k_background, k_paths = svg_drawing(KIT / f'Mnet-Portal-{source}')
            self.assertEqual(scale, k_scale, vector)
            self.assertEqual(background, k_background, vector)
            self.assertEqual(paths, [{k: p[k] for k in KEYS} for p in k_paths], vector)
        # Themed icons: the one-colour mark's paths at the foreground's scale.
        _, scale, _, paths = vector_paths(RES / 'drawable/ic_launcher_monochrome.xml')
        self.assertEqual(scale, svg_drawing(KIT / 'Mnet-Portal-Adaptive-Foreground.svg')[0])
        self.assertEqual(paths, [{k: p[k] for k in KEYS} for p in svg_drawing(KIT / 'Mnet-Portal-Mark-Mono.svg')[2]])

    def test_adaptive_launcher_with_android_7_fallback(self):
        manifest = (ROOT / 'android/app/src/main/AndroidManifest.xml').read_text(encoding='utf-8')
        self.assertIn('android:icon="@mipmap/ic_launcher"', manifest)
        self.assertIn('android:minSdkVersion="24"', manifest)
        adaptive = ET.parse(RES / 'mipmap-anydpi-v26/ic_launcher.xml').getroot()
        self.assertEqual(adaptive.tag, 'adaptive-icon')
        layers = {child.tag: child.get(A + 'drawable') for child in adaptive}
        self.assertEqual(layers, {'background': '@drawable/ic_launcher_background',
                                  'foreground': '@drawable/ic_launcher_foreground',
                                  'monochrome': '@drawable/ic_launcher_monochrome'})
        for layer in ['background', 'foreground', 'monochrome']:
            root = ET.parse(RES / f'drawable/ic_launcher_{layer}.xml').getroot()
            self.assertEqual((root.get(A + 'width'), root.get(A + 'height')), ('108dp', '108dp'), layer)
        # minSdk 24 is below adaptive icons (26): every density has the kit's tile.
        for folder, px in [('mdpi', 48), ('hdpi', 72), ('xhdpi', 96), ('xxhdpi', 144), ('xxxhdpi', 192)]:
            head = png_header(RES / f'mipmap-{folder}/ic_launcher.png')
            self.assertEqual((head['width'], head['height'], head['colour']), (px, px, 6), folder)
            rows = list(png_rows(RES / f'mipmap-{folder}/ic_launcher.png'))
            self.assertEqual(rows[0][1][3], 0, f'{folder}: the tile has rounded, clear corners')
            centre = rows[px // 2][1]
            self.assertEqual(centre[px // 2 * 4 + 3], 255, folder)
        self.assertEqual(sorted(p.name for p in RES.glob('mipmap-*/*')), ['ic_launcher.png'] * 5 + ['ic_launcher.xml'])

    def test_mark_stays_inside_every_launcher_mask(self):
        # 108 dp layers; launchers show the middle 72 dp through a circle,
        # squircle or rounded square, all of which contain the 66 dp safe circle.
        scale, _, paths = svg_drawing(KIT / 'Mnet-Portal-Adaptive-Foreground.svg')
        reach_dp = reach(paths, scale) * 108 / 100
        self.assertLessEqual(reach_dp, 33.0)
        self.assertGreater(reach_dp, 20.0, 'the mark should not shrink to a speck')
        _, _, mono = vector_paths(RES / 'drawable/ic_launcher_monochrome.xml')[1:]
        self.assertLessEqual(reach(mono, scale) * 108 / 100, 33.0)

    def test_notification_icon_is_the_white_one_colour_mark(self):
        root, scale, background, paths = vector_paths(RES / 'drawable/mnet_notification.xml')
        self.assertEqual((root.get(A + 'width'), root.get(A + 'height')), ('24dp', '24dp'))
        self.assertIsNone(background)
        self.assertEqual({p['stroke'] for p in paths}, {'#FFFFFF'})
        # Material keeps notification icons inside 2 dp of padding.
        self.assertLessEqual(max(abs(x - 50) + float(p['stroke-width']) / 2
                                 for p in paths for x, _ in sample(p['d'])) * 24 / 100, 10.0)
        calls = []
        for source in JAVA.glob('*.java'):
            calls += re.findall(r'setSmallIcon\(([^)]*)\)', source.read_text(encoding='utf-8'))
        self.assertGreaterEqual(len(calls), 4)
        self.assertEqual(set(calls), {'R.drawable.mnet_notification'})

    def test_in_app_logo_is_the_mark_in_light_and_dark(self):
        app_ui = (JAVA / 'AppUi.java').read_text(encoding='utf-8')
        self.assertIn('setImageResource(R.drawable.mnet_mark)', app_ui)
        light = {p['stroke'] for p in vector_paths(RES / 'drawable/mnet_mark.xml')[3]}
        dark = {p['stroke'] for p in vector_paths(RES / 'drawable-night/mnet_mark.xml')[3]}
        self.assertEqual((light, dark), ({'#1D1D1F', '#FF6A1A'}, {'#FFFFFF', '#FF6A1A'}))

    def test_resources_are_named_for_what_they_are(self):
        stale = ['multies_launcher', 'multies_notification', 'mnet_tile', 'ic_mnet']
        for path in RES.glob('**/*'):
            self.assertNotIn(path.stem, stale, path)
        stub = (ROOT / 'android/framework-tests/stubs/au/fintex/mnet/R.java').read_text(encoding='utf-8')
        drawables = re.findall(r'int (\w+)=android\.R\.drawable', re.search(r'class drawable \{(.*?)\}', stub).group(1))
        self.assertEqual(sorted(drawables), sorted(p.stem for p in (RES / 'drawable').glob('*')))
        for source in list(JAVA.glob('*.java')) + [ROOT / 'android/app/src/main/AndroidManifest.xml']:
            text = source.read_text(encoding='utf-8')
            for name in stale:
                self.assertNotIn(name, text, source.name)


class IPhoneTests(unittest.TestCase):
    def test_app_icon_set_any_dark_and_tinted(self):
        contents = json.loads((ASSETS / 'AppIcon.appiconset/Contents.json').read_text(encoding='utf-8'))
        self.assertEqual(contents['info'], {'author': 'xcode', 'version': 1})
        by_look = {}
        for image in contents['images']:
            self.assertEqual((image['idiom'], image['platform'], image['size']), ('universal', 'ios', '1024x1024'))
            looks = image.get('appearances', [])
            self.assertLessEqual(len(looks), 1)
            if looks:
                self.assertEqual(looks[0]['appearance'], 'luminosity')
            by_look[looks[0]['value'] if looks else 'any'] = image['filename']
        self.assertEqual(by_look, {'any': 'icon-1024.png', 'dark': 'icon-1024-dark.png', 'tinted': 'icon-1024-tinted.png'})
        self.assertEqual(sorted(p.name for p in (ASSETS / 'AppIcon.appiconset').iterdir()),
                         ['Contents.json', 'icon-1024-dark.png', 'icon-1024-tinted.png', 'icon-1024.png'])
        # Any: the kit's opaque full-bleed square itself; iOS rounds the corners.
        icon = ASSETS / 'AppIcon.appiconset/icon-1024.png'
        self.assertEqual(sha(icon), sha(KIT / 'Mnet-Portal-AppIcon-1024.png'))
        head = png_header(icon)
        self.assertEqual((head['width'], head['height'], head['colour']), (1024, 1024, 2))
        first = next(png_rows(icon))[1]
        self.assertEqual(first[:3], bytes([0x1D, 0x1D, 0x1F]), 'no rounded or clear corner')
        # Dark: clear background so the system's shows through.
        dark = ASSETS / 'AppIcon.appiconset/icon-1024-dark.png'
        head = png_header(dark)
        self.assertEqual((head['width'], head['height'], head['colour']), (1024, 1024, 6))
        row = next(png_rows(dark))[1]
        self.assertEqual((row[3], row[-1]), (0, 0))
        # Tinted: grayscale and opaque.
        tinted = ASSETS / 'AppIcon.appiconset/icon-1024-tinted.png'
        head = png_header(tinted)
        self.assertEqual((head['width'], head['height']), (1024, 1024))
        self.assertIn(head['colour'], (0, 2))
        lit = 0
        for channels, line in png_rows(tinted):
            if channels == 3:
                self.assertTrue(line[0::3] == line[1::3] == line[2::3], 'tinted icon is not grayscale')
            lit += sum(1 for v in line[0::channels] if v > 128)
        self.assertGreater(lit, 1024 * 1024 // 20, 'tinted icon is blank')

    def test_in_app_mark_light_and_dark(self):
        contents = json.loads((ASSETS / 'MnetMark.imageset/Contents.json').read_text(encoding='utf-8'))
        self.assertTrue(contents['properties']['preserves-vector-representation'])
        files = {}
        for image in contents['images']:
            looks = image.get('appearances', [])
            files[looks[0]['value'] if looks else 'any'] = image['filename']
            self.assertEqual(image['idiom'], 'universal')
        self.assertEqual(files, {'any': 'Mnet-Portal-Mark.svg', 'dark': 'Mnet-Portal-Mark-Dark.svg'})
        for name in files.values():
            self.assertEqual(sha(ASSETS / 'MnetMark.imageset' / name), sha(KIT / name))
        style = (ROOT / 'ios/Style.swift').read_text(encoding='utf-8')
        mark = re.search(r'struct BrandMark: View \{.*?\n\}', style, re.S).group(0)
        self.assertIn('Image(decorative: "MnetMark")', mark)
        self.assertIn('.resizable()', mark)
        self.assertIn('ASSETCATALOG_COMPILER_APPICON_NAME: AppIcon', (ROOT / 'ios/project.yml').read_text(encoding='utf-8'))


class WebTests(unittest.TestCase):
    PAGES = ['account_page.go', 'dashboard.go', 'invite_page.go', 'network_sso.go', 'notfound.go', 'oidchttp.go']

    def brand_page(self):
        return (ROOT / 'internal/control/brand_page.go').read_text(encoding='utf-8')

    def test_page_mark_and_tab_icon_are_the_kits(self):
        go = self.brand_page()
        paths = re.search(r'const mnetMarkPaths = `([^`]*)`', go).group(1)
        inner = re.fullmatch(r'<svg [^>]*>(.*)</svg>\s*', (KIT / 'Mnet-Portal-Mark.svg').read_text(encoding='utf-8'), re.S).group(1)
        self.assertEqual(paths, inner)
        icons = dict(re.findall(r'sizes="(\d+)x\d+" href="data:image/png;base64,([A-Za-z0-9+/=]+)"', go))
        self.assertEqual(base64.b64decode(icons['32']), (KIT / 'Mnet-Portal-Favicon-32.png').read_bytes())
        self.assertEqual(base64.b64decode(icons['16']), (KIT / 'Mnet-Portal-Favicon-16.png').read_bytes())

    def test_every_page_uses_the_mnet_mark(self):
        marks = 0
        for name in self.PAGES:
            text = (ROOT / 'internal/control' / name).read_text(encoding='utf-8')
            self.assertNotIn(MULTIES_POLYLINE, text, name)
            marks += text.count('` + mnetMarkPaths + `')
        self.assertEqual(marks, 11)
        invite = (ROOT / 'internal/control/invite_page.go').read_text(encoding='utf-8')
        self.assertNotIn('faviconLinks', invite, 'the invite page stays sealed')

    def test_orange_only_inside_the_mark(self):
        without = self.brand_page().replace(re.search(r'const mnetMarkPaths = `[^`]*`', self.brand_page()).group(0), '')
        self.assertNotIn('#ff6a1a', without.lower())


class PrototypeTests(unittest.TestCase):
    def test_header_tile_and_tab_icon(self):
        tile = (KIT / 'Mnet-Portal-Tile.svg').read_text(encoding='utf-8')
        group = re.search(r'(<g transform="translate\(50 50\) scale\(\.72\) translate\(-50 -50\)">.*</g>)</svg>', tile, re.S).group(1)
        on_tile = group.replace('stroke="#FFFFFF"', 'stroke="currentColor"')
        icons = []
        for name in ['index.html', 'dist/index.html']:
            html = (ROOT / 'prototype' / name).read_text(encoding='utf-8')
            self.assertIn(f'<span class="app-tile app-tile-sm" aria-hidden="true"><svg class="mark mark-mnet" viewBox="0 0 100 100" aria-hidden="true" focusable="false">{on_tile}</svg></span>', html, name)
            icons.append(dict(re.findall(r'sizes="(\d+)x\d+" href="data:image/png;base64,([A-Za-z0-9+/=]+)"', html)))
        for found in icons:
            self.assertEqual(base64.b64decode(found['32']), (KIT / 'Mnet-Portal-Favicon-32.png').read_bytes())
            self.assertEqual(base64.b64decode(found['16']), (KIT / 'Mnet-Portal-Favicon-16.png').read_bytes())
        app = (ROOT / 'prototype/app.mjs').read_text(encoding='utf-8')
        self.assertIn(f"const MNET_MARK = '<svg class=\"mark mark-mnet\" viewBox=\"0 0 100 100\" aria-hidden=\"true\" focusable=\"false\">{on_tile}</svg>';", app)
        css = (ROOT / 'prototype/style.css').read_text(encoding='utf-8')
        self.assertIn('.app-tile { display: inline-grid; place-items: center; flex: none; background: #1d1d1f; color: #fff; border-radius: 22.5%; }', css)
        self.assertIn('.app-tile .mark-mnet { width: 100%; height: 100%; }', css)
        self.assertIn('MNET_MARK', (ROOT / 'prototype/dist/index.html').read_text(encoding='utf-8'))
        # The code on Mnet's own Add a device sheet has Mnet's tile in its middle.
        self.assertIn("qrSvg(sh.code, 'QR code for adding a device', 'mnet')", app)
        qr = (ROOT / 'prototype/qr.mjs').read_text(encoding='utf-8')
        inner = re.fullmatch(r'<svg [^>]*>(.*)</svg>\s*', tile, re.S).group(1)
        self.assertIn(f'scale(0.064)">{inner}</g></svg>`', qr)


class StoreTests(unittest.TestCase):
    def test_play_icon_is_the_kits_square_with_alpha(self):
        self.assertEqual(sorted(p.name for p in (KIT / 'store').iterdir()),
                         ['play-feature-graphic-1024x500.png', 'play-icon-512.png'])
        icon = KIT / 'store/play-icon-512.png'
        head = png_header(icon)
        self.assertEqual((head['width'], head['height'], head['colour']), (512, 512, 6))
        self.assertLess(icon.stat().st_size, 1024 * 1024)
        for (_, ours), (_, kit) in zip(png_rows(icon), png_rows(KIT / 'Mnet-Portal-AppIcon-512.png')):
            self.assertEqual(ours[3::4], b'\xff' * 512)
            self.assertEqual(bytes(b for i, b in enumerate(ours) if i % 4 != 3), kit)

    def test_feature_graphic(self):
        graphic = KIT / 'store/play-feature-graphic-1024x500.png'
        head = png_header(graphic)
        self.assertEqual((head['width'], head['height'], head['colour']), (1024, 500, 2))
        rows = list(png_rows(graphic))
        charcoal = bytes([0x1D, 0x1D, 0x1F])
        for y in (0, 499):
            self.assertEqual(rows[y][1][:3], charcoal)
            self.assertEqual(rows[y][1][-3:], charcoal)
        middle = rows[250][1]
        self.assertTrue(any(middle[i:i + 3] == b'\xff\xff\xff' for i in range(0, len(middle), 3)), 'wordmark missing')


if __name__ == '__main__':
    unittest.main()
