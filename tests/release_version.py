import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from version import product_version, version


class ReleaseVersion(unittest.TestCase):
    def test_bumps(self):
        for part, expected in zip(("major", "minor", "patch"), ("2.0.0", "1.3.0", "1.2.4")):
            self.assertEqual(version("1.2.3", bump=part), expected)

    def test_tags(self):
        for tag in ("v1.2.3", "v1.2.3-rc.1", "v1.2.3-alpha-2.0"):
            self.assertEqual(version("1.2.3", tag), tag[1:])
        for tag in ("1.2.3", "v1.2.4", "v1.2.3-", "v1.2.3-a..b", "v1.2.3-01", "v1.2.3+x", "v1.2.3-" + "a" * 123):
            with self.assertRaises(ValueError, msg=tag):
                version("1.2.3", tag)

    def test_product_version(self):
        core = product_version('package core\nvar Version = "0.9.0-dev"\n')
        self.assertEqual(version(core, tag="v0.9.0-rc.1"), "0.9.0-rc.1")
        with self.assertRaises(ValueError):
            version(core, tag="v2.1.0")

    def test_numeric_limits(self):
        for core in ("01.2.3", "1.2", "1.2.1000000000"):
            with self.assertRaises(ValueError):
                version(core)
        with self.assertRaises(ValueError):
            version("1.2.999999999", bump="patch")


unittest.main()
