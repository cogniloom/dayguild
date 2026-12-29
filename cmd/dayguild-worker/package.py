"""Build Dayguild Connect with pinned Codex npm archives."""
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor
import argparse, gzip, urllib.request, base64, hashlib, os, plistlib, re, shutil, subprocess, tarfile, tempfile, zipfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent.parent
CONNECT_VERSION = (ROOT / "internal/codex/connect.version").read_text().strip()
if not re.fullmatch(r"(?:0|[1-9][0-9]{0,8})(?:\.(?:0|[1-9][0-9]{0,8})){2}", CONNECT_VERSION):
    raise ValueError("Invalid Connect version")
VERSION = "0.180.0"
PINS = {
    "windows-amd64": ("win32-x64", "x86_64-pc-windows-msvc", "d2lvL89PG2IqUOoF66EeGOUP9swhXcXDrjcEUqf0oEwa6jUWbGGpi6pnZWugr4UsqsHNcPgMlA5JnHINRH6g0Q=="),
    "windows-arm64": ("win32-arm64", "aarch64-pc-windows-msvc", "Xgm/yL/aXoyP3AGMPKCGf7n0MK6svAjEr9KZCjodbGnhESTLEpxgw13Qotc4swycbqmRVLOTMvArq/jrVOFbcw=="),
    "darwin-arm64": ("darwin-arm64", "aarch64-apple-darwin", "19IG8fNGmwNPqdkP9EusfDJKCP1iexr+WqpgUMSBD5fSstK25p4G+g4w43G1Mlu286PI+nFEDWyA1bjVSTxAJA=="),
    "linux-amd64": ("linux-x64", "x86_64-unknown-linux-musl", "J4NDVus5omTCK+onN+a8KFUcXmP2ddc3FB/FPikrGQfIU5eJyMZ/5gu5bvp49+9pbbvx2YwO6VDMqmT+arcyQg=="),
}

def digest(path, algorithm="sha256"):
    h = hashlib.new(algorithm)
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1024*1024), b""):
            h.update(chunk)
    return h.digest()

def script(path, body):
    path.write_text('#!/bin/sh\nset -eu\ncd "$(dirname "$0")"\n' + body + '\n')
    path.chmod(0o755)

def windows_script(path, args):
    path.write_bytes(('@echo off\r\n"%~dp0Dayguild Connect.exe" '+args+'\r\nif errorlevel 1 pause\r\n').encode("ascii"))

def build(target):
    npm, triple, pin = PINS[target]
    archive = src / f"codex-{VERSION}-{npm}.tgz"
    if fetch and not archive.exists():
        url = f"https://registry.npmjs.org/@openai/codex/-/{archive.name}"
        with tempfile.TemporaryDirectory(dir=src) as cache:
            temp = Path(cache) / archive.name
            with urllib.request.urlopen(url, timeout=120) as response, temp.open("xb") as out:
                shutil.copyfileobj(response, out)
            if digest(temp, "sha512") != base64.b64decode(pin):
                raise ValueError(f"Integrity check failed for {archive.name}")
            temp.replace(archive)
    if digest(archive, "sha512") != base64.b64decode(pin):
        raise SystemExit(f"Integrity check failed for {archive.name}")
    platform, arch = target.split("-")
    mac = platform == "darwin"
    windows = platform == "windows"
    name = target + (".zip" if mac or windows else ".tar.gz")
    with tempfile.TemporaryDirectory(dir=dest) as tmp:
        tmp = Path(tmp)
        stage = tmp / "stage"
        app = stage / ("Dayguild Connect.app" if mac else "Dayguild Connect")
        bin_dir = app / "Contents/MacOS" if mac else app
        docs = app / "Contents/Resources" if mac else app
        bin_dir.mkdir(parents=True)
        docs.mkdir(parents=True, exist_ok=True)
        # Keep the upstream Windows resource layout for the sandbox helpers.
        # Extract regular files from an explicit list and never run npm scripts.
        cli = bin_dir / ("engine/bin/codex.exe" if windows else "codex")
        # The runtime resolves the code mode host beside the CLI. This is
        # required even for shell calls on models with code mode enabled.
        host = cli.with_name("codex-code-mode-host.exe" if windows else "codex-code-mode-host")
        mapping = {"bin/codex": cli, "bin/codex-code-mode-host": host}
        if windows:
            paths=["bin/codex.exe","bin/codex-code-mode-host.exe","codex-package.json","codex-path/rg.exe",
                   "codex-resources/codex-command-runner.exe","codex-resources/codex-windows-sandbox-setup.exe"]
            mapping={v:bin_dir/"engine"/v for v in paths}
        prefix = f"package/vendor/{triple}/"
        with tarfile.open(archive, "r|gz") as tg:
            for entry in tg:
                if not entry.name.startswith(prefix) or not entry.isfile():
                    continue
                path = mapping.pop(entry.name[len(prefix):],None)
                if path is None:
                    continue
                path.parent.mkdir(parents=True,exist_ok=True)
                with tg.extractfile(entry) as source, path.open("xb") as out:
                    shutil.copyfileobj(source, out)
                if not mapping:
                    break
        if mapping:
            raise ValueError(f"Missing files in {target}: {list(mapping)}")
        cli.chmod(0o755)
        host.chmod(0o755)
        env = dict(os.environ, GOOS=platform, GOARCH=arch, CGO_ENABLED="0")
        flags = "-s -w -X main.defaultOrigin=" + origin + " -X main.bundledDigest=" + digest(cli).hex() + " -X main.bundledHostDigest=" + digest(host).hex() + " -X main.bundledCodexVersion=" + VERSION
        subprocess.run(["go","build","-buildvcs=false","-trimpath","-ldflags",flags,"-o",str(bin_dir/("Dayguild Connect.exe" if windows else "dayguild-worker")),"./cmd/dayguild-worker"],cwd=ROOT,env=env,check=True)
        shutil.copyfile(ROOT/"LICENSE", docs/"LICENSE-Dayguild.txt")
        for license in ("LICENSE-Codex.txt", "LICENSE-Go.txt"):
            shutil.copyfile(HERE/license,docs/license)
        (docs/"NOTICE.txt").write_text(f"Dayguild Connect includes the unmodified OpenAI Codex CLI {VERSION} native executable and code mode host from @openai/codex. Source https://github.com/openai/codex. Apache License 2.0.\n")
        if windows:
            shutil.copyfile(HERE/"LICENSE-ripgrep.txt",docs/"LICENSE-ripgrep.txt")
            shutil.copyfile(ROOT/"vendor/golang.org/x/sys/LICENSE",docs/"LICENSE-x-sys.txt")
        elif mac:
            shutil.copyfile(ROOT/"branding/Dayguild.icns",docs/"Dayguild.icns")
            with (app/"Contents/Info.plist").open("wb") as out:
                plistlib.dump(dict(CFBundleName="Dayguild Connect",CFBundleIconFile="Dayguild.icns",CFBundleDisplayName="Dayguild Connect",CFBundleIdentifier="com.teraniq.dayguild.connect",CFBundleExecutable="dayguild-worker",CFBundleVersion=CONNECT_VERSION,CFBundleShortVersionString=CONNECT_VERSION,CFBundlePackageType="APPL",LSUIElement=True,LSMinimumSystemVersion="13.0"),out)
            runner='"./Dayguild Connect.app/Contents/MacOS/dayguild-worker"'
        else:
            runner='"./dayguild-worker"'
            shutil.copyfile(ROOT/"branding/dayguild.png",app/"dayguild.png")
            shutil.copyfile(ROOT/"branding/dayguild.png",app/".DirIcon")
            script(app/"Start Dayguild Connect", "exec "+runner)
        folder = stage if mac else app
        shutil.copyfile(ROOT/"internal/studio/README.md",folder/"Dayguild Studio.md")
        if windows:
            windows_script(folder/"Open Dayguild Studio.cmd", "studio")
        else:
            script(folder/("Open Dayguild Studio"+(".command" if mac else ".sh")), "exec "+runner+" studio")
        for action in ("enable","disable"):
            if windows:
                windows_script(folder/(action.title()+" background service.cmd"), "autostart "+action)
                continue
            script(folder/(action.title()+" background service"+(".command" if mac else ".sh")), "exec "+runner+" autostart "+action)
        docs_url = ("https://dayguild.com" if origin == "https://app.dayguild.com" else "https://dayguild.dev.teraniq.com") + "/docs/"
        (folder/"Read me.txt").write_text(
            f"Dayguild Connect for {origin}\n\nExtract the whole archive into a private, permanent folder. "
            + ("If upgrading from the previous domain, quit the old worker and link this device again. Your previous profile stays separate. " if origin == "https://app.dayguild.com" else "")
            + ("In Windows Explorer choose Extract All, then open Dayguild Connect.exe from the extracted folder. Keep the engine folder beside it. This preview is unsigned. Keep Windows security checks enabled. Use only a computer you control." if windows else
               "Open Dayguild Connect.app in Finder. This preview is not Developer ID signed or notarized. Do not bypass macOS security controls." if mac else
               "Open Start Dayguild Connect in a graphical session with xdg-open and Zenity, or run ./dayguild-worker --headless from a terminal.")
            + "\n\nSign in to your own Dayguild workspace. Compare the eight digits and approve only your own device. Approval starts a background service. Follow the separate OpenAI device login in Dayguild. By default, chat, assignments and reviews can use the apps, MCP servers, plugins and skills in your matching local Codex profile. Enabled hooks trusted by Codex can run local programs automatically and receive task context. Check these programs before pairing. Run the Connect executable with tools status to inspect access or tools paired to use only the Connect profile. Wait for active runs to finish before changing settings. Your Codex session and worker credential stay in your private home folder. Keep the computer awake for assignments.\n\nOpen Dayguild Studio in a terminal to manage local Codex sessions, permissions, extensions, projects and advanced features. Studio uses another private profile. Run login once there.\n\nPairing starts a service that stays running after logout and reboot. Wait for startup confirmation before closing the terminal. Linux needs systemd user services and lingering. macOS needs administrator approval. Windows needs permission to register a startup task. Open Disable background service to stop it. To revoke access, disconnect then unpair in Dayguild.\n"
            + "\nOptional agent execution starts off. Run the Connect executable with execution approve-for-me to allow up to four concurrent projects. This lets agents edit separate local project folders, run commands, search the web and use Codex automatic review. Dawn and independent QA consume your account allowance. Use execution status to inspect settings or execution off to disable. Wait for active runs to finish before changing settings.\n"
            + f"\nInstallation guide  {docs_url}install/\nSystem settings  {docs_url}configure/\nTroubleshooting  {docs_url}troubleshooting/\n"
            + f"\nBefore removing Connect, disable background service. Keep your private profile if you intend to reinstall.\nUninstall instructions  {docs_url}uninstall/\n")
        output = tmp/name
        if mac or windows:
            with zipfile.ZipFile(output,"w",compression=zipfile.ZIP_DEFLATED,compresslevel=1) as z:
                for file in sorted(stage.rglob("*")):
                    if file.is_file():
                        info = zipfile.ZipInfo(file.relative_to(stage).as_posix())
                        info.external_attr = (0o100755 if file.stat().st_mode & 0o111 else 0o100644) << 16
                        info.compress_type = zipfile.ZIP_DEFLATED
                        with file.open("rb") as source, z.open(info, "w") as out:
                            shutil.copyfileobj(source, out)
        else:
            def normalize(info):
                info.uid = info.gid = info.mtime = 0
                info.uname = info.gname = ""
                info.mode = 0o755 if info.isdir() or info.mode & 0o111 else 0o644
                return info
            with gzip.GzipFile(output, "wb", compresslevel=1, mtime=0) as compressed:
                with tarfile.open(fileobj=compressed, mode="w") as tg:
                    tg.add(app, arcname=app.name, filter=normalize)
        checksum = digest(output).hex()
        output.replace(dest/name)
        (dest/(name+".sha256")).write_text(checksum+"  "+name+"\n")
        (dest/(name+".version")).write_text(CONNECT_VERSION+" "+checksum+"\n")
        print(name,checksum,flush=True)

if __name__=="__main__":
    origin=os.getenv("DAYGUILD_RELEASE_ORIGIN","https://app.dayguild.com")
    if origin not in ("https://app.dev.teraniq.com","https://app.dayguild.com"):
        raise ValueError("Choose a known Dayguild deployment")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fetch", action="store_true", help="Download missing archives from npm")
    parser.add_argument("cache", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("targets", nargs="*", help=", ".join(PINS))
    args = parser.parse_args()
    targets = args.targets or list(PINS)
    if set(targets) - PINS.keys() or len(set(targets)) != len(targets):
        parser.error("Choose distinct targets from " + ", ".join(PINS))
    src = args.cache.resolve()
    dest = args.output.resolve()
    fetch = args.fetch
    if fetch:
        src.mkdir(exist_ok=True, parents=True)
    dest.mkdir(exist_ok=True, parents=True)
    with ThreadPoolExecutor(2) as pool:
        list(pool.map(build, targets))
