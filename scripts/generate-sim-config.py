"""Generate an agent config with many logical devices against a loopback
simulator (never real cameras).

Example:
    python scripts/generate-sim-config.py --cameras 256 --nvrs 4 --output agent.local.json

Cameras are spread evenly across the NVRs (parent_id), so stopping the
simulator exercises the "parent NVR unavailable" path as well.
"""
import argparse
import json
from pathlib import Path


def parse_args():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--cameras", type=int, default=64, help="number of logical cameras (1..512)")
    parser.add_argument("--nvrs", type=int, default=1, help="number of logical NVRs (1..64)")
    parser.add_argument("--template", default="agent.example.json", help="config to copy settings from")
    parser.add_argument("--output", default="agent.local.json", help="file to write")
    parser.add_argument("--force", action="store_true", help="overwrite an existing output file")
    args = parser.parse_args()
    if not 1 <= args.cameras <= 512:
        parser.error("cameras must be 1..512")
    if not 1 <= args.nvrs <= 64:
        parser.error("nvrs must be 1..64")
    return args


def build_devices(cameras, nvrs):
    devices = []
    for n in range(1, nvrs + 1):
        devices.append({
            "id": f"nvr-{n:02d}",
            "name": f"Simulator NVR {n:02d}",
            "kind": "nvr",
            "profile": "simulator",
            "address": "127.0.0.1",
        })
    for i in range(1, cameras + 1):
        parent = (i - 1) % nvrs + 1
        devices.append({
            "id": f"cam-{i:03d}",
            "name": f"Simulator camera {i:03d}",
            "kind": "camera",
            "parent_id": f"nvr-{parent:02d}",
            "profile": "simulator",
            "address": "127.0.0.1",
        })
    return devices


def main():
    args = parse_args()
    config = json.loads(Path(args.template).read_text())
    config["devices"] = build_devices(args.cameras, args.nvrs)
    out = Path(args.output)
    mode = "w" if args.force else "x"
    with out.open(mode) as f:
        json.dump(config, f, indent=2)
        f.write("\n")
    print(f"Wrote {out}: {args.cameras} logical cameras + {args.nvrs} NVR(s)")


if __name__ == "__main__":
    main()
