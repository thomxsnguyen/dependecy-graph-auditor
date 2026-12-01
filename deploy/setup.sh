#!/bin/sh
set -eu
cd "$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
address=${1:-}
if [ -z "$address" ]; then
  printf '%s\n' 'Usage: ./deploy/setup.sh demo.yourdomain.com' 'Local test only: ./deploy/setup.sh --local'
  exit 1
fi
if [ "$address" = '--local' ]; then
  address='http://localhost'
  http_port=9080
  https_port=9443
else
  case "$address" in *[!a-zA-Z0-9.-]*|.*|-*|*..*|*.) printf '%s\n' 'Enter a hostname without a scheme, path, port or spaces.'; exit 1;; esac
  case "$address" in *.*) ;; *) printf '%s\n' 'A public hostname is required.'; exit 1;; esac
  http_port=80
  https_port=443
fi
command -v docker >/dev/null
command -v openssl >/dev/null
docker compose version >/dev/null
umask 077
mkdir -p .deploy/secrets .deploy/backups
chmod 700 .deploy .deploy/secrets .deploy/backups
if [ ! -s .deploy/secrets/postgres_password ]; then
  openssl rand -hex 32 > .deploy/secrets/postgres_password
  # The host parent directory is private; containers mount only this file.
  chmod 444 .deploy/secrets/postgres_password
fi
temporary=$(mktemp .deploy/production.env.XXXXXX)
if [ -f .deploy/production.env ]; then
  awk '!/^(SITE_ADDRESS|HTTP_PORT|HTTPS_PORT)=/' .deploy/production.env > "$temporary"
fi
printf 'SITE_ADDRESS=%s\nHTTP_PORT=%s\nHTTPS_PORT=%s\n' "$address" "$http_port" "$https_port" >> "$temporary"
mv "$temporary" .deploy/production.env
printf '%s\n' 'Deployment configuration is ready. Secrets were not printed.' 'Next: ./deploy/manage.sh up'
