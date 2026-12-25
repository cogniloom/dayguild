"""Install a verified Docusaurus build into a static Dayguild marketing root."""
from pathlib import Path
import argparse
import json
import os
from shutil import copyfile
import tempfile
from xml.etree import ElementTree as ET

BASE = Path(__file__).resolve().parent
BUILD = BASE / 'build'


def install(source, target):
    """Replace one file atomically on a mounted website, with no dangling temp files."""
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=target.parent, delete=False) as handle:
        temp = Path(handle.name)
    try:
        if isinstance(source, str):
            temp.write_text(source)
        else:
            copyfile(source, temp)
        temp.chmod(0o644)
        os.replace(temp, target)
    finally:
        temp.unlink(missing_ok=True)


def publish(root, dist=BUILD):
    sitemap = root / 'sitemap.xml'
    previous = [node.text for node in ET.parse(sitemap).findall('.//{*}loc')]
    origin = previous[0].rstrip('/')
    if origin not in ('https://dayguild.com', 'https://dayguild.dev.teraniq.com'):
        raise ValueError(f'Unexpected website {origin}')
    canonical = origin + '/docs/'
    docs = root / 'docs'
    urls = set()
    for page in dist.rglob('index.html'):
        if page.parent == dist / 'search':
            continue
        rel = page.parent.relative_to(dist)
        url = canonical + (rel.as_posix() + '/' if rel.parts else '')
        text = page.read_text()
        if 'rel="canonical" href="' + url + '"' not in text or 'name="generator" content="Docusaurus' not in text:
            raise ValueError(f'Unexpected output or wrong deployment for {url}')
        urls.add(url)
    index, = dist.glob('search-index-*.json')
    indexed = {origin + entry['u'] for entry in json.loads(index.read_text())[0]['documents']}
    if urls != indexed:
        raise ValueError(f'Search index mismatch: {urls ^ indexed}')
    retired = {url for url in previous if url.startswith(canonical)} - urls
    if retired:
        raise ValueError(f'Published links would break: {retired}')
    if origin == 'https://dayguild.com':
        for file in dist.rglob('*'):
            if file.suffix in ('.html', '.js', '.json', '.css') and '.dev.teraniq.com' in file.read_text():
                raise ValueError(f'Preview configuration in {file}')
    # Publish content-addressed resources first. Existing open tabs can still
    # fetch the previous chunks. Publish the entry point and sitemap last.
    files = [path for path in dist.rglob('*') if path.is_file()]
    for path in sorted(files, key=lambda x: (x.suffix == '.html', x == dist / 'index.html')):
        install(path, docs / path.relative_to(dist))
    ordered = [url for url in previous if not url.startswith(canonical)] + sorted(urls)
    entries = ''.join(f'  <url><loc>{url}</loc></url>\n' for url in ordered)
    xml = ('<?xml version="1.0" encoding="UTF-8"?>\n'
           '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n' + entries + '</urlset>\n')
    install(xml, sitemap)
    print(f'{len(urls)} searchable documentation pages installed at {canonical} ({len(ordered)} sitemap URLs)')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, default=BASE.parents[1] / 'marketing')
    parser.add_argument('--dist', type=Path, default=BUILD)
    args = parser.parse_args()
    publish(args.root.resolve(), args.dist.resolve())
