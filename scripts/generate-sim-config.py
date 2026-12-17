"""Generate 64+ logical devices against a loopback simulator, not real cameras."""
import argparse,json
from pathlib import Path
p=argparse.ArgumentParser()
p.add_argument("--cameras",type=int,default=64)
p.add_argument("--output",default="agent.local.json")
a=p.parse_args()
if not 1<=a.cameras<=512:p.error("cameras must be 1..512")
cfg=json.loads(Path("agent.example.json").read_text())
cfg["devices"]=[cfg["devices"][0]]+[{"id":f"cam-{i:03d}","name":f"Simulator camera {i:03d}","kind":"camera","parent_id":"nvr-01","profile":"simulator","address":"127.0.0.1"} for i in range(1,a.cameras+1)]
out=Path(a.output)
with out.open("x") as f:json.dump(cfg,f,indent=2)
print(f"Wrote {out}: {a.cameras} logical cameras + 1 NVR")
