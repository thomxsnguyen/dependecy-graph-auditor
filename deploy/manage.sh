#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
config=${DEPLOY_ENV_FILE:-.deploy/production.env}
project=${DEPLOY_PROJECT:-riskengine-public}
if [ ! -f "$config" ]; then printf '%s\n' 'Run ./deploy/setup.sh with your domain first.'; exit 1; fi
compose() { docker compose --project-name "$project" --env-file "$config" -f compose.production.yml "$@"; }
case "${1:-}" in
  up)
    compose build
    # Updates stop consumers before migrations. Accepted work stays in PostgreSQL.
    compose stop api worker-1 worker-2 dashboard gateway
    compose up -d --wait postgres
    compose run --rm --no-deps migrate
    compose up -d --wait --wait-timeout 180 api worker-1 worker-2 dashboard gateway
    printf '%s\n' 'All long-running services are healthy. Run ./deploy/manage.sh status.'
    ;;
  status) compose ps ;;
  logs) compose logs --tail=100 -f ;;
  stop) compose stop ;;
  backup)
    mkdir -p .deploy/backups
    backup=".deploy/backups/$(date -u +%Y%m%dT%H%M%SZ).dump"
    if compose exec -T postgres sh -c 'exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$backup.tmp"; then
      mv "$backup.tmp" "$backup";chmod 600 "$backup";printf 'Backup saved to %s\n' "$backup"
    else rm -f "$backup.tmp";printf '%s\n' 'Backup failed.' >&2;exit 1;fi
    ;;
  *) printf '%s\n' 'Usage: ./deploy/manage.sh up|status|logs|stop|backup'; exit 1 ;;
esac
