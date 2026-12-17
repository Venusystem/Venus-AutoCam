# Seven-day parallel implementation plan
Goal: a hardware-validated pilot, not guaranteed production in seven calendar days. Assign six independent workstreams with shared model/API contracts and merge daily.

| Day | A Core/data | B Hikvision/ONVIF | C Monitoring | D Frontend | E Notifications | F DevOps/QA |
|---|---|---|---|---|---|---|
| 1 | Resolve deps; migrations, API contract, tenancy | Inventory actual model/firmware and network | Verify thresholds, scheduler | Build dashboard and inspect real data | Test generic gateway contract | CI Go/React/Windows cross-build |
| 2 | Registration, agent credentials and revoke | Digest auth and TLS verification | Test 64 simulated checks | Device/site config modal | SMTP test + SMS adapter | DB integration + installer sandbox |
| 3 | Durable sync replay, lifecycle | Actual NVR channel parsing; capability probes | Correlation and independent path checks | Incidents, acknowledgement | Dedupe, provider receipts | Network loss/restart fault injection |
| 4 | RBAC/RLS and audit | Storage and recording query validation | Decoded RTSP with secure credentials | Policies, maintenance | Escalation and rate limits | 64+ actual camera benchmark |
| 5 | Retention, backup/restore | ONVIF discovery/media; model matrix | Monitoring timestamps, queue saturation | Delivery and reports view | Recovery/downtime, reminders | Package Windows installer, TLS |
| 6 | Fix integration defects | Repeat with firmware variants | 72h soak starts when pilot stable | Accessibility and responsive QA | Provider retry failure injection | Installer upgrade/rollback |
| 7 | Review release gates | Document supported models | Review ongoing soak | Pilot walkthrough | Verify test recipients | Go/no-go; continue soak if required |

Start with A/B/C/F on Day 1 and keep D/E using agreed fixtures. Each agent owns its directories; changes to model/event types require coordinated review. Do not declare production until hardware test, 72-hour soak, tenant isolation, credential protection, real SMS/email, upgrade/restore and signed artifact gates pass. Seven days may be insufficient for real-device soak and validation.
