#!/usr/bin/env python3
"""STREAM-LOAD-1 stand: scenario matrix, Docker orchestration, judge.

Run through run.sh (WSL, root). Each node is a container running `efv2 streamload`; tc netem shapes
every container's eth0 egress and, for the asymmetric viewer, the host side of its veth.
The thresholds below are FIXED before any result is read (task STREAM-LOAD-1, section 4); do not tune
them to a result: a doubtful case is recorded, not argued away.
"""
import argparse, glob, json, math, os, re, statistics, subprocess, sys, threading, time

import slresume

OUT = os.environ.get("SL_OUT", "/mnt/d/tmp/streamload/runs")
PSI_MAX = 30.0   # host CPU pressure ("some avg10", %) over which a run is invalid; set by --psi-max
BUSY_MAX = 90.0  # same for the fallback signal (host CPU busy %); set by --busy-max
TRACES = os.environ.get("SL_TRACES", "/mnt/d/tmp/streamload/traces")
IMAGE = "efv2-streamload:latest"

# name -> (trace, quality preset of the product, fps, preset kbit/s)
QUAL = {
    "1080p30": ("1080p30-k2", "1080p30", 30, 7000),
    "1080p60": ("1080p60-k2", "1080p60", 60, 12000),
    "1080p60k4": ("1080p60-k4", "1080p60", 60, 12000),
    "1440p60": ("1440p60-k2", "1440p60", 60, 20000),
    "1440p144": ("1440p144-k2", "1440p144", 144, 38000),
    "real1440p144": ("real-1440p144", "1440p144", 144, 38000),
    "2160p60": ("2160p60-k2", "2160p60", 60, 35000),
    "2160p60k4": ("2160p60-k4", "2160p60", 60, 35000),
}

# network profiles: rtt ms, jitter ms, loss %, gilbert, reorder %, mtu, rate factor (of the stream bitrate)
NET = {
    "clean": {},
    "rtt30": {"rtt": 30},
    "rtt100": {"rtt": 100},
    "jitter20": {"rtt": 30, "jitter": 20},
    "loss0.5": {"rtt": 30, "loss": 0.5},
    "loss2": {"rtt": 30, "loss": 2},
    "loss5": {"rtt": 30, "loss": 5},
    "burst": {"rtt": 30, "gilbert": True},
    "reorder1": {"rtt": 30, "reorder": 1},
    "mtu1280": {"mtu": 1280},
    "cut2s": {"cut": 2},
    "rate1.2": {"rate": 1.2},
    "rate0.8": {"rate": 0.8},
    "slowviewer": {"slow_viewer": True},
    "soak": {"rtt": 30, "loss": 0.5},
}


def sh(cmd, check=True, timeout=None):
    r = subprocess.run(cmd, shell=True, capture_output=True, text=True, timeout=timeout)
    if check and r.returncode != 0:
        raise RuntimeError(f"{cmd}\n{r.stdout}\n{r.stderr}")
    return r.stdout.strip()


# ---------------------------------------------------------------- scenarios
def cell(cid, viewers=3, qual="1080p60", net="clean", streamers=1, speakers=0, churn=None, switch=None,
         minutes=None, expect_red=(), notes="", suite="noise3"):
    return dict(id=cid, viewers=viewers, qual=qual, net=net, streamers=streamers, speakers=speakers,
                churn=churn, switch=switch, minutes=minutes, expect_red=list(expect_red), notes=notes, suite=suite)


def build_scenarios():
    S = {}

    def add(c):
        S[c["id"]] = c

    # self-check of the stand
    add(cell("self-clean-1v1", 1, "1080p60", "clean", notes="stand check: no netem, one viewer: all green"))
    add(cell("self-slowviewer", 2, "1080p60", "clean", expect_red=["v2"],
             notes="stand check: v2 reads each unit 500 ms late: the judge must turn it red"))
    # the small matrix
    for q in ("1080p60", "2160p60"):
        for n in ("clean", "loss2", "rate0.8"):
            add(cell(f"m1-1to3-{q}-{n}", 3, q, n))
    # 2K 144 fps (the user's case): clean link, one to eight viewers
    for v in (1, 3, 8):
        add(cell(f"k2-1to{v}-1440p144-clean", v, "1440p144", "clean"))
    add(cell("k2-1to3-real1440p144-clean", 3, "real1440p144", "clean"))
    # the rest of the matrix
    for v in (1, 3, 8, 16, 32):
        for q in ("1080p30", "1080p60", "1440p60", "2160p60"):
            add(cell(f"topo-1to{v}-{q}-clean", v, q, "clean"))
    for q in ("1080p60", "2160p60"):
        for n in NET:
            if n in ("clean", "soak"):
                continue
            add(cell(f"net-1to3-{q}-{n}", 3, q, n))
    for q in ("1080p60k4", "2160p60k4"):
        add(cell(f"gop4-1to3-{q}-clean", 3, q, "clean"))
    add(cell("two-streamers", 4, "1080p60", "clean", streamers=2))
    add(cell("two-streamers-4k", 4, "2160p60", "clean", streamers=2))
    add(cell("voice4-plus-stream", 3, "1080p60", "clean", speakers=4))
    add(cell("churn", 8, "1080p60", "clean", churn="10s-30s"))
    add(cell("churn-4k", 8, "2160p60", "clean", churn="10s-30s"))
    add(cell("switch", 4, "1080p60", "clean", streamers=2, switch="15s"))
    add(cell("slow-viewer-1080", 4, "1080p60", "slowviewer"))
    add(cell("slow-viewer-4k", 4, "2160p60", "slowviewer"))
    add(cell("soak-4k60", 8, "2160p60", "soak", minutes=60))
    # the carriers: the same 1 to 3 1080p60 stream over each suite (noise3 is every other cell)
    for su in ("reality2-quic", "reality2-tcp", "ws2"):
        for n in ("clean", "loss2"):
            add(cell(f"car-{su}-1to3-1080p60-{n}", 3, "1080p60", n, suite=su))
    for su in ("reality2-quic", "reality2-tcp"):
        for n in ("clean", "loss2"):
            add(cell(f"car-{su}-1to3-2160p60-{n}", 3, "2160p60", n, suite=su))
    return S


GROUPS = {
    "selfcheck": ["self-clean-1v1", "self-slowviewer"],
    "small": [f"m1-1to3-{q}-{n}" for q in ("1080p60", "2160p60") for n in ("clean", "loss2", "rate0.8")],
}


# ---------------------------------------------------------------- docker helpers
def veth_of(c):
    idx = sh(f"docker exec {c} cat /sys/class/net/eth0/iflink")
    line = sh(f"ip -o link | awk -F': ' '$1==\"{idx}\"{{print $2}}'")
    return line.split("@")[0]


def netem_args(n, kbps):
    """The tc arguments of one direction: (netem line, tbf line or None)."""
    parts = []
    d = n.get("rtt", 0) / 2
    j = n.get("jitter", 0)
    if d or j or n.get("reorder"):
        parts.append(f"delay {d:g}ms" + (f" {j:g}ms" if j else ""))
    if n.get("reorder"):
        parts.append(f"reorder {n['reorder']}% 50%")
    if n.get("gilbert"):
        parts.append("loss gemodel 1% 25% 70% 0.1%")
    elif n.get("loss"):
        parts.append(f"loss {n['loss']}%")
    tbf = None
    if n.get("rate"):
        r = int(kbps * n["rate"])
        tbf = f"rate {r}kbit burst 48kb latency 60ms"
    return " ".join(parts), tbf


def tc_set(dev_ns, dev, n, kbps, extra_rate_kbit=None, extra_delay=None):
    """Apply a profile to dev; dev_ns is a prefix like 'docker exec X' or ''."""
    ne, tbf = netem_args(n, kbps)
    if extra_delay and "delay" not in ne:
        ne = (ne + f" delay {extra_delay}ms").strip()
    if extra_rate_kbit:
        tbf = f"rate {extra_rate_kbit}kbit burst 16kb latency 100ms"
    sh(f"{dev_ns} tc qdisc del dev {dev} root 2>/dev/null; true", check=False)
    if not ne and not tbf:
        return
    if ne:
        sh(f"{dev_ns} tc qdisc add dev {dev} root handle 1: netem {ne}")
        if tbf:
            sh(f"{dev_ns} tc qdisc add dev {dev} parent 1:1 handle 10: tbf {tbf}")
    else:
        sh(f"{dev_ns} tc qdisc add dev {dev} root tbf {tbf}")


# ---------------------------------------------------------------- one run of one cell
def run_cell(cell, rep, runid, minutes, log):
    cid = cell["id"]
    d = f"{OUT}/{runid}/{cid}/rep{rep}"
    os.makedirs(f"{d}/out", exist_ok=True)
    os.makedirs(f"{d}/peers", exist_ok=True)
    trace, preset, fps, kbps = QUAL[cell["qual"]]
    n = NET[cell["net"]]
    minutes = cell["minutes"] or minutes
    names = [f"s{i+1}" for i in range(cell["streamers"])] + [f"a{i+1}" for i in range(cell["speakers"])] + \
            [f"v{i+1}" for i in range(cell["viewers"])]
    N = len(names)
    net = f"sl{runid[-6:]}{os.getpid() % 1000}"
    pre = f"{net}-"
    start_ms = int(time.time() * 1000) + 12000 + 700 * N
    dur = int(minutes * 60) + 20
    events = []
    sh(f"docker network create {net} >/dev/null")
    started = []
    try:
        watch = ",".join(f"screen_s{i+1}" for i in range(cell["streamers"]))
        for nm in names:
            role = {"s": "streamer", "a": "speaker", "v": "viewer"}[nm[0]]
            a = (f"--data /data --name {nm} --role {role} --peers-dir /w/peers --expect {N} --coordinator s1 "
                 f"--call-id sl-{cid}-{rep} --out /tmp/out --start-at {start_ms} --duration {dur}s --pprof :6060 "
                 f"--log-level info")
            if cell["suite"] != "noise3":
                a += f" --suite {cell['suite']} --listen-port {443 if cell['suite'] == 'ws2' else 7000}"
            if role == "streamer":
                a += f" --trace /traces/{trace}.trace.json --quality {preset} --stream-id screen_{nm}"
            if role == "viewer":
                a += f" --watch {watch}"
                if cell["churn"]:
                    a += f" --churn {cell['churn']}"
                if cell["switch"]:
                    a += f" --switch-every {cell['switch']}"
                if cell["net"] == "slowviewer" or (cell["expect_red"] and nm in cell["expect_red"]):
                    pass
                if cell["id"].startswith("self-slowviewer") and nm == "v2":
                    a += " --slow 500ms"
            host = ""
            if cell["suite"] == "ws2" and nm != names[0]:
                # every ws2 card names the cover by host name: it resolves to the first node (the streamer)
                host = f"--add-host cover.lab:{sh('docker inspect -f ' + chr(39) + '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' + chr(39) + f' {pre}{names[0]}')} "
            cmd = (f"docker run -d {host}--name {pre}{nm} --network {net} --cap-add NET_ADMIN --ulimit memlock=-1 -e SL_QUIET={os.environ.get('SL_QUIET', '')} -e SL_MTU={os.environ.get('SL_MTU', '')} "
                   f"-v {d}:/w -v {TRACES}:/traces:ro --entrypoint sh {IMAGE} "
                   f"-c 'mkdir -p /tmp/out; efv2 init --data /data --profile desktop >/dev/null 2>&1 && efv2 streamload {a} >/tmp/out/{nm}.stdout 2>&1; "
                   f"cp -r /tmp/out/. /w/out/'")
            sh(cmd)
            started.append(nm)
        # network profile on every node's egress; the streamer's carries the rate limit
        slow = None
        if n.get("slow_viewer"):
            slow = f"v{cell['viewers']}"
        for nm in names:
            nn = dict(n)
            if nm[0] != "s":
                nn.pop("rate", None)
            tc_set(f"docker exec {pre}{nm}", "eth0", nn, kbps)
            if n.get("mtu"):
                sh(f"docker exec {pre}{nm} ip link set dev eth0 mtu {n['mtu']}")
        if slow:
            tc_set(f"docker exec {pre}{slow}", "eth0", {}, kbps, extra_rate_kbit=1500, extra_delay=100)
            tc_set("", veth_of(f"{pre}{slow}"), {}, kbps, extra_rate_kbit=1500, extra_delay=100)
            events.append(dict(t=int(time.time() * 1000), type="slow_viewer_limit", node=slow, kbit=1500))
        # timed events
        def timeline():
            t0 = start_ms / 1000 + 25 + 0.35 * minutes * 60
            # socket buffers as the kernel grants them (skmem rb/tb of every UDP socket), once the call is up
            wait(start_ms / 1000 + 40)
            for nm in (names[0], names[1] if len(names) > 1 else names[0]):
                txt = sh(f"docker exec {pre}{nm} sh -c 'cat /proc/sys/net/core/rmem_max /proc/sys/net/core/wmem_max; ss -uamn'", check=False)
                open(f"{d}/ss-{nm}.txt", "w").write(txt)
            if n.get("cut"):
                for k in range(max(1, int(minutes * 60 // 60))):
                    tc = t0 + 40 * k
                    if tc + 3 > start_ms / 1000 + dur - 20:
                        break
                    wait(tc)
                    v = f"{pre}v1"
                    ve = veth_of(v)
                    sh(f"docker exec {v} tc qdisc replace dev eth0 root netem loss 100%", check=False)
                    sh(f"tc qdisc replace dev {ve} root netem loss 100%", check=False)
                    t_cut = int(time.time() * 1000)
                    time.sleep(n["cut"])
                    tc_set(f"docker exec {v}", "eth0", {k2: v2 for k2, v2 in n.items() if k2 == "rtt"}, kbps)
                    sh(f"tc qdisc del dev {ve} root", check=False)
                    events.append(dict(type="cut", node="v1", t0=t_cut, t1=int(time.time() * 1000)))
            if n.get("rate"):
                # limit applied at the start; release at 70 %
                events.append(dict(type="rate_on", t=start_ms, factor=n["rate"]))
                trel = start_ms / 1000 + 20 + 0.7 * minutes * 60
                wait(trel)
                tc_set(f"docker exec {pre}s1", "eth0", {}, kbps)
                events.append(dict(type="rate_off", t=int(time.time() * 1000)))

        def wait(ts):
            while time.time() < ts:
                time.sleep(0.2)
        th = threading.Thread(target=timeline, daemon=True)
        th.start()
        stats = threading.Thread(target=stats_loop, args=(pre, names, d, start_ms / 1000 + dur + 30), daemon=True)
        stats.start()
        psi = []
        threading.Thread(target=pressure_loop, args=(psi, d, start_ms / 1000 + dur + 1), daemon=True).start()
        # wait for the summaries
        end = start_ms / 1000 + dur + 90
        while time.time() < end:
            if all(os.path.exists(f"{d}/out/{nm}.summary.json") for nm in names if nm[0] != "a" or True):
                break
            if not sh(f"docker ps -q --filter name={pre}", check=False):
                break
            time.sleep(2)
        time.sleep(2)
        for nm in names:  # keep a node's own stdout/stderr and docker logs
            sh(f"docker logs {pre}{nm} > {d}/out/{nm}.docker.log 2>&1", check=False)
        for e in events:
            pass
        json.dump(events, open(f"{d}/events.json", "w"))
    finally:
        for nm in started:
            sh(f"docker rm -f -v {pre}{nm} >/dev/null 2>&1", check=False)
        sh(f"docker network rm {net} >/dev/null 2>&1", check=False)
    res = judge_rep(cell, d, minutes, preset, fps, kbps, events)
    res["minutes"] = minutes
    ok, why, peak = slresume.pressure_verdict(psi, start_ms / 1000, start_ms / 1000 + dur, PSI_MAX, BUSY_MAX)
    res["cpu_pressure_peak"] = peak
    if not ok:
        res = slresume.mark_invalid(res, why)
    elif why:
        res["pressure_note"] = why
    return res


def pressure_loop(samples, d, until):
    """Host CPU pressure every 5 s into `samples` and pressure.csv (psi: some avg10; busy: host CPU % fallback)."""
    sp = slresume.PressureSampler()
    with open(f"{d}/pressure.csv", "w") as f:
        f.write("t,kind,percent\n")
        while time.time() < until:
            s = sp.sample()
            if s:
                samples.append(s)
                f.write(f"{int(s[0])},{s[1]},{s[2]:.1f}\n")
                f.flush()
            time.sleep(5)


def stats_loop(pre, names, d, until):
    with open(f"{d}/host.csv", "w") as f:
        f.write("t,load1,docker_cpu_total_pct,docker_mem_mib\n")
        while time.time() < until:
            try:
                load = open("/proc/loadavg").read().split()[0]
                out = sh(f"docker stats --no-stream --format '{{{{.CPUPerc}}}} {{{{.MemUsage}}}}' $(docker ps -q --filter name={pre})", check=False, timeout=30)
                cpu = mem = 0.0
                for ln in out.splitlines():
                    p = ln.split()
                    if len(p) >= 2:
                        cpu += float(p[0].rstrip("%"))
                        m = p[1]
                        mem += float(re.sub("[^0-9.]", "", m)) * (1024 if "GiB" in m else 1)
                f.write(f"{int(time.time())},{load},{cpu:.0f},{mem:.0f}\n")
                f.flush()
            except Exception:
                pass
            time.sleep(10)


# ---------------------------------------------------------------- judge
# Thresholds (task section 4). Colour: green / yellow / red.
def judge_rep(cell, d, minutes, preset, fps, kbps, events):
    n = NET[cell["net"]]
    sums, mets = {}, {}
    for p in glob.glob(f"{d}/out/*.summary.json"):
        s = json.load(open(p))
        sums[s["node"]] = s
    for p in glob.glob(f"{d}/out/*.metrics.jsonl"):
        nm = os.path.basename(p).split(".")[0]
        rows = []
        for ln in open(p):
            try:
                rows.append(json.loads(ln))
            except Exception:
                pass
        mets[nm] = rows
    rows, any_red, any_yellow = [], [], []
    findings = []

    def flag(node, color, why):
        findings.append(dict(node=node, color=color, why=why))

    loss = n.get("loss", 0) + (3 if n.get("gilbert") else 0)  # a burst profile counts as above 2 %
    clean = not n or set(n) <= {"mtu"}
    mild = (loss <= 2) and n.get("rtt", 0) <= 100
    viewers = [k for k in sums if sums[k]["role"] == "viewer"]
    nviewers = len(viewers)
    slow_node = f"v{cell['viewers']}" if n.get("slow_viewer") else None
    if cell["id"].startswith("self-slowviewer"):
        slow_node = "v2"
    worst = dict(fps=None, freezes=0, lat95=0, gaps=0)
    for vn in sorted(viewers):
        s = sums[vn]
        if not s.get("streams"):
            flag(vn, "red", "no frames at all")
            continue
        for st in s["streams"]:
            f_med = st["fps_median"]
            ff = st["first_frame_unix_ms"]
            warm_ms = ff + 8000
            cut_windows = [(e["t0"] - 500, e["t1"] + 8000) for e in events if e["type"] == "cut" and vn == "v1"]
            fr = [e for e in (st.get("freeze_events") or []) if e[0] >= warm_ms and not any(a <= e[0] <= b for a, b in cut_windows)]
            span_min = max((s["ended_ms"] - warm_ms) / 60000, 0.1)
            fz_per_min = len(fr) / span_min
            fz_max = max([e[1] for e in fr] + [0])
            is_slow = vn == slow_node
            sev = "yellow" if is_slow and not cell["id"].startswith("self-") else "red"
            if worst["fps"] is None or f_med < worst["fps"]:
                worst["fps"] = f_med
            worst["freezes"] += len(fr)
            worst["lat95"] = max(worst["lat95"], st["latency_p95_ms"])
            worst["gaps"] += st["packets_missing_after_recovery"]
            tag = f"{vn}/{st['stream']}"
            if is_slow and cell["id"].startswith("self-"):
                sev = "red"
            if clean and nviewers <= 8:
                if f_med < 0.98 * fps:
                    flag(tag, sev, f"fps median {f_med:.0f} < 98% of {fps}")
                if fr:
                    flag(tag, sev, f"{len(fr)} freeze(s) over 200 ms (max {fz_max} ms)")
                if st["latency_p95_ms"] > 150:
                    flag(tag, sev, f"latency p95 {st['latency_p95_ms']:.0f} ms > 150")
                # added after the first matrix, yellow only: smoothness at a high frame rate, where a freeze of 200 ms is
                # 29 frames; a gap of 2 frame intervals is a visible hitch
                o2 = st.get("intervals_over_2x", 0)
                if o2 / span_min > 6:
                    flag(tag, "yellow", f"{o2} frame intervals over 2x nominal ({o2 / span_min:.0f}/min, over 4x: {st.get('intervals_over_4x', 0)})")
            elif mild and not n.get("rate") and not n.get("cut"):
                sev2 = sev
                if f_med < 0.95 * fps:
                    flag(tag, sev2, f"fps median {f_med:.0f} < 95% of {fps}")
                if fz_per_min > 1:
                    flag(tag, sev2, f"{fz_per_min:.1f} freezes/min")
                if st["latency_p95_ms"] > 400:
                    flag(tag, sev2, f"latency p95 {st['latency_p95_ms']:.0f} ms > 400")
            elif not n.get("rate") and not n.get("cut"):
                # above 2 % loss: no fixed bar; recorded as yellow when it is clearly bad
                if f_med < 0.90 * fps:
                    flag(tag, "yellow", f"fps median {f_med:.0f} < 90% of {fps} (loss > 2%: no bar set)")
                if fz_per_min > 3:
                    flag(tag, "yellow", f"{fz_per_min:.1f} freezes/min (loss > 2%: no bar set)")
            if n.get("rate") == 0.8:
                # a freeze over 1 s; the layer step is read from the streamer below; recovery after release
                if fz_max > 1000:
                    flag(tag, "red", f"freeze {fz_max} ms under 0.8x bandwidth")
                off = [e for e in events if e["type"] == "rate_off"]
                if off:
                    t_off = off[0]["t"]
                    tl = {k: c for k, c in st["timeline_frames_per_sec"]}
                    rec = None
                    for sec in range(int(t_off / 1000), int(t_off / 1000) + 60):
                        if tl.get(sec, 0) >= 0.95 * fps:
                            rec = sec - t_off / 1000
                            break
                    if rec is None or rec > 5:
                        flag(tag, "red", f"not back to 95% fps within 5 s of lifting the limit ({'never' if rec is None else f'{rec:.0f} s'})")
            if n.get("cut") and vn == "v1":
                for e in events:
                    if e["type"] != "cut":
                        continue
                    ends = [(fe[0] + fe[1]) for fe in (st.get("freeze_events") or []) if fe[0] <= e["t1"] + 1000 and fe[0] + fe[1] >= e["t0"]]
                    if not ends:
                        continue
                    rec = (max(ends) - e["t1"]) / 1000
                    if rec > 3:
                        flag(tag, "red", f"recovery {rec:.1f} s after the link returned (> 3 s)")
            if n.get("slow_viewer") and not is_slow and f_med < 0.98 * fps:
                flag(tag, "red", f"fps {f_med:.0f} < 98% while one viewer is slow")
        # goroutine leak after the cut
    # layer / bitrate step under 0.8x
    if n.get("rate") == 0.8 and "s1" in mets:
        t_on = start_ms_of(events, mets["s1"])
        preset_kbps = kbps
        ok = False
        for m in mets["s1"]:
            if m["t"] >= t_on and m["t"] <= t_on + 25000 and m.get("send_kbps", preset_kbps) < 0.95 * preset_kbps:
                ok = True
                break
        # the limit starts with the call; the first 20 s hold the join: look for a step inside 2 s of the first stream frame
        if not ok:
            flag("s1", "red", "no bitrate/layer step in the first 25 s of a 0.8x limit")
    # any: crashes and counters
    for nm in sums:
        txt = ""
        for suf in (".docker.log", ".stdout"):
            p = f"{d}/out/{nm}{suf}"
            if os.path.exists(p):
                txt += open(p, errors="replace").read()
        if re.search(r"^panic:|fatal error:|DATA RACE|all goroutines are asleep", txt, re.M):
            flag(nm, "red", "panic / fatal error / data race in the node's output")
        s = sums[nm]
        for sid, dg in (s["counters"].get("streams") or {}).items():
            if dg["Delivered"] and "s1" in sums:
                sent = sums["s1"]["counters"].get("streams", {}).get(sid, {}).get("UnitsSent", 0)
                if sent and dg["Delivered"] > sent:
                    flag(nm, "red", f"delivered {dg['Delivered']} > sent {sent}")
    # Added after the first matrix, yellow only, no existing colour or threshold changes: a stream whose rate
    # control sits far under what the link allows still shows full fps here, because the bot's frames shrink
    # with the rate. The streamer's own send rate says it.
    for nm, rows_ in mets.items():
        if sums.get(nm, {}).get("role") != "streamer":
            continue
        ks = [r["send_kbps"] for r in rows_ if r.get("send_kbps")]
        pk = [r["preset_kbps"] for r in rows_ if r.get("preset_kbps")]
        if len(ks) < 40 or not pk:
            continue
        allowed = pk[0] * (n["rate"] if n.get("rate") and n["rate"] < 1 else 1)
        med = statistics.median(ks[len(ks) // 4:])
        if med < allowed * 0.5 and not n.get("rate"):
            flag(nm, "yellow", f"send rate median {med:.0f} kbit/s of {allowed:.0f}: under half of what the link allows")
    # goroutines and RSS growth (soak, and any run)
    res = {}
    for nm, rows_ in mets.items():
        rr = [r for r in rows_ if r.get("rss")]
        if len(rr) < 60:
            continue
        t0 = rr[0]["t"] + 60000 if minutes >= 10 else rr[0]["t"] + 25000
        after = [r for r in rr if r["t"] >= t0]
        if len(after) < 20:
            continue
        base = statistics.median([r["rss"] for r in after[:10]])
        end = statistics.median([r["rss"] for r in after[-10:]])
        gb = statistics.median([r["goroutines"] for r in after[:10]])
        ge = statistics.median([r["goroutines"] for r in after[-10:]])
        res[nm] = dict(rss_growth=end / base - 1 if base else 0, gor_growth=ge / gb - 1 if gb else 0,
                       rss_max=max(r["rss"] for r in rr), cpu_mean=statistics.mean(r["cpu_pct"] for r in rr if "cpu_pct" in r))
        if minutes >= 30:
            if res[nm]["rss_growth"] > 0.10:
                flag(nm, "red", f"RSS grew {res[nm]['rss_growth']*100:.0f}% after warm-up")
            if res[nm]["gor_growth"] > 0.10 and ge - gb > 20:
                flag(nm, "red", f"goroutines grew {gb:.0f} -> {ge:.0f}")
        elif n.get("cut"):
            if ge > gb * 1.5 and ge - gb > 20:
                flag(nm, "red", f"goroutines {gb:.0f} -> {ge:.0f} after the cut (leak?)")
    # expected reds of the stand check
    selfcheck = None
    if cell["expect_red"]:
        reds = {f["node"].split("/")[0] for f in findings if f["color"] == "red"}
        miss = [x for x in cell["expect_red"] if x not in reds]
        selfcheck = "ok" if not miss else f"STAND BROKEN: no red for {miss}"
    others = [f for f in findings if not (cell["expect_red"] and f["node"].split("/")[0] in cell["expect_red"])]
    color = "green"
    if any(f["color"] == "yellow" for f in others):
        color = "yellow"
    if any(f["color"] == "red" for f in others):
        color = "red"
    nodes_cpu = max([v["cpu_mean"] for v in res.values()] + [0])
    nodes_rss = max([v["rss_max"] for v in res.values()] + [0])
    return dict(cell=cell["id"], dir=d, color=color, selfcheck=selfcheck, findings=findings,
                fps_min=worst["fps"], src_fps=fps, freezes=worst["freezes"], lat95=worst["lat95"],
                pkt_gaps=worst["gaps"], cpu_max=nodes_cpu, rss_max_mb=nodes_rss / 1048576, nodes=len(sums),
                viewers=nviewers)


def start_ms_of(events, rows):
    for e in events:
        if e["type"] == "rate_on":
            return e["t"] + 20000
    return rows[0]["t"]


# ---------------------------------------------------------------- reports
RANK = {"green": 0, "yellow": 1, "red": 2}
ICON = {"green": "GREEN", "yellow": "YELLOW", "red": "RED"}


def write_summary(runid, results):
    root = f"{OUT}/{runid}"
    json.dump(results, open(f"{root}/summary.json", "w"), indent=1)
    by, bad = {}, []
    for r in results:
        if r["color"] == "invalid":
            bad.append(r)
        else:
            by.setdefault(r["cell"], []).append(r)
    lines = [f"# STREAM-LOAD-1 run {runid}", "",
             "| cell | reps | fps min (src) | freezes | lat p95 ms | pkts missing after recovery | CPU max % | RSS max MB | colour |",
             "|---|---|---|---|---|---|---|---|---|"]
    for cid, rs in by.items():
        c = max(rs, key=lambda r: RANK[r["color"]])["color"]
        fm = min((r["fps_min"] for r in rs if r["fps_min"] is not None), default=0)
        lines.append(f"| {cid} | {len(rs)} | {fm:.0f} ({rs[0]['src_fps']}) | {sum(r['freezes'] for r in rs)} | "
                     f"{max(r['lat95'] for r in rs):.0f} | {sum(r['pkt_gaps'] for r in rs)} | "
                     f"{max(r['cpu_max'] for r in rs):.0f} | {max(r['rss_max_mb'] for r in rs):.0f} | {ICON[c]} |")
    if bad:
        lines += ["", "## Invalid (host CPU pressure; not green, not red, not counted; --resume runs them again)", ""]
        lines += [f"- {r['cell']} rep{r['rep']}: {r['invalid_reason']} (would have been {r['judged_color']})" for r in bad]
    lines += ["", "## Reasons", ""]
    for cid, rs in by.items():
        for i, r in enumerate(rs):
            if r["selfcheck"]:
                lines.append(f"- **{cid}** rep{i+1}: stand self-check: {r['selfcheck']}")
            for f in r["findings"]:
                lines.append(f"- {cid} rep{i+1} [{f['color']}] {f['node']}: {f['why']}")
    open(f"{root}/summary.md", "w").write("\n".join(lines) + "\n")


def main():
    global PSI_MAX, BUSY_MAX
    ap = argparse.ArgumentParser()
    ap.add_argument("what", help="cell id, group (selfcheck, small) or all")
    ap.add_argument("--minutes", type=float, default=5)
    ap.add_argument("--repeat", type=int, default=3)
    ap.add_argument("--run-id", default=time.strftime("%Y%m%d-%H%M%S"))
    ap.add_argument("--judge-only", action="store_true")
    ap.add_argument("--resume", action="store_true",
                    help="continue the run --run-id: skip repeats already done and valid, run the rest (invalid ones too)")
    ap.add_argument("--psi-max", type=float, default=PSI_MAX,
                    help="host CPU pressure (/proc/pressure/cpu some avg10, %%) over which a run is invalid (default %(default)s)")
    ap.add_argument("--busy-max", type=float, default=BUSY_MAX,
                    help="same limit for the fallback signal, host CPU busy %% (default %(default)s)")
    a = ap.parse_args()
    PSI_MAX, BUSY_MAX = a.psi_max, a.busy_max
    S = build_scenarios()
    if a.what == "all":
        ids = [k for k in S if k != "soak-4k60"]
    elif a.what in GROUPS:
        ids = GROUPS[a.what]
    elif a.what in S:
        ids = [a.what]
    else:
        sys.exit(f"unknown scenario {a.what}; groups: {list(GROUPS)}; cells: {list(S)[:5]}...")
    runid = a.run_id
    if a.resume and not any(x == "--run-id" or x.startswith("--run-id=") for x in sys.argv):
        sys.exit("--resume needs --run-id of the run to continue")
    os.makedirs(f"{OUT}/{runid}", exist_ok=True)
    done = slresume.load_results(f"{OUT}/{runid}") if a.resume else {}
    results = list(done.values())
    for cid in ids:
        c = S[cid]
        reps = 1 if (c["minutes"] or 0) >= 30 else a.repeat
        mins = c["minutes"] or a.minutes
        todo = slresume.pending(done, cid, reps, mins, a.resume)
        for rep in range(1, reps + 1):
            if rep not in todo:
                print(f"{cid} rep{rep}: done, skipped", flush=True)
                continue
            results = [r for r in results if not (r["cell"] == cid and r["rep"] == rep)]
            print(f"[{time.strftime('%H:%M:%S')}] {cid} rep{rep}", flush=True)
            r = run_cell(c, rep, runid, a.minutes, print)
            r.update(cell=cid, rep=rep)
            slresume.save_result(f"{OUT}/{runid}", cid, rep, r)
            print(f"  -> {r['color']} fps_min={r['fps_min']} freezes={r['freezes']} lat95={r['lat95']:.0f} {r['selfcheck'] or ''}", flush=True)
            if r["color"] == "invalid":
                print(f"     INVALID (not counted, --resume repeats it): {r['invalid_reason']}", flush=True)
            for f in r["findings"][:6]:
                print(f"     [{f['color']}] {f['node']}: {f['why']}", flush=True)
            results.append(r)
            write_summary(runid, results)
    print(f"summary: {OUT}/{runid}/summary.md")


if __name__ == "__main__":
    main()
