#!/bin/sh
set -eu

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$project_dir"
build_version=${WEBOT_VERSION:-dev-webot}
case "$build_version" in
  ''|*[!A-Za-z0-9._+-]*) echo 'WEBOT_VERSION must contain only letters, numbers, dots, underscores, + or -.' >&2; exit 2 ;;
esac
build_commit=source-tree
if command -v git >/dev/null 2>&1 && [ "$(git rev-parse --show-toplevel 2>/dev/null || true)" = "$project_dir" ]; then
  build_commit=$(git rev-parse --short=7 HEAD)
  if [ -n "$(git status --porcelain)" ]; then build_commit="${build_commit}-dirty"; fi
fi
build_date=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
artifact_dir=${WEBOT_BUILD_DIR:-"$project_dir/dist"}
mkdir -p "$artifact_dir"
artifact_dir=$(CDPATH= cd -- "$artifact_dir" && pwd)

(
  cd web
  pnpm --config.manage-package-manager-versions=false --config.package-manager-strict=false run build
)
go build -trimpath -ldflags "-X main.version=$build_version -X main.commit=$build_commit -X main.date=$build_date" -o "$artifact_dir/webot" .
target_os=$(go env GOOS)
target_arch=$(go env GOARCH)
{
  printf 'product=webot\nversion=%s\ncommit=%s\nbuilt_at=%s\n' "$build_version" "$build_commit" "$build_date"
  printf 'target=%s/%s\n' "$target_os" "$target_arch"
  go version
  printf 'node='; node --version
  printf 'pnpm='; pnpm --version
} > "$artifact_dir/BUILDINFO.txt"
archive="webot_${build_version}_${target_os}_${target_arch}.tar.gz"
tar -czf "$artifact_dir/$archive" -C "$artifact_dir" webot BUILDINFO.txt
(
  cd "$artifact_dir"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum webot "$archive" > SHA256SUMS
  else
    shasum -a 256 webot "$archive" > SHA256SUMS
  fi
)
printf 'Built %s\n' "$artifact_dir/$archive"
printf 'Build metadata and SHA256SUMS are in %s\n' "$artifact_dir"
