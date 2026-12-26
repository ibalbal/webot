#!/bin/sh
set -eu

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$project_dir"
if [ "${WEBOT_REQUIRE_PG:-0}" = 1 ]; then
  : "${TEST_DATABASE_URL:?Set TEST_DATABASE_URL to an isolated test database}"
  : "${TEST_PG_BIN:?Set TEST_PG_BIN to matching pg_dump/pg_restore tools}"
  test -x "$TEST_PG_BIN/pg_dump"
  test -x "$TEST_PG_BIN/pg_restore"
elif [ -z "${TEST_DATABASE_URL:-}" ]; then
  printf 'PostgreSQL tests will be skipped: TEST_DATABASE_URL is unset.\n'
fi
(
  cd web
  pnpm --config.manage-package-manager-versions=false --config.package-manager-strict=false exec vp test run
  pnpm --config.manage-package-manager-versions=false --config.package-manager-strict=false run build
)
node --test tests/deploy.test.cjs tests/deploy-remote.test.cjs
go test -race ./... -count=1 -timeout=180s
go vet ./...
git diff --check
