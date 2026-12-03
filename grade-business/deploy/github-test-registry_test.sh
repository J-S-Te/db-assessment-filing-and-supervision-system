#!/usr/bin/env bash
set -euo pipefail

fixture_dir=$(mktemp -d)
trap 'rm -rf "$fixture_dir"' EXIT
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
export PATH="$fixture_dir:$PATH"
export GITHUB_REPOSITORY=example/project GH_TOKEN=mock-token
export runtime_git=0123456789abcdef0123456789abcdef01234567
export image_id=sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
export index=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
export manifest=sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
export newer=sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff
export public_repository=approved.cn-hangzhou.cr.aliyuncs.com/namespace/project
pull_repository=approved-vpc.cn-hangzhou.cr.aliyuncs.com/namespace/project
export calls="$fixture_dir/calls"

cat > "$fixture_dir/gh" <<'MOCK_GH'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1 $2 $3" == "api --method GET" ]]
case "$4" in
  repos/example/project/actions/workflows/ci-cd.yml/runs)
    [[ "$*" == *"branch=main"* && "$*" == *"head_sha=$runtime_git"* ]]
    jq -n --arg repo "$GITHUB_REPOSITORY" --arg sha "$runtime_git" --arg case "$scenario" '
      { total_count: 1, workflow_runs: [{
          id: (if $case == "bad_run" then "42/attempts/1" else 42 end),
          head_branch: "main", head_sha: $sha,
          event: (if $case == "untrusted_event" then "pull_request" else "push" end),
          run_attempt: 3,
          repository: {full_name: $repo},
          head_repository: {
            full_name: (if $case == "untrusted_repo" then "example/fork" else $repo end)
          }
      }] }'
    ;;
  repos/example/project/actions/runs/42/attempts/1/jobs)
    job_conclusion=success
    if [[ "$scenario" == failed_image ]]; then
      job_conclusion=failure
    fi
    jq -n --arg sha "$runtime_git" --arg result "$job_conclusion" '
      {total_count: 1, jobs: [{
        id: 43, run_id: 42, run_attempt: 1, head_sha: $sha,
        status: "completed", conclusion: $result, name: "image"
      }]}'
    ;;
  repos/example/project/actions/runs/42/attempts/[23]/jobs)
    attempt=${4%/jobs}
    attempt=${attempt##*/}
    job=deploy
    if [[ "$scenario" == newer_build && "$attempt" == 3 ]]; then
      job=image
    fi
    jq -n --argjson attempt "$attempt" --arg sha "$runtime_git" --arg job "$job" '
      {total_count: 1, jobs: [{
        id: 44, run_id: 42, run_attempt: $attempt, head_sha: $sha,
        status: "completed", conclusion: "success", name: $job
      }]}'
    ;;
  *) exit 2 ;;
esac
MOCK_GH

cat > "$fixture_dir/docker" <<'MOCK_DOCKER'
#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$calls"
[[ "$1 $2 $3" == 'buildx imagetools inspect' ]]
case "$4" in
  --format)
    [[ "$5" == '{{json .Manifest}}' ]]
    if [[ "$scenario" == newer_build && "$6" == "$public_repository:$runtime_git-42-3" ]]; then
      jq -n --arg digest "$newer" '{digest:$digest}'
      exit 0
    fi
    [[ "$6" == "$public_repository:$runtime_git-42-1" ]]
    if [[ "$scenario" == malformed_descriptor ]]; then
      jq -n '{digest:"wrong"}'
    else
      jq -n --arg digest "$index" '{digest:$digest}'
    fi
    ;;
  --raw)
    index_media=application/vnd.oci.image.index.v1+json
    manifest_media=application/vnd.oci.image.manifest.v1+json
    if [[ "$5" == "$public_repository@$index" && "$scenario" != single_manifest ]]; then
      jq -n --arg manifest "$manifest" --arg index_media "$index_media" \
        --arg manifest_media "$manifest_media" --arg scenario "$scenario" '
        {schemaVersion: 2, mediaType: $index_media, manifests: [
          {digest: $manifest, mediaType: $manifest_media, size: 123,
           platform: {os: "linux", architecture: "amd64"}},
          {digest: "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
           mediaType: $manifest_media, size: 124, platform: {os: "unknown", architecture: "unknown"},
           annotations: {"vnd.docker.reference.type": "attestation-manifest"}}
        ]}
        | if $scenario == "ambiguous_index" then .manifests += [.manifests[0]] else . end'
      exit 0
    fi
    [[ "$5" == "$public_repository@$manifest" || "$5" == "$public_repository@$index" ||
       "$5" == "$public_repository@$newer" ]]
    digest=$image_id
    if [[ "$scenario" == wrong_config || "$5" == "$public_repository@$newer" ]]; then
      digest=$index
    fi
    jq -n --arg media "$manifest_media" --arg digest "$digest" '
      {schemaVersion: 2, mediaType: $media,
       config: {mediaType: "application/vnd.oci.image.config.v1+json", digest: $digest, size: 512},
       layers: []}'
    ;;
  *) exit 2 ;;
esac
MOCK_DOCKER
chmod +x "$fixture_dir/gh" "$fixture_dir/docker"

# 用途 检查解析器固定符合条件的 ACR 摘要，并对拒绝路径保持空输出。
# 参数 1 为外部命令模拟情形，2 为预期结果，3 为可选的 VPC 仓库。
# 返回值 断言均成立时返回 0，否则结束测试。
assert_resolution() {
  local scenario=$1 expected=$2 target_repository=${3:-$pull_repository}
  local output='' status=0
  : > "$calls"
  output=$(scenario="$scenario" bash "$script_dir/github-test-registry.sh" \
    "$runtime_git" "$image_id" "$public_repository" "$target_repository" \
    2>"$fixture_dir/diagnostic") || status=$?
  if [[ "$expected" == reject ]]; then
    if [[ "$status" == 0 || -n "$output" || ! -s "$fixture_dir/diagnostic" ]]; then
      printf '%s：预期拒绝并保持标准输出为空。\n' "$scenario" >&2
      exit 1
    fi
    return 0
  fi
  if [[ "$status" != 0 || "$output" != "$pull_repository@$index" ]]; then
    printf '%s：未固定预期的镜像摘要。\n' "$scenario" >&2
    cat "$fixture_dir/diagnostic" >&2
    exit 1
  fi
}

assert_resolution deploy_rerun accept
assert_resolution newer_build accept
assert_resolution single_manifest accept
assert_resolution wrong_config reject
assert_resolution malformed_descriptor reject
assert_resolution ambiguous_index reject
assert_resolution failed_image reject
[[ ! -s "$calls" ]]
assert_resolution untrusted_event reject
[[ ! -s "$calls" ]]
assert_resolution untrusted_repo reject
[[ ! -s "$calls" ]]
assert_resolution bad_run reject
[[ ! -s "$calls" ]]
assert_resolution bad_repo reject "unapproved-vpc.cn-hangzhou.cr.aliyuncs.com/namespace/project"
[[ ! -s "$calls" ]]
printf '历史镜像摘要解析测试通过。\n'
