"""Check the generated public pages locally, without a network or a browser."""
from html.parser import HTMLParser
from pathlib import Path
import json
import re
from xml.etree import ElementTree


class Page(HTMLParser):
    def __init__(self):
        super().__init__()
        self.links = []
        self.canonicals = []
        self.assets = []
        self.headings = 0

    def handle_starttag(self, tag, attrs):
        values = dict(attrs)
        if tag == "a":
            self.links.append(values.get("href"))
        if tag == "link" and values.get("rel") == "canonical":
            self.canonicals.append(values["href"])
        if tag in ("img", "script") and "src" in values:
            self.assets.append(values["src"])
        if tag == "link" and values.get("rel") == "stylesheet":
            self.assets.append(values["href"])
        if tag == "h1":
            self.headings += 1


root = Path(__file__).resolve().parents[1] / "marketing"
urls = [node.text for node in ElementTree.parse(root / "sitemap.xml").findall(".//{*}loc")]
assert len(urls) == len(set(urls)) == 99
profiles=json.loads((root.parent / 'comparisons/transfers.json').read_text())
assert len(profiles)==23
for profile in profiles:
    path = '/docs/migrate/' + profile['id'] + '/'
    assert 'https://dayguild.com' + path in urls
    assert (root / path.lstrip('/') / (profile['id']+'-example.'+profile['format'])).stat().st_size>0
for url in urls:
    assert url.startswith("https://dayguild.com/")
    html = (root / url.removeprefix("https://dayguild.com/") / "index.html").read_text()
    page = Page()
    page.feed(html)
    assert page.canonicals == [url] and page.headings == 1, url
    assert "https://github.com/cogniloom/dayguild" in page.links, url
    assert "Hosted in the EU by an EU provider." in html
    assert "Made with love in Switzerland and Estonia." in html
    assert ".dev.teraniq.com" not in html, url
    assert all(path in page.links or 'https://dayguild.com' + path in page.links for path in ('/privacy/', '/terms/', '/imprint/')), url
    assert not re.search(r"@(CLI|STATE|APP|SITE|WINSTATE|WINAPP)@|dayguild-preview|Dayguild (Connect )?Preview|draft for review", html), url
    if url.endswith(("/privacy/", "/terms/", "/imprint/")):
        assert "mailto:hello@teraniq.com" in page.links and "17394227" in html
        assert "teraniq OÜ" in html and "25 December 2026" in html
    if url.endswith("/docs/uninstall/"):
        assert r"%LOCALAPPDATA%\Dayguild.com" in html and "~/.local/share/dayguild.com/" in html
        assert "dayguild autostart disable" in html
    for link in page.links:
        if link and link.startswith(("/", "#")) and "#" in link:
            target, fragment = link.split("#", 1)
            other = (root / target.lstrip("/") / "index.html").read_text() if target else html
            if fragment:
                assert 'id="' + fragment + '"' in other, (url, link)
    for link in page.links:
        if link and link.startswith('/'):
            dest = root / link.split('#')[0].lstrip('/')
            if dest.is_dir():
                dest = dest / 'index.html'
            assert dest.is_file() or link.startswith(('/downloads/files/', '/install.')), (url, link)
    for asset in page.assets:
        path = asset.split("?")[0].lstrip("/")
        assert (root / path).is_file(), (url, asset)
print(f"Verified {len(urls)} public pages")
