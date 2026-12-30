import datetime as dt
from pathlib import Path
import runpy
import tempfile
import unittest

api = runpy.run_path(str(Path(__file__).with_name("release_evidence.py")))


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.directory = self.root / "candidate"
        self.log = self.root / "test.log"
        self.log.write_text("Test passed")
        commit, image = "a"*40, "sha256:"+"b"*64
        proof = api["capture"](self.directory, commit, image,
                               "https://github.com/example/team/actions/runs/123", [self.log])
        self.data = dict(revision=commit, image=image, deployment="https://example.test",
                         deployedUTC=api["utc"](), capture=proof, healthy=True)

    def stage(self, **args):
        path = self.root / "receipt.json"
        path.write_bytes(api["encode"]({**self.data, **args}))
        return api["stage"](self.root, "EX-001", 7, self.directory, path, [("test/result.log", self.log)])

    def test_repeat_and_tamper(self):
        path = self.stage()
        self.assertEqual(self.stage(), path)
        self.assertEqual(api["digest"](path.read_bytes()), path.parent.name)
        self.assertRaises(ValueError, self.stage, revision="e"*40)
        self.assertRaises(ValueError, self.stage, healthy=False)
        self.assertRaises(ValueError, self.stage, image="sha256:"+"c"*64)
        self.assertRaises(ValueError, self.stage, capture="d"*64)
        old = dt.datetime.now(dt.timezone.utc) - dt.timedelta(minutes=1)
        self.assertRaises(ValueError, self.stage, deployedUTC=old.isoformat())
        (self.directory / "test.log").write_text("replaced")
        self.assertRaises(ValueError, self.stage)

    def test_path_controls(self):
        for path in ("", "..", "/outside", "folder/../../other", "a\\outside", "manifest.json"):
            self.assertRaises(ValueError, api["safe_name"], path)
        (self.root / ".dayguild-evidence").symlink_to(self.directory, target_is_directory=True)
        self.assertRaises(ValueError, self.stage)


if __name__ == "__main__":
    unittest.main()
