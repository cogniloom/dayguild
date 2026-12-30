"""Capture release checks before deployment and hand the matching receipt to QA.

Use a trusted build directory containing only the selected evidence. Manifest
paths never select a command, destination, credential, or network endpoint.
"""
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def encode(obj):
    return (json.dumps(obj, sort_keys=True, indent=2) + "\n").encode()


def utc():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def regular(path):
    require(path.is_file() and path.absolute() == path.resolve(), "Use a regular file without symbolic links")
    return path.read_bytes()


def safe_name(name):
    parts = name.split("/")
    require(all(re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9._-]*", p) for p in parts), "Invalid evidence path")
    require(name != "manifest.json", "Reserved evidence name")
    return name


def capture(directory, revision, image, ci, files):
    require(re.fullmatch("[0-9a-f]{40}", revision) and re.fullmatch("sha256:[0-9a-f]{64}", image),
            "Use the full tested Git revision and image digest")
    require(re.fullmatch(r"https://github.com/[\w.-]+/[\w.-]+/actions/runs/[1-9][0-9]*", ci),
            "Use the verified CI run URL")
    require(files, "Select the test and CI receipts")
    directory.mkdir(mode=0o700, parents=True, exist_ok=False)
    hashes = {}
    for file in files:
        name = safe_name(file.name)
        require(name not in hashes and name not in ("capture.json", "deployment.json"), "Duplicate receipt")
        data = regular(file)
        require(data, "Empty test receipt")
        (directory / name).write_bytes(data)
        hashes[name] = digest(data)
    snapshot = encode(dict(revision=revision, image=image, CI=ci, checkedUTC=utc(), sha256=hashes))
    (directory / "capture.json").write_bytes(snapshot)
    return digest(snapshot)


def verify(directory, receipt):
    raw = regular(directory / "capture.json")
    before = json.loads(raw)
    require(receipt["capture"] == digest(raw), "Deployment used a different test capture")
    require(receipt["image"] == before["image"] and receipt["revision"] == before["revision"],
            "Deployed revision or image differs from the checked release")
    require(receipt["healthy"] is True, "Missing health confirmation")
    checked = dt.datetime.fromisoformat(before["checkedUTC"])
    deployed = dt.datetime.fromisoformat(receipt["deployedUTC"].replace("Z", "+00:00"))
    require(checked < deployed <= dt.datetime.now(dt.timezone.utc), "Tests must precede deployment")
    require(before["sha256"], "Missing checks")
    for name, expected in before["sha256"].items():
        require(digest(regular(directory / safe_name(name))) == expected, "Captured evidence changed")
    return before


def stage(workspace, issue, version, directory, receipt_path, extras):
    require(re.fullmatch("[A-Z][A-Z0-9_]{0,30}-[0-9]{1,14}", issue) and version > 0, "Invalid issue or version")
    receipt = json.loads(regular(receipt_path))
    before = verify(directory, receipt)
    contents = {"release/capture.json": regular(directory / "capture.json"), "release/deployment.json": encode(receipt)}
    for name, expected in before["sha256"].items():
        data = regular(directory / name)
        require(digest(data) == expected, "Changed test data")
        contents["release/" + name] = data
    # Extra files are an explicit selection by the release integration.
    for name, path in extras:
        require(safe_name(name) not in contents, "Duplicate file")
        contents[name] = regular(path)
    require(digest(contents["release/capture.json"]) == receipt["capture"], "Capture changed")
    manifest = encode(dict(issue=issue, recordVersion=version, revision=before["revision"],
                           image=before["image"], CI=before["CI"], deployment=receipt["deployment"],
                           sha256={k: digest(v) for k, v in contents.items()}))
    require(len(manifest) <= 1 << 20, "Manifest too large")
    contents["manifest.json"] = manifest
    parent = workspace.absolute()
    require(parent.resolve() == parent and parent.is_dir(), "Use the assigned workspace")
    for part in (".dayguild-evidence", issue):
        parent /= part
        parent.mkdir(mode=0o700, exist_ok=True)
        require(parent.resolve() == parent and parent.is_dir(), "Unsafe evidence location")
    dest = parent / digest(manifest)
    if not dest.exists():
        with tempfile.TemporaryDirectory(dir=parent) as tmp:
            new = Path(tmp) / "bundle"
            for name, data in contents.items():
                target = new / name
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(data)
            require(not dest.is_symlink(), "Unsafe destination")
            new.rename(dest)
    require(dest.resolve() == dest, "Unsafe bundle")
    require(all(not p.is_symlink() and (p.is_dir() or p.relative_to(dest).as_posix() in contents)
                for p in dest.rglob("*")), "Unexpected evidence")
    for name, data in contents.items():
        require(regular(dest / name) == data, "Stored file differs from staged evidence")
    return dest / "manifest.json"


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    capture_cmd = commands.add_parser("capture")
    capture_cmd.add_argument("directory", type=Path)
    capture_cmd.add_argument("revision")
    capture_cmd.add_argument("image")
    capture_cmd.add_argument("ci")
    capture_cmd.add_argument("files", nargs="+", type=Path)
    finish = commands.add_parser("stage")
    finish.add_argument("directory", type=Path)
    finish.add_argument("receipt", type=Path)
    finish.add_argument("workspace", type=Path)
    finish.add_argument("issue")
    finish.add_argument("version", type=int)
    finish.add_argument("--file", nargs=2, action="append", default=[], metavar=("NAME", "FILE"))
    finish.add_argument("--submit", action="store_true", help="Request one delegated independent check via Connect")
    args = parser.parse_args()
    if args.action == "capture":
        print(capture(args.directory, args.revision, args.image, args.ci, args.files))
        return
    path = stage(args.workspace, args.issue, args.version, args.directory, args.receipt,
                 [(name, Path(file)) for name, file in args.file])
    print("Manifest SHA-256", path.parent.name, flush=True)
    if args.submit:
        subprocess.run(["dayguild", "execution", "verify", args.issue, str(args.version), str(path)], check=True)


if __name__ == "__main__":
    main()
