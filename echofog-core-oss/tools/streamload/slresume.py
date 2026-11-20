"""Resume and host-pressure logic of the stream-load stand (pure Python, no Docker; tested by test_slresume.py).

- every repeat of every cell is written to <run>/results/<cell>.rep<N>.json at once (temp file + rename);
- --resume skips repeats that are done and valid and runs the rest;
- the host CPU pressure is sampled during the measured window; a run under sustained pressure is "invalid":
  neither green nor red, not counted as a repeat, run again by --resume.
"""
import json, os, re, time

PSI_PATH = "/proc/pressure/cpu"
STAT_PATH = "/proc/stat"
SUSTAINED = 2        # this many samples in a row over the threshold make the run invalid (one spike does not)
MAX_GAP = 15.0       # seconds between samples that still count as "in a row" (sampling is every 5 s)


def _rname(cid, rep):
    return f"{cid}.rep{rep}.json"


def save_result(root, cid, rep, res):
    """Atomic: a power cut leaves either the old file or the new one, never half."""
    d = f"{root}/results"
    os.makedirs(d, exist_ok=True)
    res = dict(res, key=f"{cid}/rep{rep}", cell=cid, rep=rep)
    tmp = f"{d}/.{_rname(cid, rep)}.tmp"
    with open(tmp, "w") as f:
        json.dump(res, f, indent=1)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, f"{d}/{_rname(cid, rep)}")


def load_results(root):
    """{(cell, rep): result}; torn, stray or unreadable files are ignored."""
    out = {}
    d = f"{root}/results"
    if not os.path.isdir(d):
        return out
    for n in sorted(os.listdir(d)):
        if not n.endswith(".json") or n.startswith("."):
            continue
        try:
            with open(f"{d}/{n}") as f:
                r = json.load(f)
            out[(r["cell"], int(r["rep"]))] = r
        except (ValueError, KeyError, OSError):
            continue
    return out


def pending(done, cid, reps, minutes, resume):
    """Repeat numbers still to run. Done = valid result of the same duration; invalid ones are run again."""
    if not resume:
        return list(range(1, reps + 1))
    out = []
    for rep in range(1, reps + 1):
        r = done.get((cid, rep))
        if r is None or r.get("color") == "invalid" or r.get("minutes") != minutes:
            out.append(rep)
    return out


def mark_invalid(res, why):
    return dict(res, judged_color=res.get("color"), color="invalid", invalid_reason=why)


def parse_psi_some_avg10(text):
    m = re.search(r"^some .*?avg10=([0-9.]+)", text or "", re.M)
    return float(m.group(1)) if m else None


def _read_file(path):
    try:
        with open(path) as f:
            return f.read()
    except OSError:
        return None


class PressureSampler:
    """One sample = (time, kind, percent). kind "psi": /proc/pressure/cpu "some avg10"; fallback "busy":
    host CPU busy % since the previous call, from /proc/stat. None when neither is readable (or the first busy call)."""

    def __init__(self, read=_read_file, clock=time.time):
        self.read, self.clock, self.prev = read, clock, None

    def sample(self):
        v = parse_psi_some_avg10(self.read(PSI_PATH))
        if v is not None:
            return (self.clock(), "psi", v)
        txt = self.read(STAT_PATH)
        if not txt:
            return None
        f = [int(x) for x in txt.split("\n", 1)[0].split()[1:]]
        total, idle = sum(f[:8]), f[3] + (f[4] if len(f) > 4 else 0)
        prev, self.prev = self.prev, (total, idle)
        if prev is None or total <= prev[0]:
            return None
        return (self.clock(), "busy", 100.0 * (1 - (idle - prev[1]) / (total - prev[0])))


def pressure_verdict(samples, t0, t1, psi_max, busy_max):
    """(valid, why, peak). Only samples with t0 <= t <= t1 count. Invalid when SUSTAINED consecutive samples
    (no more than MAX_GAP apart) are over the threshold of their kind."""
    inwin = [s for s in samples if t0 <= s[0] <= t1]
    if not inwin:
        return True, "no pressure data", None
    peak = max(s[2] for s in inwin)
    run, last = 0, None
    for t, kind, v in inwin:
        over = v > (psi_max if kind == "psi" else busy_max)
        if over and last is not None and run and t - last <= MAX_GAP:
            run += 1
        else:
            run = 1 if over else 0
        last = t if over else None
        if run >= SUSTAINED:
            lim = psi_max if kind == "psi" else busy_max
            return False, f"host CPU {kind} {v:.0f} > {lim:.0f} for {SUSTAINED}+ samples (peak {peak:.0f})", peak
    return True, "", peak
