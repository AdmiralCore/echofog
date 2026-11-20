# Stream-load stand

Finds software problems in stream transport under load: frame drops, freezes, latency growth, leaks, races.
Every node is a real v2 node (`efv2 streamload`: `node.Runtime` + `app.Calls` + the call manager) in its
own Docker container; nothing of the product path is bypassed. The product is not changed by the stand, and
the lab (`testbed/`) is neither used nor changed (only its local Docker image is the base of the node image).

## What it needs

- WSL Ubuntu as root with a working Docker (Docker Desktop on Windows is not used), `tc` (iproute2) in the base image.
- The local image `echofog-testbed:latest` (Alpine with `tc`); nothing is pulled from the network.
- Go in WSL (`/opt/gosdk/go/bin`), Python 3, and `ffmpeg` only to make new traces.
- The heavy lock `heavy.lock` of the task board (process v4), taken with the word `стенд` in its line:
  `tools/lock.sh take heavy "<who> <task> стенд"` (`SL_NOLOCKCHECK=1` skips the check).
- Run alone: one run per machine; the load of the host is written to `host.csv` so a slow stand can be told apart.

## One command

```bash
tools/streamload/run.sh selfcheck                  # the stand against known cases; do this first
tools/streamload/run.sh small --minutes 5 --repeat 3
tools/streamload/run.sh net-1to3-1080p60-loss2     # one cell
tools/streamload/run.sh k2-1to3-1440p144-clean --minutes 3 --repeat 2   # 2K 144 fps, one streamer, three viewers
tools/streamload/run.sh all --minutes 5 --repeat 3
```

`run.sh` builds `efv2` for linux/amd64 into `$SL_BIN`, builds the node image, then runs `slrun.py`, which holds
the scenario list (`build_scenarios`), so a cell id is the name in that list. Variables: `SL_OUT` (default
`/mnt/d/tmp/streamload/runs`), `SL_TRACES` (default `/mnt/d/tmp/streamload/traces`), `SL_BIN`, `SL_LOCKS`, `SL_NOBUILD=1`.
`SL_MTU` is the size of the bot's RTP packet; the default is the application's own.

## Long runs: results are kept, resume, invalid runs

Every repeat is written to `$SL_OUT/<run>/results/<cell>.rep<N>.json` right after it ends (temp file, fsync, rename:
a power cut leaves the old file or the new one, never half). The file is the judged result plus the key `<cell>/rep<N>`.
`summary.md` / `summary.json` are rebuilt after every repeat.

```bash
tools/streamload/run.sh all --minutes 3 --repeat 3 --run-id nightA           # name the run
# power cut, reboot, a noisy neighbour ...
tools/streamload/run.sh all --minutes 3 --repeat 3 --run-id nightA --resume  # same arguments + --resume
```

`--resume` needs `--run-id`. It skips every repeat that is done, valid and of the same `--minutes`, and runs the rest
(cut off, never started, or invalid). Use the same cell list and `--repeat`.

**Invalid runs.** During the measured window the stand samples the host CPU every 5 s into `pressure.csv` of the repeat:
`/proc/pressure/cpu`, line `some avg10` (percent of time some task waited for a CPU; present in the WSL2 kernel, checked on
6.18). If the file is missing, the fallback is the host CPU busy % from `/proc/stat`. Two samples in a row over the limit
make the repeat **invalid**: colour `invalid`, neither green nor red, not counted as a repeat, listed under "Invalid" in
`summary.md` with the colour it would have had, and run again by `--resume`. One spike does not count. Samples outside
the window (start-up, tear-down) are ignored. A run with no pressure data at all stays valid and says `no pressure data`.

| Flag | Default | Why |
|---|---|---|
| `--psi-max` | 30 | `some avg10` is a 10 s average. The stand's own 4 to 10 containers on 12 cores raise it a little (a calm run is expected under 10), a neighbour that takes the cores (go test, build, race) pushes it well past 50. 30 leaves room for the stand and cuts real noise; tune it from `cpu_pressure_peak` in `results/*.json` and `pressure.csv` of good and bad runs (not measured yet: no real run was made for this task) |
| `--busy-max` | 90 | fallback only: host busy % includes the stand's own load, so the limit is high |

Unit tests of this logic (no Docker, no stand): `cd tools/streamload && python3 -m unittest test_slresume`.



`$SL_OUT/<run>/summary.md` and `summary.json`; per cell `<cell>/rep<k>/out/` holds, for each node, `<node>.log` (JSON),
`<node>.metrics.jsonl` (once a second), `<node>.summary.json`, `<node>.snap-*` (profiles and the last 30 s of logs on an
anomaly) and `host.csv`.

Per viewer and stream (`streamload_viewer.go`):

| Metric | Meaning |
|---|---|
| `fps_median`, `fps_mean`, `fps_min` | frames completed per second, after the first frame |
| `interval_p50/p95/p99_ms` | gap between consecutive frames; `intervals_over_2x`, `intervals_over_4x`: gaps longer than 2 or 4 nominal intervals (hitches at a high frame rate) |
| `freezes`, `freeze_total_ms`, `freeze_max_ms`, `freeze_events` | gaps over 200 ms, with start time |
| `latency_p50/p95/p99_ms` | send time to completed frame, from a stamp (SEI) in every frame |
| `packets_missing_after_recovery` | RTP holes left after retransmission (layers cut on purpose are not counted) |
| `damaged_frames`, `frames_missing_in_span`, `frames_without_stamp` | frames that came out broken, never completed, or without a stamp |
| `time_to_first_frame_ms`, `timeline_frames_per_sec` | start time and frames per second as a series |

The streamer's `metrics.jsonl` has `send_kbps` against `preset_kbps`: the judge marks a streamer yellow when its median
rate is under half of what the link allows (frames shrink with the rate, so fps alone hides it). The judge also
checks goroutine and memory growth over a run and that no more units are delivered than were sent.

## Parts

| File | What |
|---|---|
| `cmd/efv2/streamload.go` | the bot: joins a group call, streamer / viewer / speaker, churn, switching |
| `cmd/efv2/streamload_media.go` | trace file, synthetic access units of the real encoder's frame sizes, RTP packetizer with the layer mark, the capture's pacer |
| `cmd/efv2/streamload_viewer.go` | frames, fps, intervals, freezes, latency, gaps per stream |
| `cmd/efv2/streamload_obs.go` | JSON log, pprof, metrics, snapshots on an anomaly |
| `slresume.py`, `test_slresume.py` | per-repeat results, `--resume`, host CPU pressure verdict; its unit tests |
| `slrun.py` | scenarios, Docker + tc netem orchestration, the judge (thresholds fixed in code) |
| `Dockerfile`, `run.sh` | the node image and the entry point |

`efv2 streamload` and `efv2 streamload-trace` are subcommands of the `efv2` binary; they build on every platform.

## Carriers

Every cell runs over noise3 unless its id says otherwise. `car-<suite>-1to3-1080p60-<net>` (suites `reality2-quic`,
`reality2-tcp`, `ws2`) starts the nodes with `efv2 streamload --suite <suite>`: the node file gets the cover name
`cover.lab:443` and a one-page site, the certificate is the node's own self-signed one, and nothing leaves the stand.
`ws2` is not usable here: its listener is plain HTTP meant to sit behind a CDN, so the stand would need a TLS
terminator in front of it (the dial ends with "first record does not look like a TLS handshake").

## Traces

`ffmpeg ... -f h264` (libx264, 60 s: 45 s of moving test picture with noise, 15 s static) and
`efv2 streamload-trace --in clip.h264 --out x.trace.json --fps N`, put into `$SL_TRACES` as
`<name>.trace.json` (names in `QUAL` in `slrun.py`, e.g. `1440p144-k2`). The bitrates are the product's own presets
(1080p30 7, 1080p60 12, 1440p60 20, 1440p144 38, 4K60 35 Mbit/s). The trace is played in real time, looped; every
frame carries its number and send time (SEI) for latency. Traces and the `real-1440p144` trace (frame sizes of a live
capture) are not in the repository.

## Judge

Fixed before any result was read; see `judge_rep` in `slrun.py`. A cell is the worst of its viewers; a case with no
set bar (loss over 2 %) can only be yellow. On a clean link: fps median under 98 % of nominal, any freeze over 200 ms,
latency p95 over 150 ms are red; more than 6 frame-interval hitches a minute is yellow. With mild loss the bars are 95 %
fps, one freeze a minute, 400 ms latency. `selfcheck` runs the stand against a clean 1 to 1 (must be green) and a slow
viewer (must be red), so a green or red result is trusted only after it.

## Not in this directory

The red repro tests (`internal/services/call/streamload_repro_test.go`, `internal/v2/carrier/noise3/streamload_repro_test.go`)
and the capture's cadence probe (`nativecap`) stay in the research branch `v2-stream-load-1`: they are not part of the tool.
