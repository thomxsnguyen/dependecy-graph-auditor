# Public deployment

This deployment is an anonymous, shared demo: visitors can submit on-demand npm
scans and public repository analyses without signing in. Reports and queue views
are shared, not private accounts. Anonymous users cannot cancel/retry/replay work,
create recurring watches, or submit controlled failure/demo jobs. Local development
retains those operator features.

Need a hosting account or domain first? Follow [first cloud setup](hosting-setup.md).

## Requirements

Use a Linux host with Docker Engine and the Docker Compose plugin, Git, and OpenSSL.
The configured service memory limits total about 2.5 GiB; leave additional memory
for the OS and image builds. This is a small public demo, not a high-volume service
or an availability guarantee.

A public hostname must point to the host's public IP through DNS. Allow inbound
TCP 80/443 (and optionally UDP 443); do not expose PostgreSQL or API ports. Caddy
obtains and renews certificates for the hostname and redirects HTTP to HTTPS.
Its [automatic HTTPS requirements](https://caddyserver.com/docs/automatic-https)
include correct DNS and reachable challenge ports. No certificate was issued
against a real domain during local verification.

## First deployment

On the host:

```sh
git clone https://github.com/thomxsnguyen/dependecy-graph-auditor.git
cd dependecy-graph-auditor
./deploy/setup.sh demo.yourdomain.com
./deploy/manage.sh up
./deploy/manage.sh status
```

Replace `demo.yourdomain.com` with your actual hostname. Setup creates a random
PostgreSQL password and `.deploy/production.env`; neither is committed or printed.
Setup is repeatable: it preserves credentials and optional settings, and updates
the address/ports to the requested hostname. It does not replace database data.

Only the gateway publishes host ports. PostgreSQL, migrations, API, two independent
workers and frontend communicate on the private Compose network. A dedicated
`riskengine-public` project and volumes keep development databases separate.
Readiness waits for migrated tables and a fresh worker heartbeat; worker health
checks query their own persisted heartbeat. Long-running services restart after
process failure or a host reboot. Health checks report failures; Docker restart
policies do not automatically restart a merely unhealthy process.

Compose startup uses healthy/completed dependency conditions, as documented in
[Docker's startup-order guide](https://docs.docker.com/compose/how-tos/startup-order/).
The migration executable serializes migrators, applies each file transactionally,
and records its checksum. Subsequent deploys skip applied files and reject changed
migration history. Add a new SQL migration rather than editing an applied one.

Open your HTTPS URL. In the npm form, enter **express** and **4.18.2**, or use the
example-fill button, then select Analyze package. The other dashboard is under
`/operations`. New visitors require no password.

## Updating

```sh
./deploy/manage.sh backup
git pull --ff-only
./deploy/manage.sh up
```

The helper builds before stopping the running application, then stops consumers,
applies migrations and waits for healthy replacements. Expect a brief maintenance
window during replacement; this is not zero-downtime deployment. Accepted jobs and
reports remain in the database volume. If a migration fails, inspect logs and fix
or revert the code before restarting; do not delete the database volume.

On a host reboot, start Docker and let `unless-stopped` restart the running services.
After an intentional `./deploy/manage.sh stop`, use `up` to start them again.

## Limits and predictable failures

Defaults in `compose.production.yml` are:

- Five submissions per client IP per minute, plus a database-serialized maximum
  of 20 unfinished analyses across API replicas. A concurrent admission may ask a
  visitor to retry briefly. Per-IP counters are local to the API process.
- The frontend proxy also bounds API request bursts to 20 requests/second per IP.
- At most 1000 crawl jobs per scan or repository root. Excess expansion is recorded
  as an explicit incomplete/failed result instead of growing indefinitely.
- Five-minute persisted traversal budget; independent source collection has a
  two-minute budget and four bounded workers. Repository job handlers also have a
  two-minute execution budget. Budgets and source failures do not become safe scores.
- Three bounded retries for transient registry/OSV HTTP failures, honoring short
  Retry-After waits. Long waits remain explicit errors or durable crawl retries.
- Bounded metadata response sizes, query/lock/connect timeouts, rotated container
  logs and explicit service memory limits.

Unknown release-history coverage is common for young or infrequently released
packages. A partial report is a supported outcome, with known evidence retained;
it does not mean the server broke. npm, OSV and GitHub can be unavailable or throttle
requests. Public GitHub repository work benefits from a narrowly scoped GitHub token
if the operator chooses to supply one through host environment configuration. Use
a token that grants no private-repository access. Public workers also verify
repository visibility before reading manifests and reject unknown/private visibility.

`TRUST_PROXY_HEADERS=true` is safe here because the API is private and the gateway
sets the client address. Do not expose that API container directly to the internet.
The production stack always uses live sources; a leftover development DATA_MODE
setting cannot switch the public site to synthetic packages.
No private repository tokens or per-user private data should be submitted to the
shared public demo.

## Checks and troubleshooting

```sh
./deploy/manage.sh status
./deploy/manage.sh logs
curl -f https://demo.yourdomain.com/ready
# Optional: Python 3 verifies the page and API through the actual gateway.
python3 deploy/smoke.py https://demo.yourdomain.com --scan
```

`/health` checks the API process; `/ready` checks its database/schema and worker
freshness. Worker freshness allows 30 seconds for a missed heartbeat. Point an
external uptime monitor at `/ready` to receive alerts using your chosen service.

- **503 / starting:** inspect the migration and worker logs; startup may still be
  progressing. A database or all-worker outage temporarily rejects new submissions.
- **429:** respect Retry-After; the queue/rate budget is doing its job.
- **Certificate error:** check hostname/DNS, public ports and gateway logs.
- **Partial report:** inspect its coverage notes before retrying a scan.
- **API replacement:** frontend DNS resolves the API service again every few
  seconds; restarting the API does not require manually changing its address.

For a local production-stack check without public DNS:

```sh
./deploy/setup.sh --local
./deploy/manage.sh up
python3 deploy/smoke.py http://localhost:9080 --scan
```

Local mode is HTTP for testing; it does not verify public TLS. Setup updates the
address/ports but preserves database credentials and records. Use a fresh checkout
for an independent test; rerun setup with your real hostname before hosting publicly.

## Backups and restore

```sh
./deploy/manage.sh backup
```

This writes an atomic custom-format `pg_dump` under `.deploy/backups/` with private
host permissions. Schedule this command with the host's scheduler and copy backups
off the server; a local file is not an off-site backup. Keep `.deploy/secrets/`
securely backed up as well. Do not commit or print those files.

To validate a backup without overwriting the running database, restore into a
separate database inside PostgreSQL (replace the filename):

```sh
DC='docker compose --env-file .deploy/production.env -f compose.production.yml'
$DC exec -T postgres createdb -U riskengine restore_check
$DC exec -T postgres pg_restore -U riskengine -d restore_check --exit-on-error < .deploy/backups/YOUR_BACKUP.dump
$DC exec -T postgres psql -U riskengine -d restore_check -c 'SELECT count(*) FROM scans'
```

A production restore should be performed during maintenance: stop API/workers,
restore to a new database, verify counts/report retrieval, then deliberately switch
the application connection. The deploy helper never silently replaces an existing
database and never runs `down -v`.

## Verification record

The isolated local production stack was tested with cold startup, anonymous live
Express analysis, blocked administrative mutations, migration re-runs, worker and
database/API restarts, report persistence, and backup restoration into a separate
database. Public TLS still requires the real hosting domain. Browser visual QA
was unavailable; production builds and DOM interaction tests cover the public UI.
