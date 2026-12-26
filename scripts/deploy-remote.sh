#!/bin/sh
# Run locally: upload source, build natively on the server, deploy webot only.
set -eu
umask 077
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
host=${DEPLOY_SSH_TARGET:-root@10.10.3.2}
ssh_port=${DEPLOY_SSH_PORT:-22}
remote_root=${DEPLOY_REMOTE_ROOT:-/opt/webot}
container=${DEPLOY_REMOTE_CONTAINER:-webot}
archive=
remote_stage=
base_registry=${DEPLOY_BASE_REGISTRY:-}
usage() { printf '%s\n' '用法：sh scripts/deploy-remote.sh [--host root@10.10.3.2] [--port 22] [--remote-root /opt/webot] [--container webot] [--package file.tar.gz] [--base-registry auto|registry.example.com/library]' '默认打包本项目源码，在服务器用Docker构建；首次仅服务器本机9800访问，自动打印SSH隧道命令。'; }
fail() { printf '%s\n' "$*" >&2; exit 1; }
while [ "$#" -gt 0 ]; do
 case "$1" in
  -h|--help) usage;exit 0 ;;
  --host|--port|--remote-root|--container|--package|--base-registry)
   [ "$#" -ge 2 ] || fail "缺少参数值：$1"
   case "$1" in --host)host=$2;;--port)ssh_port=$2;;--remote-root)remote_root=$2;;--container)container=$2;;--package)archive=$2;;--base-registry)base_registry=$2;;esac;shift 2 ;;
  *)fail "未知参数：$1" ;;
 esac
done
case "${host}" in ''|-*|*[!a-zA-Z0-9_.@-]*)fail 'SSH目标格式无效。';;esac
case "${ssh_port}" in ''|*[!0-9]*)fail 'SSH端口无效。';;esac
[ "${ssh_port}" -gt 0 ] && [ "${ssh_port}" -le 65535 ] || fail 'SSH端口超出范围。'
case "${remote_root}" in /*) ;; *)fail '远端目录需为绝对路径。';;esac
case "${remote_root}" in /|*/../*|*/..|*[!a-zA-Z0-9_./-]*)fail '远端目录格式无效。';;esac
case "${container}" in ''|[!a-zA-Z0-9]*|*[!a-zA-Z0-9_.-]*|wechatbot-api*)fail '请使用独立的webot容器名。';;esac
if [ -n "${base_registry}" ]; then
 case "${base_registry}" in -*|/*|*/|*://*|*/../*|*/..|*[!a-zA-Z0-9_./:-]*)fail '镜像仓库格式无效，需为主机/路径，不含协议。';;esac
fi
for cmd in ssh scp python3 mktemp;do command -v "${cmd}" >/dev/null 2>&1 || fail "本机缺少${cmd}";done
remote() { ssh -p "${ssh_port}" -o StrictHostKeyChecking=yes -o ConnectTimeout=10 "${host}" "$@"; }
upload() { scp -P "${ssh_port}" -o StrictHostKeyChecking=yes -o ConnectTimeout=10 "$@"; }
remote 'command -v docker >/dev/null && docker info >/dev/null 2>&1' || fail 'SSH或远端Docker不可用；请先用ssh确认主机指纹/连接权限。'
stage=$(mktemp -d "${TMPDIR:-/tmp}/webot-local-upload.XXXXXX")
cleanup() { code=$?;trap - EXIT;rm -rf "${stage}";exit "${code}"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [ -z "${archive}" ];then
 python3 "${root}/scripts/package-source.py" "${stage}/source.tar.gz"
 archive="${stage}/source.tar.gz"
fi
[ -f "${archive}" ] && [ -f "${archive}.sha256" ] || fail '缺少源码包或相邻.sha256文件。'
expected=$(python3 - "${archive}" <<'CHECK'
import hashlib,pathlib,sys
p=pathlib.Path(sys.argv[1]);digest=hashlib.sha256(p.read_bytes()).hexdigest()
if p.with_name(p.name+'.sha256').read_text().split()[0]!=digest:raise SystemExit('Source archive checksum mismatch')
print(digest)
CHECK
)
printf '%s  source.tar.gz\n' "${expected}" > "${stage}/archive.sha256"
printf 'ROOT=%s\nCONTAINER=%s\nBASE_REGISTRY=%s\n' "${remote_root}" "${container}" "${base_registry}" > "${stage}/settings"
remote_stage=$(remote 'umask 077; mktemp -d /tmp/webot-upload.XXXXXX')
case "${remote_stage}" in /tmp/webot-upload.*) ;; *)fail '远端临时目录返回异常。';;esac
case "${remote_stage}" in *[!a-zA-Z0-9_./-]*)fail '远端临时目录不合法。';;esac
upload "${archive}" "${host}:${remote_stage}/source.tar.gz"
upload "${stage}/archive.sha256" "${stage}/settings" "${root}/scripts/deploy-remote-server.sh" "${host}:${remote_stage}/"
printf '开始部署webot到%s；源码由服务器原生构建…\n' "${host}"
if remote "sh '${remote_stage}/deploy-remote-server.sh' '${remote_stage}'";then
 printf '本机访问（默认首次配置）：ssh -p %s -L 19801:127.0.0.1:9800 %s\n然后打开 http://localhost:19801\n' "${ssh_port}" "${host}"
 printf '如已配置域名或更改端口，以服务器输出的RP_ORIGIN为准。远端配置：%s/.env.docker\n' "${remote_root}"
 remote "rm -rf '${remote_stage}'" || printf '临时目录待清理：%s\n' "${remote_stage}"
else
 remote_status=$?
 printf '远端部署未完成（退出码%s）；上传目录保留：%s。日志/备份位于%s/releases下，具体路径见上方。\n' "${remote_status}" "${remote_stage}" "${remote_root}" >&2
 exit "${remote_status}"
fi
