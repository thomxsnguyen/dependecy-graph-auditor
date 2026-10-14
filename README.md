# Distributed Job Queue Service

Runs background jobs across multiple workers and tracks their progress in a
React dashboard. Built to demonstrate reliable job processing with Go and
PostgreSQL, using repository dependency audits as a practical example.

## How it works

```text
Dashboard → Go API → PostgreSQL queue → Workers → Results
```

The API saves jobs, workers claim and process them, and the dashboard shows
progress and results. Failed jobs retry automatically; exhausted jobs go to a
dead-letter queue for review or replay.

## Run

Start Docker Desktop, then run from the project root:

```bash
cp -n .env.example .env
docker compose up --build
```

This starts the database, migrations, API, two workers, and dashboard.

- Dashboard: [localhost:3000](http://localhost:3000)
- API: [localhost:8080](http://localhost:8080)

Submit a sample job and watch it finish in the dashboard:

```bash
curl http://localhost:8080/api/jobs \
  -H 'Content-Type: application/json' \
  -d '{"type":"demo","payload":{"durationMs":1000},"maxAttempts":3}'
```

Stop with `Ctrl+C`, then `docker compose down`. Saved jobs persist.

More details: [architecture](docs/mvp/architecture.md) · [demo guide](docs/mvp/demo.md).
