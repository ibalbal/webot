#!/bin/sh
set -eu
umask 077

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$project_dir"
config_file=${WEBOT_ENV_FILE:-"$project_dir/.env.production"}
if [ -f "$config_file" ]; then
  # This is a trusted, operator-written shell environment file.
  set -a
  . "$config_file"
  set +a
elif [ -n "${WEBOT_ENV_FILE:-}" ]; then
  echo 'WEBOT_ENV_FILE does not exist.' >&2; exit 1
fi
binary=${WEBOT_BINARY:-"$project_dir/dist/webot"}
if [ ! -x "$binary" ]; then
  echo 'Build webot first: ./scripts/build-webot.sh, or set WEBOT_BINARY to the native executable.' >&2
  exit 1
fi
OIH_DATA_DIR=${OIH_DATA_DIR:-"$project_dir/data"}
mkdir -p "$OIH_DATA_DIR"
OIH_DATA_DIR=$(CDPATH= cd -- "$OIH_DATA_DIR" && pwd)
chmod 700 "$OIH_DATA_DIR"
DATABASE_URL=${DATABASE_URL:-"$OIH_DATA_DIR/openilink.db"}
secret_file="$OIH_DATA_DIR/.server-secret"
if [ -s "$secret_file" ]; then
  saved_secret=$(cat "$secret_file")
  if [ -n "${SECRET:-}" ] && [ "$SECRET" != "$saved_secret" ]; then
    echo 'SECRET differs from the persistent secret. Use the original value; do not rotate it during startup.' >&2
    exit 1
  fi
  SECRET=$saved_secret
elif [ -z "${SECRET:-}" ]; then
  case "$DATABASE_URL" in
    postgres://*|postgresql://*) echo 'Set the original SECRET explicitly for PostgreSQL before starting.' >&2; exit 1 ;;
  esac
  if [ -s "$DATABASE_URL" ]; then
    echo 'Existing database has no saved secret. Set its original SECRET before starting.' >&2; exit 1
  fi
  command -v openssl >/dev/null 2>&1 || { echo 'Install openssl to generate the initial server secret.' >&2; exit 1; }
  SECRET=$(openssl rand -hex 32)
fi
if [ ! -s "$secret_file" ]; then
  (set -C; printf '%s\n' "$SECRET" > "$secret_file")
fi
chmod 600 "$secret_file"
LISTEN=${LISTEN:-127.0.0.1:9800}
RP_ORIGIN=${RP_ORIGIN:-http://localhost:9800}
RP_ID=${RP_ID:-localhost}
RP_NAME=${RP_NAME:-webot}
STORAGE_PATH=${STORAGE_PATH:-"$OIH_DATA_DIR/media"}
mkdir -p "$STORAGE_PATH"
export OIH_DATA_DIR DATABASE_URL SECRET LISTEN RP_ORIGIN RP_ID RP_NAME STORAGE_PATH
printf 'Starting webot; persistent data: %s\n' "$OIH_DATA_DIR"
exec "$binary"
