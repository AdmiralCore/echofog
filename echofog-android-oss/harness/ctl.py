#!/usr/bin/env python3
"""Host side of the test harness (harness/java). Test tooling, not a part of the app.

    adb install -r build/harness.apk
    python ctl.py up                      # start the instrumentation and forward its socket
    python ctl.py call self               # one named command of the binding
    python ctl.py call chat_send '{"ref":{"kind":"dm","id":"..."},"text":"hi"}'
    python ctl.py join                    # join by the entry line of the links file
    python ctl.py dial <card>             # a session with the node of a signed card (base64)
    python ctl.py seal-vector             # a clean install holds the public RESTORE-ID-1 phrase
    python ctl.py down

What it prints is masked: no addresses, links or keys. The links file (E2E_LINKS, by default
~/Downloads/echofog-links.txt) is only read, and its entry line goes to the device and nowhere else.
"""
import json
import os
import re
import socket
import subprocess
import sys
import time

ADB = os.environ.get("ADB", r"D:\android\sdk\platform-tools\adb.exe")
PORT = int(os.environ.get("EF_HARNESS_PORT", "47801"))
# the test vector of pkg/node/restore_identity_test.go: public, nobody's account
VECTOR = " ".join(["abandon"] * 11 + ["about"])


def adb(*args):
    return subprocess.run([ADB, *args], capture_output=True, text=True, check=True).stdout


def mask(text):
    text = re.sub(r"(echofog://[a-z]+/?|fog[a-z0-9]*:)[^\s\"\\]+", r"\1<link>", text)
    text = re.sub(r"(reality2-[a-z]+|noise3|ws2)://[^\s\"\\]+", r"\1://<entry>", text)
    text = re.sub(r"\b(\d{1,3}\.){3}\d{1,3}\b", "<ip>", text)
    return re.sub(r"[A-Za-z0-9_+/=-]{80,}", "<long>", text)


def ask(request, timeout=70):
    with socket.create_connection(("127.0.0.1", PORT), timeout=timeout) as s:
        s.sendall((json.dumps(request) + "\n").encode())
        data = b""
        while not data.endswith(b"\n"):
            chunk = s.recv(65536)
            if not chunk:
                break
            data += chunk
    if not data:
        raise ConnectionError("the harness gave no answer")
    return json.loads(data)


def call(cmd, args="{}"):
    return ask({"op": "call", "cmd": cmd, "args": args})


def entry_line():
    path = os.environ.get("E2E_LINKS") or os.path.expanduser("~/Downloads/echofog-links.txt")
    with open(path, encoding="utf-8") as f:
        for line in f:
            if line.strip().startswith("reality2-quic://"):
                return line.strip()
    raise SystemExit("the links file has no reality2-quic entry line")


def up():
    adb("shell", "am", "instrument", "org.echofog.harness/.Harness")
    adb("forward", f"tcp:{PORT}", "localabstract:echofog.harness")
    for _ in range(60):
        try:
            ask({"op": "none"}, timeout=3)
            return print("harness up")
        except (OSError, ValueError):
            time.sleep(0.5)
    raise SystemExit("the harness does not answer")


def main(argv):
    # the core's texts are Russian; a Windows console is not UTF-8 by itself
    sys.stdout.reconfigure(encoding="utf-8")
    if not argv:
        raise SystemExit(__doc__)
    op, rest = argv[0], argv[1:]
    if op == "up":
        return up()
    if op == "down":
        try:
            ask({"op": "quit"}, timeout=10)
        except (OSError, ValueError):
            pass
        return print("harness down")
    if op == "call":
        answer = call(rest[0], rest[1] if len(rest) > 1 else "{}")
    elif op == "join":
        answer = call("entry_join", json.dumps({"entry": entry_line()}))
    elif op == "dial":
        answer = ask({"op": "dial", "card": rest[0]})
    elif op == "seal-vector":
        answer = ask({"op": "seal", "phrase": VECTOR})
    else:
        raise SystemExit(__doc__)
    print(mask(json.dumps(answer, ensure_ascii=False)))
    return 0 if answer.get("ok") else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]) or 0)
