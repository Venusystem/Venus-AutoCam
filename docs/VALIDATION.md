# Validation record — 17 December 2026
This is a starter implementation, not a compiled product.

## Executed in authoring environment
- Python scripts/validate_starter.py: PASS. Validated metadata fields, disabled unimplemented checks, 64 unique logical cameras plus 1 NVR config, SQLite DDL replay and monotonic sequence after deletion, JSON parsing.
- Python PyYAML safe_load: PASS for Compose, CI workflow and OpenAPI syntax. This is not Docker or OpenAPI semantic validation.
- npm install --offline --ignore-scripts: FAILED (ENOTCACHED, @types/react not cached). No frontend build or browser rendering verified.
- Go compiler/gofmt and Docker unavailable in authoring environment. The executable named go is not the Go language toolchain. Go tests, Go syntax/build, Windows cross-compile, PostgreSQL DDL/test, containers and installer remain unverified.

## Supplied but not run
- Threshold and unsupported classification unit tests.
- TCP reachability and ISAPI mock HTTP/auth response tests.
- 64-task video-concurrency test (simulated runner, not real video).
- SQLite atomic state/outbox test.
- PostgreSQL tenant isolation and duplicate ingestion integration test.
- CI workflow resolves dependencies, tests/vets Go, cross-builds Windows and builds React.

## Required pilot tests
1. Resolve and lock dependencies; gofmt all Go source; compile and run CI, fix failures.
2. Verify installer on supported clean Windows host, correct ACLs, recovery, reboot and upgrade.
3. Test each Hikvision model/firmware with authorized read-only credentials, device capabilities, secure RTSP video, recording and HDD verification.
4. Disconnect individual camera and then NVR; check incident correlation, deferred notifications, recovery duration and no spurious storm.
5. Stop agent, lose internet, restart cloud; verify queued delivery, dedupe, no stale incident alerts, and heartbeat failure alert.
6. Test real SMTP and chosen SMS gateway including delivery receipts and retries.
7. Validate tenant boundaries for every operation and protect credentials. Run 72-hour soak with real 64+ cameras, record CPU, RAM, network load, probe delay and notification latency.

No real hardware, live provider, Windows installation, UI render or security audit was performed. Lockfiles are not generated. The source is intentionally delivered for engineering continuation, not field deployment.
