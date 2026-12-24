"""Offline checks for both mobile environments and optional compiled Android APKs."""
from pathlib import Path
import argparse
import json
import plistlib
import zipfile
from xml.etree import ElementTree

root = Path(__file__).parent
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--production-apk", type=Path)
parser.add_argument("--staging-apk", type=Path)
args = parser.parse_args()
manifest = ElementTree.parse(root / "android/app/src/main/AndroidManifest.xml")
android = "{http://schemas.android.com/apk/res/android}"
assert manifest.find("application").get(android + "usesCleartextTraffic") == "false"
assert manifest.find(".//data").get(android + "host") == "${appHost}"
assert manifest.find(".//service").get(android + "exported") == "false"
entitlements = plistlib.loads((root / "ios/Dayguild/Dayguild.entitlements").read_bytes())
associated = entitlements["com.apple.developer.associated-domains"]
project = (root / "ios/project.yml").read_text()
swift = (root / "ios/Dayguild/App.swift").read_text()
gradle = (root / "android/app/build.gradle.kts").read_text()
kotlin = next(root.glob("android/**/MainActivity.kt")).read_text()
assert 'orElse("production")' in gradle
assert 'manifestPlaceholders["appHost"] = "app.$domain"' in gradle
assert 'if (environment == "staging") ".staging" else ""' in gradle
assert 'allowed(url.toString(), APP, SSO)' in kotlin
assert 'setOf("https://$APP")' in kotlin and 'main && allowed(origin.toString(), APP)' in kotlin
assert 'accepts(url, hosts: [app, sso])' in swift and 'origin.host == app' in swift
assert 'message.frameInfo.isMainFrame' in swift
assert 'DayguildStaging:' in project
domains = {"production": "dayguild.com", "staging": "dev.teraniq.com"}
for env, domain in domains.items():
    bundle = "com.teraniq.dayguild" + (".staging" if env == "staging" else "")
    folder = root / "associations" / ("staging" if env == "staging" else "")
    apple = json.loads((folder / "apple-app-site-association").read_text())
    google = json.loads((folder / "assetlinks.json").read_text())
    assert google[0]["target"]["package_name"] == bundle
    assert apple["webcredentials"]["apps"] == ["APPLE_TEAM_ID." + bundle]
    assert apple["applinks"]["details"][0]["appIDs"] == apple["webcredentials"]["apps"]
    assert f'case "{bundle}": return "{domain}"' in swift
    assert f'"{env}" -> "{domain}"' in gradle
    for key in (["base"] if env == "production" else ["StagingDebug", "StagingRelease"]):
        assert f"{key}:\n" in project
        settings = project.split(key + ":\n")[-1].split("PRODUCT_BUNDLE_IDENTIFIER: ", 1)
        assert f"DAYGUILD_DOMAIN: {domain}" in settings[0]
        assert settings[1].splitlines()[0] == bundle
    assert {s.replace("$(DAYGUILD_DOMAIN)", domain) for s in associated} == {
        "applinks:app." + domain, "webcredentials:accounts." + domain
    }
    apk = getattr(args, env + "_apk")
    if apk:
        with zipfile.ZipFile(apk) as archive:
            xml = archive.read("AndroidManifest.xml").replace(b"\x00", b"")
            dex = b"".join(archive.read(f) for f in archive.namelist() if f.endswith(".dex"))
        assert ("app." + domain).encode() in xml
        assert (bundle + ".firebaseinitprovider").encode() in xml
        for host in ("app.", "accounts."):
            assert (host + domain).encode() in dex
        for other in set(domains.values()) - {domain}:
            assert other.encode() not in dex and other.encode() not in xml
bridge = (root.parent / "web/src/guild-native.ts").read_text()
assert "'/guild/native'" in bridge and "expectedUserID!==userId" in bridge
for text, host in [(swift, r"\(app)"), (kotlin, "$APP")]:
    for invariant in ("ready:", "enable", "disable", "dayguildNativeToken", "dayguildNativeState"):
        assert invariant in text and invariant in bridge
    assert "location.origin==='https://" + host + "'" in text
    assert "location.origin !== 'https://" + host + "'" in text
print("Dayguild production and staging mobile checks passed")
