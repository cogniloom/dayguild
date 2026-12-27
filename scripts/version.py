"""Read and bump the Dayguild server version independently of Connect."""
import argparse
from pathlib import Path
import re

FILE = Path(__file__).resolve().parents[1] / "internal/core/version.go"
NUMBER = r"(?:0|[1-9][0-9]{0,8})"
IDENT = r"(?:0|[1-9][0-9]*|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"


def version(core, tag=None, bump=None):
    if not re.fullmatch(rf"{NUMBER}\.{NUMBER}\.{NUMBER}", core):
        raise ValueError(f"Invalid release core: {core}")
    if tag is not None:
        if not re.fullmatch(rf"v{re.escape(core)}(?:-{IDENT}(?:\.{IDENT})*)?", tag):
            raise ValueError(f"Expected v{core} with optional SemVer prerelease")
        if len(tag[1:]) > 128:
            raise ValueError("Version exceeds the Docker tag limit")
        return tag[1:]
    if bump:
        parts = list(map(int, core.split(".")))
        index = ("major", "minor", "patch").index(bump)
        parts[index] += 1
        parts[index + 1:] = [0] * (2 - index)
        return version(".".join(map(str, parts)))
    return core


def product_version(source):
    match = re.search(r'^var Version = "([0-9.]+)-dev"$', source, re.MULTILINE)
    if not match:
        raise ValueError("Expected Dayguild X.Y.Z-dev in internal/core/version.go")
    return version(match[1])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--tag")
    mode.add_argument("--bump", choices=["major", "minor", "patch"])
    mode.add_argument("--development", action="store_true")
    args = parser.parse_args()
    source = FILE.read_text()
    try:
        core = product_version(source)
        result = version(core, args.tag, args.bump)
    except ValueError as error:
        parser.error(str(error))
    if args.bump:
        FILE.write_text(source.replace(f'var Version = "{core}-dev"', f'var Version = "{result}-dev"'))
    if args.development:
        result += "-dev"
    print(result)
