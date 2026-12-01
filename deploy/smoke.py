#!/usr/bin/env python3
"""Check an existing deployment; --scan explicitly submits one live npm scan."""
import argparse
import json
import time
import urllib.error
import urllib.request

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("url", help="Deployment origin, for example https://demo.example.com")
parser.add_argument("--scan", action="store_true", help="Submit express@4.18.2 and wait for a persisted report")
parser.add_argument("--timeout", type=int, default=180)
args = parser.parse_args()
origin = args.url.rstrip("/")


def request(path, payload=None):
    body = json.dumps(payload).encode() if payload is not None else None
    req = urllib.request.Request(origin + path, data=body, headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=10) as response:
            return response.status, json.load(response)
    except urllib.error.HTTPError as error:
        return error.code, json.load(error)


status, result = request("/ready")
if status != 200:
    raise SystemExit(f"Deployment is not ready: HTTP {status}: {result}")
for path in ["/", "/operations"]:
    with urllib.request.urlopen(origin + path, timeout=10) as response:
        if response.status != 200 or b'id="root"' not in response.read():
            raise SystemExit(f"Dashboard did not load at {path}")
print("Readiness and both dashboard entry points passed.")
if args.scan:
    status, created = request("/scans", {"package": "express", "version": "4.18.2"})
    if status != 202:
        raise SystemExit(f"Scan was not accepted: HTTP {status}: {created}")
    deadline = time.monotonic() + args.timeout
    while time.monotonic() < deadline:
        status, report = request(f"/scans/{created['id']}/report")
        if status == 200:
            if report["complexity"]["unique_packages"] < 1:
                raise SystemExit("Report has no resolved packages; inspect source errors.")
            print(json.dumps({"scan_id": created["id"], "status": report["status"],
                              "packages": report["complexity"]["unique_packages"],
                              "url": origin + "/?scan=" + created["id"]}))
            print("Partial reports can be expected when release history or a source is incomplete.")
            break
        if status != 202:
            raise SystemExit(f"Report request failed: HTTP {status}: {report}")
        time.sleep(1)
    else:
        raise SystemExit(f"Still processing. Resume at {origin}/?scan={created['id']}")
