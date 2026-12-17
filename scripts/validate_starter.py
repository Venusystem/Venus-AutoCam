"""Checks package metadata, SQLite migration and logical simulated camera configuration."""
import json,sqlite3,subprocess,sys,tempfile
from pathlib import Path
root=Path(__file__).resolve().parent.parent
profiles=json.loads((root/'metadata/profiles.json').read_text())
assert len({p['id'] for p in profiles})==len(profiles)
for p in profiles:
    assert len({c['id'] for c in p['checks']})==len(p['checks'])
    for c in p['checks']:
        assert all(c[k]>0 for k in ('interval_seconds','timeout_seconds','failure_threshold','recovery_threshold'))
        if not p['id'].startswith('simulator') and c['type'] in ('hikvision-channel-status','hikvision-disk-health','recording-search','onvif'):
            assert not c['enabled']
with tempfile.TemporaryDirectory() as temp:
    path=Path(temp)/'sim.json'
    subprocess.run([sys.executable,'scripts/generate-sim-config.py','--cameras','64','--output',str(path)],cwd=root,check=True)
    cfg=json.loads(path.read_text())
    assert len(cfg['devices'])==65
    assert len({d['id'] for d in cfg['devices']})==65
    assert all(d['profile'] in {p['id'] for p in profiles} for d in cfg['devices'])
    conn=sqlite3.connect(Path(temp)/'edge.db')
    schema=(root/'internal/edge/migrations/001_initial.sql').read_text()
    conn.executescript(schema);conn.executescript(schema)
    conn.execute("INSERT INTO outbox(payload) VALUES ('{}')")
    seq=conn.execute('SELECT seq FROM outbox').fetchone()[0]
    conn.execute('DELETE FROM outbox')
    conn.execute("INSERT INTO outbox(payload) VALUES ('{}')")
    assert conn.execute('SELECT seq FROM outbox').fetchone()[0]>seq
    conn.commit();conn.close()
for name in ('web/package.json','web/tsconfig.json','agent.example.json'):
    json.loads((root/name).read_text())
print('PASS: profile constraints, 65-device config generation, SQLite migration/replay sequence, JSON parsing')
