#!/usr/bin/env python3
"""Derive Mnet's platform icons from the Portal kit in brand/mnet.

Run after the kit files in brand/mnet change; commit what it writes. The
geometry is never redrawn: Android vectors take the kit's own path data,
transforms and colours, and pictures are the kit's SVGs rendered by Chrome
(CHROME_BIN, or the usual install paths) and finished with Pillow. It records
the sha256 of every written binary in brand/mnet/provenance.json, which
scripts/test-mnet-brand.py checks.

    python3 scripts/render-mnet-brand.py
"""
import hashlib
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
KIT = ROOT / 'brand/mnet'
RES = ROOT / 'android/app/src/main/res'
ICONSET = ROOT / 'ios/Assets.xcassets/AppIcon.appiconset'
MARKSET = ROOT / 'ios/Assets.xcassets/MnetMark.imageset'
SVG = '{http://www.w3.org/2000/svg}'
SCALE = re.compile(r'translate\(50 50\) scale\((\.\d+|\d+(?:\.\d+)?)\) translate\(-50 -50\)')


def kit(name):
    return KIT / f'Mnet-Portal-{name}'


# ---- Android vector drawables from the kit's path data ---------------------

def shapes(svg_file):
    """The kit file's drawing as (scale, background, paths), exactly as written."""
    root = ET.parse(svg_file).getroot()
    if root.get('viewBox') != '0 0 100 100':
        raise SystemExit(f'{svg_file.name}: expected a 100 x 100 viewBox')
    scale, background, paths = None, None, []

    def walk(node, inside):
        nonlocal scale, background
        for child in node:
            tag = child.tag.replace(SVG, '')
            if tag == 'g':
                m = SCALE.fullmatch(child.get('transform', ''))
                if not m or inside:
                    raise SystemExit(f'{svg_file.name}: unexpected group transform')
                scale = m.group(1)
                walk(child, True)
            elif tag == 'rect':
                if inside or any(child.get(k, '0') not in ('0',) for k in ('x', 'y', 'rx')) \
                        or child.get('width') != '100' or child.get('height') != '100':
                    raise SystemExit(f'{svg_file.name}: only a full-bleed square background is expected')
                background = child.get('fill')
            elif tag == 'path':
                if child.get('fill') != 'none':
                    raise SystemExit(f'{svg_file.name}: expected stroked paths')
                paths.append({k: child.get(k) for k in ('d', 'stroke', 'stroke-width', 'stroke-linecap', 'stroke-linejoin')})
            else:
                raise SystemExit(f'{svg_file.name}: unexpected <{tag}>')
    walk(root, False)
    return scale, background, paths


def number(text):
    """A kit number as Android writes it: .50 becomes 0.5."""
    value = float(text)
    return str(int(value)) if value.is_integer() else repr(value)


def vector(source, size_dp, comment, scale=None, background=None, paths=()):
    lines = ['<?xml version="1.0" encoding="utf-8"?>',
             f'<!-- {comment} Written by scripts/render-mnet-brand.py from brand/mnet/{source}. -->',
             '<vector xmlns:android="http://schemas.android.com/apk/res/android"',
             f'    android:width="{size_dp}dp" android:height="{size_dp}dp"',
             '    android:viewportWidth="100" android:viewportHeight="100">']
    if background:
        lines.append(f'    <path android:fillColor="{background}" android:pathData="M0,0 H100 V100 H0 Z" />')
    indent = '    '
    if scale:
        s = number(scale)
        lines.append(f'    <group android:pivotX="50" android:pivotY="50" android:scaleX="{s}" android:scaleY="{s}">')
        indent = '        '
    for p in paths:
        lines.append(f'{indent}<path android:fillColor="#00000000" android:strokeColor="{p["stroke"]}"'
                     f' android:strokeWidth="{p["stroke-width"]}" android:strokeLineCap="{p["stroke-linecap"]}"'
                     f' android:strokeLineJoin="{p["stroke-linejoin"]}" android:pathData="{p["d"]}" />')
    if scale:
        lines.append('    </group>')
    lines.append('</vector>')
    return '\n'.join(lines) + '\n'


def write_vectors():
    _, _, light = shapes(kit('Mark.svg'))
    _, _, dark = shapes(kit('Mark-Dark.svg'))
    _, _, mono = shapes(kit('Mark-Mono.svg'))
    fg_scale, _, foreground = shapes(kit('Adaptive-Foreground.svg'))
    _, bg, _ = shapes(kit('Adaptive-Background.svg'))
    # The themed-icon layer is the kit's one-colour mark at the foreground's
    # scale: the same paths, only the colours differ.
    if [p['d'] for p in mono] != [p['d'] for p in foreground]:
        raise SystemExit('Mark-Mono and Adaptive-Foreground no longer share their paths')
    out = {
        'drawable/mnet_mark.xml': vector('Mnet-Portal-Mark.svg', 40,
                                         'The Mnet mark on a light page.', paths=light),
        'drawable-night/mnet_mark.xml': vector('Mnet-Portal-Mark-Dark.svg', 40,
                                               'The Mnet mark on a dark page.', paths=dark),
        'drawable/mnet_notification.xml': vector('Mnet-Portal-Mark-Mono.svg', 24,
                                                 'The status bar and notification icon: the one-colour mark.', paths=mono),
        'drawable/ic_launcher_background.xml': vector('Mnet-Portal-Adaptive-Background.svg', 108,
                                                      'Adaptive launcher icon, background layer.', background=bg),
        'drawable/ic_launcher_foreground.xml': vector('Mnet-Portal-Adaptive-Foreground.svg', 108,
                                                      'Adaptive launcher icon, foreground layer.', scale=fg_scale, paths=foreground),
        'drawable/ic_launcher_monochrome.xml': vector('Mnet-Portal-Mark-Mono.svg', 108,
                                                      'Adaptive launcher icon, themed-icon layer (paths of Mnet-Portal-Adaptive-Foreground.svg).',
                                                      scale=fg_scale, paths=mono),
    }
    for name, text in out.items():
        path = RES / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding='utf-8', newline='\n')
    adaptive = RES / 'mipmap-anydpi-v26/ic_launcher.xml'
    adaptive.parent.mkdir(parents=True, exist_ok=True)
    adaptive.write_text('<?xml version="1.0" encoding="utf-8"?>\n'
                        '<!-- Mnet\'s launcher icon on Android 8 and later. Android 7 uses the mipmap PNGs. -->\n'
                        '<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">\n'
                        '    <background android:drawable="@drawable/ic_launcher_background" />\n'
                        '    <foreground android:drawable="@drawable/ic_launcher_foreground" />\n'
                        '    <monochrome android:drawable="@drawable/ic_launcher_monochrome" />\n'
                        '</adaptive-icon>\n', encoding='utf-8', newline='\n')


# ---- Pictures rendered by Chrome -------------------------------------------

def chrome_binary():
    for c in [os.environ.get('CHROME_BIN'), '/usr/bin/google-chrome', '/usr/bin/chromium',
              r'C:\Program Files\Google\Chrome\Application\chrome.exe',
              '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome']:
        if c and Path(c).exists():
            return c
    raise SystemExit('Chrome not found; set CHROME_BIN')


def render(svg_text, width, height, work):
    """Chrome's picture of an SVG document at exactly width x height, RGBA."""
    from PIL import Image
    src = work / f'in-{width}x{height}-{hashlib.sha256(svg_text.encode()).hexdigest()[:12]}.svg'
    src.write_text(svg_text, encoding='utf-8')
    shot = work / 'shot.png'
    shot.unlink(missing_ok=True)
    subprocess.run([chrome_binary(), '--headless', '--disable-gpu', '--hide-scrollbars', '--no-first-run',
                    '--force-device-scale-factor=1', '--default-background-color=00000000',
                    f'--user-data-dir={work / "profile"}', f'--window-size={width},{height}',
                    f'--screenshot={shot}', src.resolve().as_uri()],
                   check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=120)
    image = Image.open(shot).convert('RGBA')
    image.load()
    if image.size != (width, height):
        raise SystemExit(f'Chrome drew {image.size}, not {(width, height)}')
    return image


def sized(svg_text, width, height):
    """The kit document with an explicit pixel size, so Chrome fills the window."""
    return re.sub(r'^<svg ', f'<svg width="{width}" height="{height}" ', svg_text, count=1)


def save_png(image, path):
    path.parent.mkdir(parents=True, exist_ok=True)
    buf = io.BytesIO()
    image.save(buf, 'PNG', optimize=True)
    path.write_bytes(buf.getvalue())


def write_pictures():
    from PIL import Image
    derived = {}
    with tempfile.TemporaryDirectory(prefix='mnet-brand-') as tmp:
        work = Path(tmp)
        tile = kit('Tile.svg').read_text(encoding='utf-8')
        # Android 7 launchers draw the icon as given: the kit's rounded tile.
        for folder, px in [('mdpi', 48), ('hdpi', 72), ('xhdpi', 96), ('xxhdpi', 144), ('xxxhdpi', 192)]:
            out = RES / f'mipmap-{folder}/ic_launcher.png'
            save_png(render(sized(tile, px, px), px, px, work), out)
            derived[out.relative_to(ROOT).as_posix()] = f'Mnet-Portal-Tile.svg rendered at {px} px'

        # iPhone: the kit's opaque square as it is, and the two iOS 18 styles.
        shutil.copyfile(kit('AppIcon-1024.png'), ICONSET / 'icon-1024.png')
        app = kit('AppIcon.svg').read_text(encoding='utf-8')
        background = re.search(r'<rect [^>]*fill="#1D1D1F"/>', app)
        if not background:
            raise SystemExit('AppIcon.svg no longer has its charcoal square')
        # Dark: the same drawing without its square, so the system background shows.
        dark = render(sized(app.replace(background.group(0), ''), 1024, 1024), 1024, 1024, work)
        save_png(dark, ICONSET / 'icon-1024-dark.png')
        derived['ios/Assets.xcassets/AppIcon.appiconset/icon-1024-dark.png'] = \
            'Mnet-Portal-AppIcon.svg without its background square, rendered at 1024 px'
        # Tinted: a grayscale picture, the kit's one-colour mark (Mark-Mono) on black.
        tinted_svg = app.replace(background.group(0), background.group(0).replace('#1D1D1F', '#000000')) \
                        .replace('stroke="#FF6A1A"', 'stroke="#FFFFFF"')
        tinted = render(sized(tinted_svg, 1024, 1024), 1024, 1024, work)
        gray = Image.new('RGB', tinted.size, (0, 0, 0))
        gray.paste(tinted, mask=tinted.getchannel('A'))
        gray = gray.convert('L').convert('RGB')
        save_png(gray, ICONSET / 'icon-1024-tinted.png')
        derived['ios/Assets.xcassets/AppIcon.appiconset/icon-1024-tinted.png'] = \
            'Mnet-Portal-AppIcon.svg in Mnet-Portal-Mark-Mono.svg colours on black, rendered at 1024 px, grayscale'

        # In-app mark: the kit's own light and dark SVGs.
        for name in ['Mark.svg', 'Mark-Dark.svg']:
            shutil.copyfile(kit(name), MARKSET / f'Mnet-Portal-{name}')

        # Google Play: the 512 px icon is the kit's, with the opaque alpha Play asks for.
        icon = Image.open(kit('AppIcon-512.png')).convert('RGBA')
        save_png(icon, KIT / 'store/play-icon-512.png')
        derived['brand/mnet/store/play-icon-512.png'] = 'Mnet-Portal-AppIcon-512.png with an opaque alpha channel'
        # Feature graphic: the kit's dark lockup centred on charcoal. No words but the name.
        logo = kit('Logo-Dark.svg').read_text(encoding='utf-8')
        inner = re.fullmatch(r'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 155 49">(.*)</svg>\s*', logo, re.S)
        if not inner:
            raise SystemExit('Logo-Dark.svg no longer has its 155 x 49 viewBox')
        width = 560
        height = width * 49 / 155
        x, y = (1024 - width) / 2, (500 - height) / 2
        feature = (f'<svg xmlns="http://www.w3.org/2000/svg" width="1024" height="500" viewBox="0 0 1024 500">'
                   f'<rect width="1024" height="500" fill="#1D1D1F"/>'
                   f'<svg x="{x:g}" y="{y:.3f}" width="{width}" height="{height:.3f}" viewBox="0 0 155 49">{inner.group(1)}</svg></svg>')
        graphic = render(feature, 1024, 500, work)
        save_png(graphic.convert('RGB'), KIT / 'store/play-feature-graphic-1024x500.png')
        derived['brand/mnet/store/play-feature-graphic-1024x500.png'] = \
            f'Mnet-Portal-Logo-Dark.svg, {width} px wide, centred on #1D1D1F, rendered at 1024 x 500, no alpha'
    return derived


def main():
    write_vectors()
    derived = write_pictures()
    provenance_path = KIT / 'provenance.json'
    provenance = json.loads(provenance_path.read_text(encoding='utf-8'))
    provenance['derived'] = {
        name: {'from': how, 'sha256': hashlib.sha256((ROOT / name).read_bytes()).hexdigest()}
        for name, how in sorted(derived.items())
    }
    provenance_path.write_text(json.dumps(provenance, indent=2) + '\n', encoding='utf-8', newline='\n')
    print('wrote vectors, pictures and', provenance_path.relative_to(ROOT).as_posix())


if __name__ == '__main__':
    sys.exit(main())
