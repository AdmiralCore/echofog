"""Unit tests of the stand's resume / host-pressure logic. No Docker, no stand run: python3 -m unittest test_slresume"""
import json, os, tempfile, unittest

import slresume as R


class Atomic(unittest.TestCase):
    def test_write_then_load(self):
        with tempfile.TemporaryDirectory() as root:
            R.save_result(root, "cellA", 2, dict(color="green", minutes=3.0))
            got = R.load_results(root)
            self.assertEqual(got[("cellA", 2)]["color"], "green")
            self.assertEqual(got[("cellA", 2)]["key"], "cellA/rep2")
            self.assertEqual(os.listdir(f"{root}/results"), ["cellA.rep2.json"])  # no temp file left

    def test_torn_or_stray_files_ignored(self):
        with tempfile.TemporaryDirectory() as root:
            os.makedirs(f"{root}/results")
            open(f"{root}/results/x.rep1.json", "w").write('{"color": "gre')  # power cut mid-write
            open(f"{root}/results/y.rep1.json.tmp", "w").write("{}")
            R.save_result(root, "z", 1, dict(color="red", minutes=3.0))
            self.assertEqual(list(R.load_results(root)), [("z", 1)])

    def test_overwrite_replaces(self):
        with tempfile.TemporaryDirectory() as root:
            R.save_result(root, "c", 1, dict(color="invalid", minutes=3.0))
            R.save_result(root, "c", 1, dict(color="green", minutes=3.0))
            self.assertEqual(R.load_results(root)[("c", 1)]["color"], "green")


class Pending(unittest.TestCase):
    def res(self, color, minutes=3.0):
        return dict(color=color, minutes=minutes)

    def test_fresh_run_everything_pending(self):
        self.assertEqual(R.pending({}, "c", 3, 3.0, resume=False), [1, 2, 3])

    def test_resume_skips_done_valid(self):
        done = {("c", 1): self.res("green"), ("c", 2): self.res("red")}
        self.assertEqual(R.pending(done, "c", 3, 3.0, resume=True), [3])

    def test_resume_reruns_invalid(self):
        done = {("c", 1): self.res("green"), ("c", 2): self.res("invalid")}
        self.assertEqual(R.pending(done, "c", 3, 3.0, resume=True), [2, 3])

    def test_resume_reruns_other_duration(self):
        done = {("c", 1): self.res("green", 5.0)}
        self.assertEqual(R.pending(done, "c", 2, 3.0, resume=True), [1, 2])

    def test_without_resume_done_is_not_skipped(self):
        done = {("c", 1): self.res("green")}
        self.assertEqual(R.pending(done, "c", 2, 3.0, resume=False), [1, 2])

    def test_all_done_nothing_pending(self):
        done = {("c", i): self.res("yellow") for i in (1, 2, 3)}
        self.assertEqual(R.pending(done, "c", 3, 3.0, resume=True), [])


class Psi(unittest.TestCase):
    TXT = "some avg10=12.50 avg60=3.00 avg300=1.00 total=1\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n"

    def test_parse(self):
        self.assertEqual(R.parse_psi_some_avg10(self.TXT), 12.5)

    def test_parse_garbage(self):
        self.assertIsNone(R.parse_psi_some_avg10(""))
        self.assertIsNone(R.parse_psi_some_avg10("full avg10=1.0\n"))

    def test_sample_uses_psi_when_present(self):
        s = R.PressureSampler(read=lambda p: self.TXT if p == "/proc/pressure/cpu" else None, clock=lambda: 100.0)
        self.assertEqual(s.sample(), (100.0, "psi", 12.5))

    def test_sample_falls_back_to_busy(self):
        stats = iter(["cpu 100 0 100 800 0 0 0 0 0 0\n", "cpu 150 0 150 900 0 0 0 0 0 0\n"])  # busy 100 of 200
        s = R.PressureSampler(read=lambda p: next(stats) if p == "/proc/stat" else None, clock=lambda: 5.0)
        self.assertIsNone(s.sample())  # first reading has no delta yet
        self.assertEqual(s.sample(), (5.0, "busy", 50.0))

    def test_sample_nothing_available(self):
        s = R.PressureSampler(read=lambda p: None, clock=lambda: 1.0)
        self.assertIsNone(s.sample())


class Verdict(unittest.TestCase):
    def v(self, samples, **kw):
        return R.pressure_verdict(samples, 10.0, 100.0, psi_max=30.0, busy_max=90.0, **kw)

    def test_calm_host_valid(self):
        ok, why, peak = self.v([(t, "psi", 5.0) for t in range(10, 100, 5)])
        self.assertTrue(ok); self.assertEqual(peak, 5.0)

    def test_single_spike_valid(self):
        s = [(10, "psi", 5.0), (15, "psi", 80.0), (20, "psi", 5.0), (25, "psi", 5.0)]
        self.assertTrue(self.v(s)[0])

    def test_sustained_pressure_invalid(self):
        s = [(10, "psi", 5.0), (15, "psi", 40.0), (20, "psi", 55.0), (25, "psi", 5.0)]
        ok, why, peak = self.v(s)
        self.assertFalse(ok); self.assertIn("psi", why); self.assertEqual(peak, 55.0)

    def test_outside_window_ignored(self):
        s = [(1, "psi", 90.0), (2, "psi", 90.0), (50, "psi", 1.0), (150, "psi", 90.0), (151, "psi", 90.0)]
        self.assertTrue(self.v(s)[0])

    def test_busy_fallback_uses_own_threshold(self):
        s = [(20, "busy", 70.0), (25, "busy", 70.0), (30, "busy", 70.0)]
        self.assertTrue(self.v(s)[0])  # 70 < 90
        s = [(20, "busy", 95.0), (25, "busy", 97.0)]
        self.assertFalse(self.v(s)[0])

    def test_no_samples_is_valid_but_says_so(self):
        ok, why, peak = self.v([])
        self.assertTrue(ok); self.assertIn("no pressure data", why); self.assertIsNone(peak)

    def test_gap_resets_streak(self):
        s = [(20, "psi", 50.0), (60, "psi", 5.0), (90, "psi", 50.0)]
        self.assertTrue(self.v(s)[0])


class Apply(unittest.TestCase):
    def test_invalid_keeps_judged_colour(self):
        r = R.mark_invalid(dict(color="red"), "psi 55")
        self.assertEqual(r["color"], "invalid"); self.assertEqual(r["judged_color"], "red")
        self.assertEqual(r["invalid_reason"], "psi 55")


if __name__ == "__main__":
    unittest.main()
