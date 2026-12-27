"""Use the Connect-compatible numeric version as the Dayguild release core."""
import argparse
from pathlib import Path
import re

FILE = Path(__file__).resolve().parents[1] / "internal/codex/connect.version"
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


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--tag")
    mode.add_argument("--bump", choices=["major", "minor", "patch"])
    args = parser.parse_args()
    try:
        result = version(FILE.read_text().strip(), args.tag, args.bump)
    except ValueError as error:
        parser.error(str(error))
    if args.bump:
        FILE.write_text(result + "\n")
    print(result)
