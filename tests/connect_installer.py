"""Exercise the Unix installer with a disposable home and an offline test bundle."""
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest


TEMPLATE = Path(__file__).resolve().parents[1] / "distribution" / "install.sh.in"


@unittest.skipUnless(sys.platform == "linux" and os.uname().machine in ("x86_64", "amd64")
                     and os.geteuid() != 0, "the Linux installer needs a regular x86-64 user")
class ConnectInstallerTest(unittest.TestCase):
    def test_repair_same_release(self):
        with tempfile.TemporaryDirectory(prefix="connect test ") as directory:
            home = Path(directory)
            bundle = home / "Dayguild Connect"
            bundle.mkdir()
            for program in ("dayguild-worker", "codex", "codex-code-mode-host"):
                exe = bundle / program
                if program == "dayguild-worker":
                    exe.write_text('#!/bin/sh\nset -eu\necho "$*" >> "$HOME/worker-calls"\n')
                else:
                    exe.write_text("#!/bin/sh\nexit 0\n")
                exe.chmod(0o755)
            package = home / "linux-amd64.tar.gz"
            with tarfile.open(package, "w:gz") as archive:
                archive.add(bundle, arcname=bundle.name)
            digest = hashlib.sha256(package.read_bytes()).hexdigest()
            script = TEMPLATE.read_text().replace("@LINUX@", digest)
            script = script.replace("@CMD@", "dayguild").replace("@SITE@", "https://example.test")
            download = home / "curl"
            download.write_text(
                '#!/bin/sh\nset -eu\nwhile [ "$1" != "-o" ]; do shift; done\n'
                'cp "$HOME/linux-amd64.tar.gz" "$2"\n'
            )
            download.chmod(0o755)
            env = {"HOME": directory, "PATH": directory + os.pathsep + os.defpath}
            link = home / ".local/bin/dayguild"
            calls = home / "worker-calls"
            pairing = home / ".local/share/dayguild.com/current"

            def install(success=True):
                result = subprocess.run(["bash"], env=env, input=script, text=True, capture_output=True)
                self.assertEqual(result.returncode == 0, success, result.stderr)
                return link.resolve(strict=True).with_name("codex-code-mode-host")

            first = install()
            self.assertEqual(first, install())
            self.assertFalse(calls.exists())
            pairing.parent.mkdir()
            pairing.write_text("pair-test")
            first.rename(first.with_suffix(".missing"))
            second = install()
            self.assertNotEqual(first, second)
            self.assertEqual(calls.read_text().splitlines(), ["resume"])
            self.assertTrue(os.access(second, os.X_OK))
            self.assertTrue(first.with_suffix(".missing").exists())
            second.write_text("changed")
            repaired = install()
            self.assertEqual(second.read_text(), "changed")
            self.assertEqual(repaired.read_bytes(), (bundle / repaired.name).read_bytes())
            self.assertTrue(os.access(repaired, os.X_OK))
            self.assertEqual(repaired, install())
            self.assertEqual(calls.read_text().splitlines(), ["resume"] * 3)
            package.write_bytes(b"bad download")
            self.assertEqual(repaired, install(success=False))
            self.assertEqual(calls.read_text().splitlines(), ["resume"] * 3)
            self.assertEqual(pairing.read_text(), "pair-test")


if __name__ == "__main__":
    unittest.main()
