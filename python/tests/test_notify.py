import os
import stat
import subprocess
import tempfile
import time
import unittest
from pathlib import Path
from unittest import mock

import boopp

FAKE_BINARY = Path("fake-boopp")


def _completed(stdout: bytes = b"", returncode: int = 0, stderr: bytes = b""):
    return subprocess.CompletedProcess(
        args=["fake"], returncode=returncode, stdout=stdout, stderr=stderr
    )


class MockedRunCase(unittest.TestCase):
    """Patches the binary lookup and subprocess.run; no process is spawned."""

    def setUp(self):
        locate = mock.patch.object(boopp, "_locate_binary", return_value=FAKE_BINARY)
        locate.start()
        self.addCleanup(locate.stop)

    def patch_run(self, **kwargs):
        patcher = mock.patch.object(boopp.subprocess, "run", **kwargs)
        run = patcher.start()
        self.addCleanup(patcher.stop)
        return run

    def argv(self, run) -> list:
        run.assert_called_once()
        return run.call_args.args[0]

    def args_after_binary(self, run) -> list:
        argv = self.argv(run)
        self.assertEqual(argv[0], str(FAKE_BINARY))
        return argv[1:]


class StatusTests(MockedRunCase):
    def test_missing_binary(self):
        run = self.patch_run()
        with mock.patch.object(boopp, "_locate_binary", return_value=None):
            r = boopp.notify("t", "m")
        self.assertEqual(r.status, "failed")
        self.assertTrue(r.reason)
        run.assert_not_called()

    def test_timeout(self):
        self.patch_run(side_effect=subprocess.TimeoutExpired(cmd=["x"], timeout=3.0))
        self.assertEqual(boopp.notify("t", "m"), boopp.Result("failed", "timeout"))

    def test_oserror(self):
        self.patch_run(side_effect=OSError("boom"))
        self.assertEqual(boopp.notify("t", "m").status, "failed")

    def test_malformed(self):
        self.patch_run(return_value=_completed(b"not json\n"))
        self.assertEqual(boopp.notify("t", "m").status, "failed")

    def test_empty(self):
        self.patch_run(return_value=_completed(b""))
        self.assertEqual(boopp.notify("t", "m").status, "failed")

    def test_oversized(self):
        out = b'{"status":"shown","reason":"' + b"x" * 10000 + b'"}\n'
        self.patch_run(return_value=_completed(out))
        self.assertEqual(boopp.notify("t", "m").status, "failed")

    def test_missing_status_and_unknown_status(self):
        run = self.patch_run(return_value=_completed(b'{"reason":"x"}\n'))
        self.assertEqual(boopp.notify("t", "m").status, "failed")
        run.return_value = _completed(b'{"status":"weird"}\n')
        self.assertEqual(boopp.notify("t", "m").status, "failed")

    def test_shown(self):
        self.patch_run(return_value=_completed(b'{"status":"shown"}\n'))
        self.assertEqual(boopp.notify("t", "m"), boopp.Result("shown", ""))

    def test_unsupported_nonzero_exit(self):
        self.patch_run(
            return_value=_completed(b'{"status":"unsupported","reason":"x"}\n', 2)
        )
        self.assertEqual(boopp.notify("t", "m"), boopp.Result("unsupported", "x"))

    def test_failed(self):
        self.patch_run(
            return_value=_completed(b'{"status":"failed","reason":"y"}\n', 1)
        )
        self.assertEqual(boopp.notify("t", "m"), boopp.Result("failed", "y"))

    def test_shown_json_not_trusted_from_exit_code(self):
        self.patch_run(return_value=_completed(b'{"status":"shown"}\n', 1))
        self.assertEqual(boopp.notify("t", "m").status, "shown")

    def test_never_raises(self):
        with mock.patch.object(boopp, "_locate_binary", side_effect=RuntimeError("x")):
            self.assertEqual(boopp.notify("t", "m").status, "failed")

    def test_lone_surrogate_encode_error(self):
        self.patch_run(
            side_effect=UnicodeEncodeError("utf-8", "\ud800", 0, 1, "surrogates")
        )
        self.assertEqual(boopp.notify("\ud800", "m").status, "failed")


class ArgvTests(MockedRunCase):
    def setUp(self):
        super().setUp()
        self.run = self.patch_run(return_value=_completed(b'{"status":"shown"}\n'))

    def test_truncation(self):
        r = boopp.notify("a" * 10000, "é" * 100000, "n" * 5000)
        self.assertEqual(r.status, "shown")
        self.assertEqual(self.args_after_binary(self.run), [
            "--title", "a" * 99 + "…",
            "--message", "é" * 499 + "…",
            "--app-name", "n" * 49 + "…",
        ])

    def test_exact_limit_kept_whole(self):
        boopp.notify("a" * 100, "b" * 500, "c" * 50)
        self.assertEqual(self.args_after_binary(self.run), [
            "--title", "a" * 100, "--message", "b" * 500, "--app-name", "c" * 50,
        ])

    def test_rune_boundary(self):
        boopp.notify("😀" * 200, "漢" * 600)
        self.assertEqual(self.args_after_binary(self.run), [
            "--title", "😀" * 99 + "…", "--message", "漢" * 499 + "…",
        ])

    def test_no_app_name_flag_when_none(self):
        boopp.notify("t", "m")
        self.assertEqual(
            self.args_after_binary(self.run), ["--title", "t", "--message", "m"]
        )

    def test_hostile_shell_metacharacters_unchanged(self):
        t = "it's \"q\" $(id) `id` ;|& \\ 😀 漢字"
        m = "$(rm -rf /) `x` ' \" ; | & line2 مرحبا"
        a = "--title $(x)"
        boopp.notify(t, m, a)
        self.assertEqual(
            self.args_after_binary(self.run),
            ["--title", t, "--message", m, "--app-name", a],
        )

    def test_controls_and_bidi_sanitised(self):
        boopp.notify("a\n\r\tb‮RTL", "x\nline2")
        self.assertEqual(
            self.args_after_binary(self.run),
            ["--title", "a   bRTL", "--message", "x line2"],
        )

    def test_101_controls_title_is_empty_not_ellipsis(self):
        boopp.notify("\x01" * 101, "m")
        self.assertEqual(self.args_after_binary(self.run), [
            "--title", "", "--message", "m",
        ])

    def test_all_control_title_passes_empty(self):
        boopp.notify("\x00\x07\x1b\x7f\x85", "m")
        self.assertEqual(self.args_after_binary(self.run)[:2], ["--title", ""])

    def test_nul_removed(self):
        boopp.notify("a\x00b", "c\x00d", "e\x00f")
        self.assertEqual(self.args_after_binary(self.run), [
            "--title", "ab", "--message", "cd", "--app-name", "ef",
        ])

    def test_controls_removed_before_truncation(self):
        boopp.notify("a" * 100 + "\x01" * 50, "m")
        self.assertEqual(self.args_after_binary(self.run)[1], "a" * 100)

    def test_lone_surrogate_does_not_crash_sanitise(self):
        boopp.notify("\ud800" * 150, "m")
        self.assertEqual(
            self.args_after_binary(self.run)[1], "\ud800" * 99 + "…"
        )

    def test_shared_vectors_match_go_sanitize(self):
        # Vectors with the result of notify/sanitize.go Sanitize(s, limit).
        vectors = [
            ("plain", 100, "plain"),
            ("a\nb\rc\td", 100, "a b c d"),
            ("a\x00b\x1f\x7f\x80\x9fc", 100, "abc"),
            ("x‪‫‬‭‮⁦⁧⁨⁩y", 100, "xy"),
            (" ‏ keep", 100, " ‏ keep"),
            ("\x01" * 101, 100, ""),
            ("$(id) `id` ';|&\\\"", 100, "$(id) `id` ';|&\\\""),
            ("😀" * 101, 100, "😀" * 99 + "…"),
            ("漢" * 100, 100, "漢" * 100),
            ("a" * 100 + "\x00" * 5 + "b", 100, "a" * 99 + "…"),
        ]
        for text, limit, want in vectors:
            with self.subTest(text=text[:20], limit=limit):
                self.assertEqual(boopp._sanitize(text, limit), want)

    def test_list_argv_no_shell(self):
        boopp.notify("t", "m")
        self.assertIsInstance(self.argv(self.run), list)
        self.assertFalse(self.run.call_args.kwargs.get("shell", False))
        self.assertEqual(self.run.call_args.kwargs["timeout"], 3.0)


class NoOverrideTests(unittest.TestCase):
    def test_real_locate_without_binary(self):
        # No binary is bundled in the source tree.
        with mock.patch.object(boopp.subprocess, "run") as run:
            r = boopp.notify("t", "m")
        self.assertEqual(r.status, "failed")
        run.assert_not_called()

    def test_env_and_path_ignored(self):
        with tempfile.TemporaryDirectory() as tmp:
            evil = Path(tmp) / "boopp"
            env = {"BOOPP_BINARY": str(evil), "PATH": tmp}
            with mock.patch.dict(os.environ, env), mock.patch.object(
                boopp.subprocess, "run"
            ) as run:
                self.assertIsNone(boopp._locate_binary())
                r = boopp.notify("t", "m")
        self.assertEqual(r.status, "failed")
        run.assert_not_called()

    def test_source_has_no_shell(self):
        src = Path(boopp.__file__).read_text()
        for bad in ("shell=True", "sh -c", "os.system", "BOOPP_BINARY", "environ"):
            self.assertNotIn(bad, src)


@unittest.skipIf(os.name == "nt", "real hanging fake binary is a POSIX shell script")
class RealHangTests(unittest.TestCase):
    def test_hang_times_out(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "boopp"
            path.write_text("#!/bin/sh\nexec sleep 30\n")
            path.chmod(path.stat().st_mode | stat.S_IEXEC)
            with mock.patch.object(boopp, "_locate_binary", return_value=path):
                start = time.monotonic()
                r = boopp.notify("t", "m")
                elapsed = time.monotonic() - start
        self.assertLessEqual(elapsed, 3.5)
        self.assertEqual(r, boopp.Result("failed", "timeout"))


if __name__ == "__main__":
    unittest.main()
