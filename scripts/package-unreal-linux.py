#!/usr/bin/python3 -I
"""Example trusted Linux packager. Configure the four constants before pinning."""

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile

# These locations must be managed separately from the agent's workspaces.
APPROVED = Path("/srv/review/approved")
SCRATCH = Path("/srv/review/builds")
UNREAL = Path("/opt/UnrealEngine")
GAME = "ExampleGame"
# Increase this reserve to cover the project's peak cook and shader cache.
COOK_RESERVE = 1024**3


def git(folder, *args):
    return subprocess.check_output(
        ["/usr/bin/git", "-C", folder, "-c", "core.hooksPath=/dev/null", *args],
        timeout=120,
    )


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def snapshot(commit, dest):
    """Use only the approved tree, including its materialized Git LFS assets."""
    repo = APPROVED / commit
    require(repo.is_dir() and repo.resolve() == repo, "This revision is not approved")
    require(git(repo, "rev-parse", "--verify", "HEAD").decode().strip() == commit, "Wrong revision")
    require(not git(repo, "status", "--porcelain", "--untracked-files=no"), "Dirty checkout")
    for line in git(repo, "submodule", "status", "--recursive").splitlines():
        require(line.startswith(b" "), "Missing or changed submodule")
    tracked = git(repo, "ls-files", "--cached", "--recurse-submodules", "-z").split(b"\0")
    source_size = sum((repo / os.fsdecode(raw)).lstat().st_size for raw in tracked if raw)
    require(shutil.disk_usage(dest.parent).free > source_size + COOK_RESERVE, "Insufficient build volume space")
    for raw in tracked:
        if not raw:
            continue
        rel = Path(os.fsdecode(raw))
        require(not rel.is_absolute() and ".." not in rel.parts, "Invalid source path")
        src = repo / rel
        require(src.is_file() and src.resolve() == src, "Missing or linked file")
        with src.open("rb") as stream:
            require(not stream.read(80).startswith(b"version https://git-lfs.github.com/spec/"), "Unresolved LFS pointer")
        (dest / rel).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(src, dest / rel)
    require(git(repo, "rev-parse", "--verify", "HEAD").decode().strip() == commit, "Moved checkout")
    require(not git(repo, "status", "--porcelain", "--untracked-files=no"), "Source changed while copying")


def package(commit, out):
    require(re.fullmatch(r"[a-f0-9]{40}(?:[a-f0-9]{24})?", commit), "Expected a full commit")
    require(out.is_dir() and out.resolve() == out and not any(out.iterdir()), "Expected empty output")
    require(SCRATCH.is_dir() and SCRATCH.resolve() == SCRATCH, "Private build volume is unavailable")
    version = json.loads((UNREAL / "Engine/Build/Build.version").read_text())
    engine = "Unreal Engine {MajorVersion}.{MinorVersion}.{PatchVersion}".format(**version)
    with tempfile.TemporaryDirectory(prefix="cook-", dir=SCRATCH) as private:
        temp = Path(private)
        work = temp / "project"
        snapshot(commit, work)
        project = work / (GAME + ".uproject")
        require(project.is_file(), "Missing project descriptor")
        descriptor = json.loads(project.read_text(encoding="utf-8-sig"))
        enabled = {p["Name"] for p in descriptor.get("Plugins", [])
                   if p.get("Enabled") and not p.get("Optional")
                   and "Linux" in p.get("PlatformAllowList", ["Linux"])
                   and "Linux" not in p.get("PlatformDenyList", [])}
        if enabled:
            installed = {f.stem for folder in (work / "Plugins", UNREAL / "Engine/Plugins")
                         for f in folder.rglob("*.uplugin")}
            require(enabled <= installed, "A required Linux plugin is missing")
        stage = temp / "archive"
        uat = UNREAL / "Engine/Build/BatchFiles/RunUAT.sh"
        subprocess.run(
            [uat, "BuildCookRun", f"-project={project}", "-noP4", "-unattended",
             "-platform=Linux", "-clientconfig=Development", "-build", "-cook",
             "-stage", "-nodebuginfo", "-pak", "-package", "-archive", f"-archivedirectory={stage}"],
            check=True, cwd=work, timeout=5 * 3600,
        )
        linux = stage / "Linux"
        launcher = linux / (GAME + ".sh")
        require(launcher.is_file() and os.access(launcher, os.X_OK), "Missing packaged launcher")
        # Freeze the deliverable before launching so caches and logs stay local.
        size = sum(f.stat().st_size for f in linux.rglob("*") if f.is_file() and not f.is_symlink())
        require(size < 16 * 1024**3, "Package exceeds file quota")
        require(shutil.disk_usage(out).free > size + 1024**2, "Insufficient archive space")
        archive = out / "build.zip"
        with zipfile.ZipFile(archive, "x", allowZip64=True) as output:
            for file in sorted(linux.rglob("*")):
                require(file.resolve() == file, "Linked package entry")
                if file.is_dir():
                    continue
                require(file.is_file(), "Unexpected package entry")
                rel = file.relative_to(linux)
                require(not {".git", "Saved", "Intermediate", "Source", "DerivedDataCache"}.intersection(rel.parts),
                        "Private directory in package")
                require(file.suffix.lower() not in {".pem", ".key", ".pdb", ".debug", ".log", ".uasset", ".umap"},
                        "Unexpected source, debug or private file")
                output.write(file, rel)
        require(archive.stat().st_size <= 16 * 1024**3, "Build exceeds file quota")
        # Test the actual archive from a new directory. A staged tree can
        # succeed when the delivered package misses a library or executable bit.
        require(shutil.disk_usage(temp).free > size + 1024**2, "Insufficient verification space")
        linux = temp / "playtest"
        linux.mkdir()
        with zipfile.ZipFile(archive) as built:
            for info in built.infolist():
                file = Path(built.extract(info, linux))
                file.chmod(0o700 if (info.external_attr >> 16) & 0o111 else 0o600)
        launcher = linux / (GAME + ".sh")
        log = temp / "launch.log"
        subprocess.run(
            [launcher, "-unattended", "-nosound", "-nullrhi", "-nosplash",
             "-ExecCmds=quit", f"-abslog={log}"],
            cwd=linux, check=True, timeout=180,
        )
        # Replace this with a project-specific startup assertion where possible.
        boot = log.read_text(errors="replace")
        require(re.search(r"LogLoad:.*\bTook\b.*\bLoadMap\b", boot)
                and "Fatal error:" not in boot and "Assertion failed:" not in boot,
                "No confirmed map load")
        with archive.open("rb") as src:
            digest = hashlib.file_digest(src, "sha256").hexdigest()
        report = {
            "snapshot": commit, "sha256": digest, "launched": True,
            "platform": "Linux Development", "engine": engine,
            "tests": (f"Extract the complete ZIP on Linux with executable permissions and run ./{GAME}.sh. "
                      "The extracted package loaded its map and exited cleanly in headless mode. "
                      "Graphics, audio and gameplay still need human review."),
        }
        (out / "verified.json").write_text(json.dumps(report), encoding="utf-8")


if __name__ == "__main__":
    os.umask(0o077)
    package(sys.argv[1], Path(sys.argv[2]))
