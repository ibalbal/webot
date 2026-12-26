#!/bin/sh
# One-command Docker deployment of THIS source tree. No remote installer.
set -eu
umask 077
ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "${ROOT}"
fail() { printf '%s\n' "$*" >&2; exit 1; }
usage() { printf '%s\n' '用法：sh deploy.sh [up|status|logs|down|init]' '默认up：构建当前源码、持久化数据、后台启动并检查健康。首次生成.env.docker。'; }
action=${1:-up}
case "${action}" in --help|-h) usage; exit 0 ;; up|status|logs|down|init) ;; *) usage; exit 2 ;; esac
[ "$#" -le 1 ] || fail '参数过多。'
config=${DEPLOY_ENV_FILE:-"${ROOT}/.env.docker"}
if [ ! -f "${config}" ]; then
  (set -C; cat "${ROOT}/.env.docker.example" > "${config}")
  printf '已生成 %s；默认仅本机访问，域名请设置RP_ORIGIN/RP_ID。\n' "${config}"
fi
while IFS= read -r line || [ -n "${line}" ]; do
  case "${line}" in ''|\#*) continue ;; esac
  case "${line}" in *=*) ;; *) fail '配置需为NAME=value格式，不使用shell引号。' ;; esac
  key=${line%%=*}; value=${line#*=}
  case "${key}" in
    DEPLOY_BASE_REGISTRY) DEPLOY_BASE_REGISTRY=${DEPLOY_BASE_REGISTRY:-${value}} ;;
    DEPLOY_IMAGE) DEPLOY_IMAGE=${DEPLOY_IMAGE:-${value}} ;;
    DEPLOY_CONTAINER) DEPLOY_CONTAINER=${DEPLOY_CONTAINER:-${value}} ;;
    DEPLOY_BIND) DEPLOY_BIND=${DEPLOY_BIND:-${value}} ;;
    DEPLOY_PORT) DEPLOY_PORT=${DEPLOY_PORT:-${value}} ;;
    DEPLOY_DATA) DEPLOY_DATA=${DEPLOY_DATA:-${value}} ;;
    RP_ORIGIN) RP_ORIGIN=${RP_ORIGIN:-${value}} ;;
    RP_ID) RP_ID=${RP_ID:-${value}} ;;
    *) fail "不支持的配置字段：${key}" ;;
  esac
done < "${config}"
DEPLOY_BASE_REGISTRY=${DEPLOY_BASE_REGISTRY:-hub.rat.dev/library}
DEPLOY_IMAGE=${DEPLOY_IMAGE:-webot:local}
DEPLOY_CONTAINER=${DEPLOY_CONTAINER:-webot}
DEPLOY_BIND=${DEPLOY_BIND:-127.0.0.1}
DEPLOY_PORT=${DEPLOY_PORT:-9800}
DEPLOY_DATA=${DEPLOY_DATA:-./data}
RP_ORIGIN=${RP_ORIGIN:-http://localhost:${DEPLOY_PORT}}
RP_ID=${RP_ID:-localhost}
wait_seconds=${DEPLOY_WAIT_SECONDS:-120}
case "${DEPLOY_CONTAINER}" in ''|[!a-zA-Z0-9]*|*[!a-zA-Z0-9_.-]*) fail '容器名无效。' ;; esac
case "${DEPLOY_BASE_REGISTRY}" in ''|-*|/*|*/|*://*|*/../*|*/..|*[!a-zA-Z0-9_./:-]*) fail 'DEPLOY_BASE_REGISTRY需为仓库主机/路径，不含协议或空格。' ;; esac
case "${DEPLOY_IMAGE}" in ''|-*|*[!a-zA-Z0-9_./:@-]*) fail '镜像名无效。' ;; esac
case "${DEPLOY_BIND}" in ''|*[!0-9.]*) fail 'DEPLOY_BIND需为IPv4地址。' ;; esac
case "${DEPLOY_PORT}" in ''|*[!0-9]*) fail '端口需为数字。' ;; esac
[ "${DEPLOY_PORT}" -ge 1 ] && [ "${DEPLOY_PORT}" -le 65535 ] || fail '端口范围1到65535。'
case "${wait_seconds}" in ''|*[!0-9]*) fail '等待时间需为正整数。' ;; esac
[ "${wait_seconds}" -gt 0 ] && [ "${wait_seconds}" -le 600 ] || fail '等待时间范围1到600秒。'
case "${DEPLOY_DATA}" in ''|*:*|*'
'*) fail '数据路径不能包含冒号或换行。' ;; esac
case "${RP_ORIGIN}" in http://*|https://*) ;; *) fail 'RP_ORIGIN需为HTTP(S)外部地址。' ;; esac
[ "${action}" != init ] || { printf '配置已就绪：%s\n' "${config}"; exit 0; }
command -v docker >/dev/null 2>&1 || fail '请在安装并运行Docker的部署主机上执行；不需要宿主机Go/Node。'
docker info >/dev/null 2>&1 || fail '无法连接Docker，请检查服务与当前用户权限。'
exists() { docker container inspect "$1" >/dev/null 2>&1; }
owned() { [ "$(docker container inspect --format '{{ index .Config.Labels "io.webot.managed" }}' "$1")" = deploy.sh ] || fail "容器$1不属于webot部署脚本，未修改。"; }
case "${action}" in
  status) docker ps -a --filter "name=^/${DEPLOY_CONTAINER}$"; exit ;;
  logs) exists "${DEPLOY_CONTAINER}" || fail '容器尚未创建。'; owned "${DEPLOY_CONTAINER}"; exec docker logs --tail 100 -f "${DEPLOY_CONTAINER}" ;;
esac
mkdir "${ROOT}/.deploy.lock" 2>/dev/null || fail '已有部署进行中；确认无部署进程后才可删除.deploy.lock。'
cleanup() { code=$?; trap - EXIT; if [ -n "${build_pipe:-}" ]; then rm -f "${build_pipe}"; fi; rmdir "${ROOT}/.deploy.lock" 2>/dev/null || :; exit "${code}"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [ "${action}" = down ]; then
  if exists "${DEPLOY_CONTAINER}"; then owned "${DEPLOY_CONTAINER}"; docker stop --time 40 "${DEPLOY_CONTAINER}" >/dev/null; docker rm "${DEPLOY_CONTAINER}" >/dev/null; fi
  printf '服务已停止，数据和固定密钥保留。\n'; exit 0
fi
previous=${DEPLOY_CONTAINER}-previous
if exists "${DEPLOY_CONTAINER}"; then owned "${DEPLOY_CONTAINER}"; fi
if exists "${previous}"; then fail "发现上次保留的${previous}，请先检查失败现场，未覆盖它。"; fi
# Build failure leaves the running service untouched.
mkdir -p "${ROOT}/.deploy/backups"
chmod 700 "${ROOT}/.deploy" "${ROOT}/.deploy/backups"
# Resolve only documented official-image sources, and check the pinned versions.
# An explicit registry remains authoritative and is never silently replaced.
if [ "${DEPLOY_BASE_REGISTRY}" = auto ]; then
  printf 'registry\n' > "${ROOT}/.deploy/failure-stage"
  command -v timeout >/dev/null 2>&1 || fail '自动选源需要timeout（Linux coreutils）；也可显式设置DEPLOY_BASE_REGISTRY。'
  : > "${ROOT}/.deploy/registry-check.log"
  selected_registry=
  for candidate in hub.rat.dev/library public.ecr.aws/docker/library registry-1.docker.io/library; do
    printf '检查基础镜像仓库：%s（每个镜像最多15秒）\n' "${candidate}"
    candidate_ok=yes
    for image in node:22.12.0-bookworm-slim golang:1.25.5-bookworm debian:bookworm-slim; do
      printf 'Checking %s/%s\n' "${candidate}" "${image}" >> "${ROOT}/.deploy/registry-check.log"
      if timeout 15 docker manifest inspect "${candidate}/${image}" > /dev/null 2>> "${ROOT}/.deploy/registry-check.log"; then
        :
      else
        registry_status=$?
        printf '仓库检查未通过：%s/%s（退出码%s）\n' "${candidate}" "${image}" "${registry_status}" | tee -a "${ROOT}/.deploy/registry-check.log"
        candidate_ok=no
        break
      fi
    done
    if [ "${candidate_ok}" = yes ]; then selected_registry=${candidate}; break; fi
  done
  if [ -z "${selected_registry}" ]; then
    printf '基础镜像仓库均未通过检查，尚未构建或停止原服务。诊断日志：%s/.deploy/registry-check.log\n需检查服务器DNS/出网，或显式指定可用的DEPLOY_BASE_REGISTRY。\n' "${ROOT}" >&2
    exit 1
  fi
  DEPLOY_BASE_REGISTRY=${selected_registry}
fi
printf 'build\n' > "${ROOT}/.deploy/failure-stage"
printf '构建当前webot源码，基础镜像仓库：%s\n构建日志：%s/.deploy/build.log\n' "${DEPLOY_BASE_REGISTRY}" "${ROOT}"
# Stream output while preserving docker's exit status in POSIX sh (no pipefail).
build_pipe="${ROOT}/.deploy/build-output.$$"
mkfifo "${build_pipe}"
tee "${ROOT}/.deploy/build.log" < "${build_pipe}" &
log_pid=$!
build_status=0
docker build --build-arg WEBOT_VERSION=webot4 --build-arg "BASE_REGISTRY=${DEPLOY_BASE_REGISTRY}" -t "${DEPLOY_IMAGE}" "${ROOT}" > "${build_pipe}" 2>&1 || build_status=$?
wait "${log_pid}" || :
rm -f "${build_pipe}"
build_pipe=
if [ "${build_status}" -ne 0 ]; then
  printf '镜像构建失败（退出码%s），尚未停止原服务。日志：%s/.deploy/build.log\n如出现403或连接超时，请检查仓库网络或设置DEPLOY_BASE_REGISTRY。\n' "${build_status}" "${ROOT}" >&2
  exit "${build_status}"
fi
printf 'replacement\n' > "${ROOT}/.deploy/failure-stage"
mkdir -p "${DEPLOY_DATA}"
chmod 700 "${DEPLOY_DATA}"
data_abs=$(CDPATH= cd -- "${DEPLOY_DATA}" && pwd)
if exists "${DEPLOY_CONTAINER}"; then
  owned "${DEPLOY_CONTAINER}"
  old_data=$(docker container inspect --format '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Source}}{{end}}{{end}}' "${DEPLOY_CONTAINER}")
  [ "${old_data}" = "${data_abs}" ] || fail 'DEPLOY_DATA与原容器不一致，未停止原服务；请保留原数据路径。'
  docker stop --time 40 "${DEPLOY_CONTAINER}" >/dev/null
  snapshot="${ROOT}/.deploy/backups/data-$(date -u '+%Y%m%dT%H%M%SZ')-$$.tar.gz"
  tar -czf "${snapshot}" -C "${data_abs}" .
  chmod 600 "${snapshot}"
  docker rename "${DEPLOY_CONTAINER}" "${previous}"
  printf '停机一致性备份：%s\n' "${snapshot}"
fi
healthy() {
  n=0
  while [ "${n}" -lt "${wait_seconds}" ]; do
    state=$(docker container inspect --format '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "${DEPLOY_CONTAINER}") || return 1
    case "${state}" in 'running healthy') return 0 ;; 'exited '*|'dead '*|'running unhealthy') return 1 ;; esac
    n=$((n+1)); sleep 1
  done
  return 1
}
printf 'startup\n' > "${ROOT}/.deploy/failure-stage"
rm -f "${ROOT}/.deploy/startup-failure.log"
if docker run --detach --name "${DEPLOY_CONTAINER}" --label io.webot.managed=deploy.sh \
  --restart unless-stopped --stop-timeout 40 \
  --log-driver json-file --log-opt max-size=10m --log-opt max-file=3 \
  --publish "${DEPLOY_BIND}:${DEPLOY_PORT}:9800" \
  --env "RP_ORIGIN=${RP_ORIGIN}" --env "RP_ID=${RP_ID}" --env RP_NAME=webot \
  --volume "${data_abs}:/data" "${DEPLOY_IMAGE}" >/dev/null && healthy; then
  if exists "${previous}"; then owned "${previous}"; docker rm "${previous}" >/dev/null; fi
  rm -f "${ROOT}/.deploy/failure-stage"
  printf '部署完成：%s\n状态：sh deploy.sh status\n日志：sh deploy.sh logs\n' "${RP_ORIGIN}"
else
  if exists "${DEPLOY_CONTAINER}"; then
    owned "${DEPLOY_CONTAINER}"
    docker stop --time 40 "${DEPLOY_CONTAINER}" >/dev/null 2>&1 || :
    docker logs --tail 100 "${DEPLOY_CONTAINER}" > "${ROOT}/.deploy/startup-failure.log" 2>&1 || :
  fi
  fail '启动检查失败，已停止新容器。原容器、数据和备份保留；请检查.deploy/startup-failure.log。数据库可能已升级，需核对后恢复，不能盲目回滚旧快照。'
fi
