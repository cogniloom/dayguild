"""Render Connect installers and the downloads page from verified archives."""
import argparse
from hashlib import sha256
from pathlib import Path

TEMPLATES = Path(__file__).resolve().parent
PAGE = TEMPLATES.parent / "marketing/downloads/index.html"
BUNDLES = {
    "LINUX": "linux-amd64.tar.gz",
    "MAC": "darwin-arm64.zip",
    "WINX": "windows-amd64.zip",
    "WINARM": "windows-arm64.zip",
}


def publish(*, site, packages, staging=False):
    values = {
        "SITE": "https://dayguild.dev.teraniq.com" if staging else "https://dayguild.com",
        "CMD": "dayguild-preview" if staging else "dayguild",
        "FOLDER": "Dayguild Connect Preview" if staging else "Dayguild Connect",
    }
    for key, name in BUNDLES.items():
        archive = packages / name
        expected, filename = (packages / (name + ".sha256")).read_text().split()
        digest = sha256()
        with archive.open("rb") as src:
            for chunk in iter(lambda: src.read(1024 * 1024), b""):
                digest.update(chunk)
        if filename != name or expected != digest.hexdigest():
            raise ValueError(f"Checksum failed for {archive}")
        values[key] = expected
        values[key + "SIZE"] = f"{round(archive.stat().st_size / 1048576)} MB"

    def render(src):
        for key, value in values.items():
            src = src.replace(f"@{key}@", value)
        return src

    page = site / "downloads/index.html"
    if page.resolve() == PAGE.resolve():
        raise ValueError("Choose a build directory separate from the marketing source")
    html = PAGE.read_text(encoding="utf-8")
    for key in BUNDLES:
        if f"@{key}SIZE@" not in html:
            raise ValueError(f"Missing @{key}SIZE@ in {PAGE}. Run comparisons/build.py first.")
    if staging:
        html = html.replace("https://app.dayguild.com", "https://app.dev.teraniq.com")
        html = html.replace("https://dayguild.com", values["SITE"])
        html = html.replace("<code>dayguild", "<code>dayguild-preview")
    page.parent.mkdir(parents=True, exist_ok=True)
    page.write_text(render(html), encoding="utf-8")
    for script in ("install.sh", "install.ps1"):
        content = render((TEMPLATES / (script + ".in")).read_text())
        if script.endswith("ps1"):
            content = content.replace("\n", "\r\n")
        (site / script).write_bytes(content.encode("ascii"))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--packages", type=Path, required=True)
    parser.add_argument("--site", type=Path, required=True)
    parser.add_argument("--staging", action="store_true")
    publish(**vars(parser.parse_args()))
