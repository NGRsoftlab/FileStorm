#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
if [ -e .env ]; then
  printf '%s\n' '.env already exists; preserve its tokens and edit it manually.' >&2
  exit 1
fi
command -v openssl >/dev/null 2>&1 || { printf '%s\n' 'openssl is required' >&2; exit 1; }
umask 077
admin=$(openssl rand -hex 32)
worker=$(openssl rand -hex 32)
# noclobber prevents a concurrent setup from replacing existing credentials.
set -C
{
  printf 'VALIDATION_ADMIN_TOKEN=%s\n' "$admin"
  printf 'VALIDATION_WORKER_TOKEN=%s\n' "$worker"
  printf '%s\n' 'APP_VERSION=remote-validation' 'APP_COMMIT=local' 'FILEGEN_BIND=127.0.0.1' 'FILEGEN_PORT=8080' 'VALIDATION_COOKIE_SECURE=false'
} > .env
printf '%s\n' '.env created with mode 600. Keep it private and back it up.'
