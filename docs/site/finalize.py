"""Publish self-hosted resources under the same-origin Content Security Policy."""
import hashlib
from pathlib import Path
import re
from urllib.parse import unquote

build = Path(__file__).parent / 'build'


def asset(contents, ext):
    digest = hashlib.sha256(contents.encode()).hexdigest()[:16]
    path = f'assets/{digest}.{ext}'
    (build / path).write_text(contents)
    return '/docs/' + path


def external_script(match):
    code = match[1]
    if not code.startswith('!function()'):
        raise ValueError('Review the new inline script before publishing')
    return '<script src="' + asset(code, 'js') + '"></script>'


def icon(match):
    svg = unquote(match[2])
    if not svg.startswith('<svg'):
        raise ValueError('Unrecognized embedded image')
    return 'url(' + asset(svg, 'svg') + ')'


for path in build.rglob('*.html'):
    text = re.sub(r'<script>(.*?)</script>', external_script, path.read_text(), flags=re.S)
    # Prism's initial colors come from the theme stylesheet instead of style attributes.
    text = text.replace('<svg style="display: none;">', '<svg hidden="">')
    text = re.sub(r' style="(?:--prism-color:|color:)[^"]+"', '', text)
    if ' style="' in text or 'src="data:' in text or '<script>' in text:
        raise ValueError(f'Unexpected inline markup in {path}')
    path.write_text(text)

for css in (build / 'assets/css').glob('*.css'):
    text = re.sub(r"""url\((['"]?)data:image/svg\+xml;utf8,(.*?)\1\)""", icon, css.read_text())
    if 'data:image/' in text:
        raise ValueError(f'Unexpected image in {css}')
    css.write_text(text)
