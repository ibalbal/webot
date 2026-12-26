#!/bin/sh
# Internal helper, uploaded by deploy-remote.sh.
set -eu
umask 077
fail(){ printf '%s\n' "$*" >&2;exit 1; }
stage=${1:-}
case "${stage}" in /tmp/webot-upload.*) ;; *)fail '无效上传目录。';;esac
[ -f "${stage}/settings" ] && [ -f "${stage}/source.tar.gz" ] || fail '缺少上传文件。'
root=;container=;base_registry=
while IFS= read -r line || [ -n "${line}" ];do
 case "${line}" in ROOT=*)root=${line#*=};;CONTAINER=*)container=${line#*=};;BASE_REGISTRY=*)base_registry=${line#*=};;*)fail '未知上传设置。';;esac
done < "${stage}/settings"
case "${root}" in /*) ;; *)fail '部署目录需为绝对路径。';;esac
case "${root}" in /|*/../*|*/..|*[!a-zA-Z0-9_./-]*)fail '部署目录不合法。';;esac
case "${container}" in ''|[!a-zA-Z0-9]*|*[!a-zA-Z0-9_.-]*|wechatbot-api*)fail '不允许修改原wechatbot-api容器。';;esac
if [ -n "${base_registry}" ]; then
 case "${base_registry}" in -*|/*|*/|*://*|*/../*|*/..|*[!a-zA-Z0-9_./:-]*)fail '镜像仓库格式无效。';;esac
fi
[ "$(uname -s)" = Linux ] || fail '远端需为Linux Docker主机。'
for cmd in docker sha256sum tar;do command -v "${cmd}" >/dev/null 2>&1 || fail "远端缺少${cmd}";done
docker info >/dev/null 2>&1 || fail '远端Docker不可用。'
mkdir -p "${root}/releases" "${root}/data"
chmod 700 "${root}" "${root}/releases" "${root}/data"
mkdir "${root}/.remote-deploy.lock" 2>/dev/null || fail '远端已有部署进行中。'
cleanup(){ code=$?;trap - EXIT;rmdir "${root}/.remote-deploy.lock" 2>/dev/null || :;exit "${code}"; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
(cd "${stage}";sha256sum -c archive.sha256)
tar -tzf "${stage}/source.tar.gz" > "${stage}/members"
while IFS= read -r entry;do
 case "${entry}" in webot-source/*) ;; *)fail '源码包根目录异常。';;esac
 case "${entry}" in *[!a-zA-Z0-9_./-]*|*/../*|*/..|*/data/*|*/node_modules/*|*/.git/*|*/.env|*/.env.docker|*/.env.production)fail '源码包含非法路径或运行数据。';;esac
done < "${stage}/members"
tar -tvzf "${stage}/source.tar.gz" > "${stage}/types"
while IFS= read -r line;do case "${line}" in -*|d*) ;; *)fail '不支持源码链接或特殊文件。';;esac;done < "${stage}/types"
release=$(mktemp -d "${root}/releases/release-$(date -u '+%Y%m%dT%H%M%SZ')-XXXXXX")
tar -xzf "${stage}/source.tar.gz" -C "${release}"
payload="${release}/webot-source"
for file in deploy.sh Dockerfile go.mod SOURCE-SHA256SUMS;do [ -f "${payload}/${file}" ] || fail '源码包不完整。';done
(cd "${payload}";sha256sum -c SOURCE-SHA256SUMS >/dev/null)
config="${root}/.env.docker"
if [ -f "${config}" ];then
 grep -Fx "DEPLOY_CONTAINER=${container}" "${config}" >/dev/null || fail '现有配置的容器名不同，未覆盖配置。'
else
 printf 'DEPLOY_IMAGE=webot:remote\nDEPLOY_CONTAINER=%s\nDEPLOY_BIND=127.0.0.1\nDEPLOY_PORT=9800\nDEPLOY_DATA=%s/data\nRP_ORIGIN=http://localhost:19801\nRP_ID=localhost\n' "${container}" "${root}" > "${config}"
 chmod 600 "${config}"
fi
configured_data=$(sed -n 's/^DEPLOY_DATA=//p' "${config}")
[ -n "${configured_data}" ] || fail '远端配置缺少DEPLOY_DATA，未猜测或新建账号目录。'
case "${configured_data}" in /*) data="${configured_data}" ;; *) data="${root}/${configured_data}" ;; esac
printf '发布目录：%s\n持久数据：%s\n' "${payload}" "${data}"
unset DEPLOY_BASE_REGISTRY DEPLOY_IMAGE DEPLOY_CONTAINER DEPLOY_BIND DEPLOY_PORT RP_ORIGIN RP_ID
if DEPLOY_BASE_REGISTRY="${base_registry}" DEPLOY_ENV_FILE="${config}" DEPLOY_CONTAINER="${container}" DEPLOY_DATA="${data}" sh "${payload}/deploy.sh" up;then
 printf '%s\n' "${payload}" > "${root}/current-release"
 printf '远端部署完成。配置保留在%s\n' "${config}"
else
 deploy_status=$?
 phase=$(cat "${payload}/.deploy/failure-stage" 2>/dev/null || :)
 case "${phase}" in
  registry) printf '发布失败：仓库网络检查阶段，尚未停止原服务。诊断日志：%s/.deploy/registry-check.log\n' "${payload}" >&2 ;;
  build) printf '发布失败：镜像构建阶段，尚未停止原服务。构建日志：%s/.deploy/build.log\n' "${payload}" >&2 ;;
  startup) printf '发布失败：启动阶段。检查日志：%s/.deploy/startup-failure.log\n' "${payload}" >&2 ;;
  *) printf '发布失败：部署准备或替换阶段。请检查上方错误及发布目录：%s\n' "${payload}" >&2 ;;
 esac
 exit "${deploy_status}"
fi
