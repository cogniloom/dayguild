"""Check the generated public pages locally, without a network or a browser."""
from html.parser import HTMLParser
from pathlib import Path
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
assert len(urls) == len(set(urls)) == 23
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
    for asset in page.assets:
        path = asset.split("?")[0].lstrip("/")
        assert (root / path).is_file(), (url, asset)
print(f"Verified {len(urls)} public pages")
