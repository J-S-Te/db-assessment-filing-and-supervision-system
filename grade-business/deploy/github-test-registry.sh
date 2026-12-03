#!/usr/bin/env bash
set -euo pipefail

digest_pattern='^sha256:[0-9a-f]{64}$'
oci_index='application/vnd.oci.image.index.v1+json'
docker_index='application/vnd.docker.distribution.manifest.list.v2+json'
oci_manifest='application/vnd.oci.image.manifest.v1+json'
docker_manifest='application/vnd.docker.distribution.manifest.v2+json'

# 用途 确认 GitHub CI 的指定运行尝试确实成功发布了镜像。
# 参数 1 为仓库的 Actions API 路径，2 为运行 ID，3 为运行尝试号，4 为提交。
# 返回值 经对应尝试的成功镜像任务证实时返回 0，否则返回非零。
published_image_attempt() {
  local actions_api=$1 run_id=$2 attempt=$3 revision=$4
  gh api --method GET "$actions_api/runs/$run_id/attempts/$attempt/jobs" -f per_page=100 |
    jq -e --argjson run "$run_id" --argjson attempt "$attempt" --arg revision "$revision" '
      any(.jobs[];
          .name == "image" and .status == "completed" and .conclusion == "success" and
          .run_id == $run and .run_attempt == $attempt and .head_sha == $revision)
    ' >/dev/null
}

# 用途 固定标签当前指向的镜像，并证明其中的运行平台镜像与本机镜像 ID 一致。
# 参数 1 为受信公网仓库，2 为 CI 发布标签，3 为实际运行的 Docker 镜像 ID。
# 返回值 证明一致时输出顶层 OCI/Docker 摘要，否则返回非零且保持标准输出为空。
verify_registry_manifest() {
  local repository=$1 tag=$2 expected_image=$3
  local digest raw media_type platform_digest
  digest=$(docker buildx imagetools inspect --format '{{json .Manifest}}' "$repository:$tag" |
    jq -er '.digest') || return 1
  [[ "$digest" =~ $digest_pattern ]] || return 1

  # 用固定摘要读取实际描述符，避免标签变化影响后续校验。
  raw=$(docker buildx imagetools inspect --raw "$repository@$digest") || return 1
  media_type=$(jq -er 'select(.schemaVersion == 2) | .mediaType' <<< "$raw") || return 1
  if [[ "$media_type" == "$oci_index" || "$media_type" == "$docker_index" ]]; then
    platform_digest=$(jq -er --arg oci "$oci_manifest" --arg docker "$docker_manifest" '
      [.manifests[] | select(.platform.os == "linux" and .platform.architecture == "amd64")]
      | select(length == 1)
      | .[0] | select(.mediaType == $oci or .mediaType == $docker)
      | select(.annotations["vnd.docker.reference.type"] != "attestation-manifest")
      | .digest
    ' <<< "$raw") || return 1
    [[ "$platform_digest" =~ $digest_pattern ]] || return 1
    raw=$(docker buildx imagetools inspect --raw "$repository@$platform_digest") || return 1
  fi
  # Docker 的镜像 ID 对应镜像配置摘要，索引或平台清单的摘要各自不同。
  jq -e --arg oci "$oci_manifest" --arg docker "$docker_manifest" --arg image "$expected_image" '
    .schemaVersion == 2 and (.mediaType == $oci or .mediaType == $docker)
    and (.config.mediaType == "application/vnd.oci.image.config.v1+json" or
         .config.mediaType == "application/vnd.docker.container.image.v1+json")
    and .config.digest == $image
  ' <<< "$raw" >/dev/null || return 1
  printf '%s\n' "$digest"
}

# 用途 为实际运行版本查找已由 GitHub 主分支流水线发布且可验证的 ACR 镜像。
# 参数 依次为实际 Git 提交、Docker 镜像 ID、受信公网仓库、受信 VPC 拉取仓库。
# 返回值 成功时仅输出固定拉取地址，失败时标准输出为空并返回非零。
resolve_historical_image() {
  local revision=${1:-} image_id=${2:-} public_repository=${3:-} pull_repository=${4:-}
  local github_repo=${GITHUB_REPOSITORY:-}
  local repo_pattern='^[a-z0-9][a-z0-9.-]*\.[a-z0-9]+(/[a-z0-9][a-z0-9._-]*)+$'
  local public_host=${public_repository%%/*} actions_api runs run_id latest attempt
  local digest published=0 reviewed
  if [[ $# != 4 || ! "$revision" =~ ^[0-9a-f]{40}$ || ! "$image_id" =~ $digest_pattern ||
        ! "$github_repo" =~ ^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$ || -z "${GH_TOKEN:-}" ||
        ! "$public_repository" =~ $repo_pattern ||
        "$pull_repository" != "${public_host%%.*}-vpc.${public_repository#*.}" ]]; then
    printf '历史镜像摘要解析参数无效。\n' >&2
    return 1
  fi

  actions_api="repos/$github_repo/actions"
  # 按提交查询最多十次运行，核对仓库、分支与事件后才读取各次尝试。
  if ! runs=$(gh api --method GET "$actions_api/workflows/ci-cd.yml/runs" \
      -f branch=main -f "head_sha=$revision" -f per_page=10 |
    jq -r --arg repository "$github_repo" --arg revision "$revision" '
      def positive_integer: type == "number" and floor == . and . > 0;
      def repo_name: (.full_name // "") | ascii_downcase;
      limit(10; .workflow_runs[] |
        select(.head_branch == "main" and .head_sha == $revision and
          (.event == "push" or .event == "workflow_dispatch") and
          (.repository | repo_name) == ($repository | ascii_downcase) and
          (.head_repository | repo_name) == ($repository | ascii_downcase) and
          (.id | positive_integer and . < 9007199254740992) and
          (.run_attempt | positive_integer and . < 100000)) |
        [.id, .run_attempt] | @tsv)
    ' 2>/dev/null); then
    printf '无法读取 GitHub 主分支历史镜像构建记录。\n' >&2
    return 1
  fi

  while IFS=$'\t' read -r run_id latest; do
    [[ "$run_id" =~ ^[1-9][0-9]*$ && "$latest" =~ ^[1-9][0-9]*$ ]] || continue
    for ((attempt = latest, reviewed = 0; attempt >= 1; attempt--, reviewed++)); do
      # 仅重跑发布失败任务时，镜像可能由前一轮或首次尝试产生。
      if ((reviewed == 5)); then
        attempt=1
      fi
      if published_image_attempt "$actions_api" "$run_id" "$attempt" "$revision" 2>/dev/null; then
        published=1
        if digest=$(verify_registry_manifest "$public_repository" "$revision-$run_id-$attempt" \
          "$image_id" 2>/dev/null); then
          printf '%s@%s\n' "$pull_repository" "$digest"
          return 0
        fi
      fi
    done
  done <<< "$runs"
  if ((published)); then
    printf '受信仓库中未找到与运行镜像 ID 一致的 CI 发布摘要。\n' >&2
  else
    printf '未找到该提交可验证的 GitHub 主分支镜像构建。\n' >&2
  fi
  return 1
}

resolve_historical_image "$@"
