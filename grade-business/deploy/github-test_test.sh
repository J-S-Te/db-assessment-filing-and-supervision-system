#!/usr/bin/env bash
set -euo pipefail
umask 077

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
scratch=$(mktemp -d)
scratch=$(cd -- "$scratch" && pwd -P)
trap 'rm -rf -- "$scratch"' EXIT
mkdir "$scratch/bin"
export PATH="$scratch/bin:$PATH"

if [[ $(uname -s) == Darwin ]]; then
  ln -s "$(command -v grealpath)" "$scratch/bin/realpath"
  export RELEASE_FIXTURE_STAT="$(command -v gstat)"
  ln -s "$(command -v gmv)" "$scratch/bin/mv"
  printf '#!/usr/bin/env bash\nexit 0\n' > "$scratch/bin/flock"
else
  export RELEASE_FIXTURE_STAT="$(command -v stat)"
fi
cat > "$scratch/bin/stat" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$1 ${2:-}" == '-c %u' && "${@: -1}" == */releases/previous* ]]; then
  case "${FAIL_GATE:-}" in
    root_owned_release) echo 0; exit 0 ;;
    untrusted_release_owner) echo 65534; exit 0 ;;
  esac
fi
exec "$RELEASE_FIXTURE_STAT" "$@"
BASH
printf '#!/usr/bin/env bash\nexit 0\n' > "$scratch/bin/curl"
printf '#!/usr/bin/env bash\n/bin/sleep 0.1\n' > "$scratch/bin/sleep"
cat > "$scratch/bin/docker" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail

command=$1
shift

# 用途 模拟 Compose 读取并规范化测试发布镜像的 dotenv 语法。
# 参数 file 为已隔离发布目录中的镜像变量文件。
# 返回值 输出展开的镜像引用，变量缺失或格式不符合测试输入时失败。
fixture_config_image() {
  local file=$1 line
  if [[ "$FAIL_GATE" == historical_literal_tag && "$file" == */previous/image.env ]]; then
    printf '%s\n' "$PREVIOUS_TAG"
    return
  fi
  if [[ -n "${GRADE_TEST_APP_IMAGE:-}" ]]; then
    printf '%s\n' "$GRADE_TEST_APP_IMAGE"
    return
  fi
  line=$(sed -n 's/^GRADE_TEST_APP_IMAGE[[:space:]]*=[[:space:]]*//p' "$file" | tail -n 1)
  if [[ "$line" == \'* ]]; then
    line=${line#\'}
    line=${line%%\'*}
  fi
  [[ -n "$line" ]] || return 1
  printf '%s\n' "$line"
}

# 用途 返回 Docker 原生格式的镜像未找到错误。
# 参数 reference 为测试发布检查要查询的镜像引用。
# 返回值 模拟 daemon 已响应但本机镜像不存在，测试进程以非零码退出。
fixture_image_missing() {
  printf 'Error response from daemon: No such image: %s\n' "$1" >&2
  exit 17
}

if [[ "$command" == image || "$command" == pull ]]; then
  for argument in "$@"; do
    case "$argument" in
      "$PREVIOUS_LEGACY_REF"|"$RUNTIME_LEGACY_REF"|"$UNRELATED_LEGACY_REF"|unrecognized.example/service@sha256:*)
        echo 'lookup-untrusted-legacy-image' >> "$TRACE"
        exit 18 ;;
    esac
  done
fi

case "$command" in
  compose)
    shift 8
    release=${2%/compose.yaml}
    shift 2
    phase=candidate
    case "$release" in
      */previous) phase=previous ;;
      */incumbent) phase=incumbent ;;
      */local-rollback.*) phase=local-rollback ;;
    esac
    if [[ "$1" == -f ]]; then
      [[ "$phase" == candidate && "${*:3}" == 'config --no-interpolate --no-env-resolution' ]]
      [[ "$2" == "${TRACE%/trace}/compose.override.yaml" ]]
      grep -Fq 'EXTERNAL_FEATURE_CONFIG: /run/feature/config.json' "$2"
      echo 'merge-host-override' >> "$TRACE"
      cat "$release/compose.yaml" "$2"
      exit 0
    fi
    case "$*" in
      'ps -q postgres') echo database ;;
      'config --format json')
        [[ "$FAIL_GATE" == independent_review || "$FAIL_GATE" == independent_review_unsafe ]]
        mode=false
        if [[ "$FAIL_GATE" == independent_review ]]; then mode=true; fi
        printf '{"services":{"app":{"environment":{"GRADE_BUSINESS_REPORT_REVIEW_EXTERNAL":"%s"}}}}\n' "$mode"
        ;;
      'config --images app')
        if [[ "$phase:$FAIL_GATE" == candidate:override_changes_image ]]; then
          printf '%s\n' "$WRONG_PREVIOUS_REF"
        else
          fixture_config_image "$release/image.env"
        fi ;;
      'ps -q app'|'ps --all --quiet app')
        if [[ "$phase" == previous ]]; then
          case "$FAIL_GATE" in
            no_previous_app) exit 0 ;;
            two_previous_apps) printf '%s\n' previous-app extra-app; exit 0 ;;
            change_after_backup)
              if grep -qx 'cleanup-scratch-db' "$TRACE"; then
                echo replacement-app
                exit 0
              fi ;;
          esac
        fi
        echo "$phase-app" ;;
      'exec -T postgres pg_dump '*) printf 'fixture-database-archive' ;;
      'up '*" app")
        if [[ "$FAIL_GATE" == independent_review ]]; then
          [[ ! -e "${TRACE%/trace}/review-gate-held" ]] || exit 17
        else
          [[ -e "${TRACE%/trace}/review-gate-held" ]] || exit 17
        fi
        if [[ "$phase:$FAIL_GATE" == previous:public ]]; then
          [[ "${GRADE_TEST_APP_IMAGE:-}" == "$PREVIOUS_REF" ]] || exit 17
        fi
        if [[ "$phase" == previous && ( "$FAIL_GATE" == mutable_previous_rollback ||
          "$FAIL_GATE" == tag_digest_rollback ) ]]; then
          [[ "${GRADE_TEST_APP_IMAGE:-}" == "$PREVIOUS_REF" ]] || exit 17
          echo 'rollback-pinned' >> "$TRACE"
        fi
        if [[ "$phase" == incumbent && ( "$FAIL_GATE" == legacy_unknown_rollback ||
          "$FAIL_GATE" == legacy_unknown_cache_rollback ) ]]; then
          [[ "${GRADE_TEST_APP_IMAGE:-}" == "$RUNTIME_REF" ]] || exit 17
          echo 'rollback-pinned' >> "$TRACE"
        fi
        if [[ "$phase" == local-rollback ]]; then
          [[ "${GRADE_TEST_APP_IMAGE:-}" == "$RUNTIME_ID" ]] || exit 17
        fi
        printf '%s\n' "start-$phase" >> "$TRACE" ;;
      'up '*" postgres") echo 'start-db' >> "$TRACE" ;;
      'stop app')
        [[ -e "${TRACE%/trace}/review-gate-held" ]] || exit 17
        echo 'stop-candidate' >> "$TRACE" ;;
    esac ;;
  inspect)
    if [[ "$2" == *'com.docker.compose.project.config_files'* ]]; then
      if grep -qx start-local-rollback "$TRACE"; then
        printf '%s\n' "${TRACE%/trace}"/releases/local-rollback.*/compose.yaml
        exit 0
      fi
      printf '%s\n' "$ACTIVE_RELEASE_CONFIG"
      exit 0
    fi
    if [[ "$2" == *'GRADE_BUSINESS_REPORT_REVIEW_EXTERNAL=true'* ]]; then
      if [[ "$FAIL_GATE" == independent_review || "$FAIL_GATE" == independent_review_unsafe ]]; then echo true; fi
      exit 0
    fi
    if [[ "$2" == *'.Config.Env'* && "$FAIL_GATE" == review_missing ]]; then
      echo 'inspect-external-review-config' >> "$TRACE"
      exit 17
    fi
    case "${@: -1}" in
      previous-app)
        case "$FAIL_GATE" in
          previous_alias) echo "true local-alias:test sha256:$(printf '%064d' 3)" ;;
          previous_drift) echo "true local-alias:test sha256:$(printf '%064d' 8)" ;;
          verified_drift_alias) echo "true local-alias:test sha256:$(printf '%064d' 8)" ;;
          verified_drift|verified_drift_rollback|runtime_changed|invalid_runtime_revision)
            echo "true $RUNTIME_REF sha256:$(printf '%064d' 8)" ;;
          legacy_unknown_wrong_launch)
            printf 'true %s sha256:%064d\n' "$UNRELATED_LEGACY_REF" 8 ;;
          legacy_unknown_snapshot_*)
            launch=$RUNTIME_LEGACY_REF
            if grep -qx start-local-rollback "$TRACE"; then
              launch=$RUNTIME_ID
            fi
            printf 'true %s %s\n' "$launch" "$RUNTIME_ID" ;;
          legacy_unknown_*) printf 'true %s sha256:%064d\n' "$RUNTIME_LEGACY_REF" 8 ;;
          previous_stopped) echo "false $PREVIOUS_REF sha256:$(printf '%064d' 3)" ;;
          previous_public_digest) echo "true $PREVIOUS_PUBLIC_REF sha256:$(printf '%064d' 3)" ;;
          previous_public_tag_moved) echo "true $PREVIOUS_PUBLIC_TAG sha256:$(printf '%064d' 3)" ;;
          previous_tag_with_digest|tag_digest_rollback)
            previous_ref=$PREVIOUS_TAG_DIGEST
            if grep -qx 'rollback-pinned' "$TRACE"; then
              previous_ref=$PREVIOUS_REF
            fi
            printf 'true %s sha256:%064d\n' "$previous_ref" 3 ;;
          missing_tag_different_container)
            printf 'true %s sha256:%064d\n' "$OTHER_PREVIOUS_TAG" 3 ;;
          previous_missing_pin_other_digest)
            printf 'true %s sha256:%064d\n' "$WRONG_PREVIOUS_REF" 3 ;;
          previous_mutable_tag|mutable_previous_rollback|previous_tag_moved|missing_trusted_digest|historical_literal_tag|\
          previous_incorrect_tag_digest|missing_tag_alias|previous_registry_unavailable)
            previous_ref=$PREVIOUS_TAG
            if grep -qx 'rollback-pinned' "$TRACE"; then
              previous_ref=$PREVIOUS_REF
            fi
            printf 'true %s sha256:%064d\n' "$previous_ref" 3 ;;
          *) echo "true $PREVIOUS_REF sha256:$(printf '%064d' 3)" ;;
        esac ;;
      candidate-app)
        if [[ "$FAIL_GATE" == legacy_unknown_snapshot_candidate_mismatch ]]; then
          printf 'true %s sha256:%064d\n' "$CANDIDATE_REF" 6
        else
          printf 'true %s sha256:%064d\n' "$CANDIDATE_REF" 2
        fi ;;
      incumbent-app) echo "true $RUNTIME_REF" ;;
      local-rollback-app) echo "true $RUNTIME_ID $RUNTIME_ID" ;;
      replacement-app) echo "true $PREVIOUS_REF sha256:$(printf '%064d' 3)" ;;
      database) echo "sha256:$(printf '%064d' 4)" ;;
      previous-container) echo true ;;
    esac | if [[ "$2" == '{{.State.Running}} {{.Config.Image}}' ]]; then cut -d ' ' -f 1-2; else cat; fi ;;
  image)
    if [[ "$1" == save ]]; then
      [[ "$2" == --output && "$4" == "$RUNTIME_ID" ]]
      printf '%s\n' "$RUNTIME_ID" > "$3"
      echo save-local-image >> "$TRACE"
      [[ "$FAIL_GATE" != legacy_unknown_snapshot_save_failed ]]
    elif [[ "$1" == load ]]; then
      [[ "$2" == --input && $(cat -- "$3") == "$RUNTIME_ID" ]]
      echo load-local-image >> "$TRACE"
      if [[ "$FAIL_GATE" == legacy_unknown_snapshot_wrong_archive ]]; then
        printf 'Loaded image ID: sha256:%064d\n' 9
      else
        printf 'Loaded image ID: %s\n' "$RUNTIME_ID"
      fi
    elif [[ "${3:-}" == *'.RepoDigests'* ]]; then
      case "${@: -1}" in
        "sha256:$(printf '%064d' 8)")
          printf 'unrecognized.example/service@sha256:%064d\n' 5
          case "$FAIL_GATE" in
            legacy_unknown_no_digest|legacy_unknown_snapshot_*) ;;
            legacy_unknown_cache_*)
              if grep -qx 'pull-recovery' "$TRACE"; then
                printf '%s\n' "$RUNTIME_REF"
              fi ;;
            *) printf '%s\n' "$RUNTIME_REF" ;;
          esac
          ;;
        "$PREVIOUS_TAG"|"sha256:$(printf '%064d' 3)")
          printf 'unrecognized.example/service@sha256:%064d\n' 1
          [[ "$FAIL_GATE" == missing_trusted_digest ]] || printf '%s\n' "$PREVIOUS_REF"
          ;;
        *) exit 17 ;;
      esac
    elif [[ "${3:-}" == '{{.Id}}' ]]; then
      case "${@: -1}" in
        "$RUNTIME_ID") printf '%s\n' "$RUNTIME_ID" ;;
        "$CANDIDATE_REF") printf 'sha256:%064d\n' 2 ;;
        "$PREVIOUS_REF")
          [[ "$FAIL_GATE" != previous_public_digest ]] || fixture_image_missing "$PREVIOUS_REF"
          printf 'sha256:%064d\n' 3 ;;
        "$PREVIOUS_PUBLIC_REF") printf 'sha256:%064d\n' 3 ;;
        "$WRONG_PREVIOUS_REF")
          [[ "$FAIL_GATE" != previous_missing_pin_other_digest ]] || fixture_image_missing "$WRONG_PREVIOUS_REF"
          printf 'sha256:%064d\n' 9 ;;
        "$PREVIOUS_TAG")
          case "$FAIL_GATE" in
            previous_tag_moved) printf 'sha256:%064d\n' 9 ;;
            missing_tag_alias|missing_tag_different_container) fixture_image_missing "$PREVIOUS_TAG" ;;
            previous_registry_unavailable)
              echo 'Error response from daemon: temporary image inspection failure' >&2
              exit 17 ;;
            *) printf 'sha256:%064d\n' 3 ;;
          esac ;;
        "$PREVIOUS_PUBLIC_TAG")
          case "$FAIL_GATE" in
            previous_tag_moved|previous_registry_unavailable) printf 'sha256:%064d\n' 3 ;;
            previous_public_tag_moved) printf 'sha256:%064d\n' 9 ;;
            *) fixture_image_missing "$PREVIOUS_PUBLIC_TAG" ;;
          esac ;;
        "$RUNTIME_REF")
          if [[ "$FAIL_GATE" == legacy_unknown_cache_* ]] && ! grep -qx 'pull-recovery' "$TRACE"; then
            fixture_image_missing "$RUNTIME_REF"
          fi
          case "$FAIL_GATE" in
            legacy_unknown_wrong_digest_id|legacy_unknown_cache_wrong_pulled_id) printf 'sha256:%064d\n' 9 ;;
            *) printf 'sha256:%064d\n' 8 ;;
          esac ;;
        *) fixture_image_missing "${@: -1}" ;;
      esac
    elif [[ "$*" == *"sha256:$(printf '%064d' 8)"* || "${@: -1}" == "$RUNTIME_REF" ]]; then
      if [[ "$FAIL_GATE" == invalid_runtime_revision || "$FAIL_GATE" == legacy_unknown_wrong_oci ]]; then
        printf '%s\n' "$PREVIOUS_REVISION"
      else
        printf '%s\n' "$RUNTIME_REVISION"
      fi
    elif [[ "${@: -1}" == "sha256:$(printf '%064d' 3)" || "${@: -1}" == "$PREVIOUS_REF" ||
      "${@: -1}" == "$PREVIOUS_PUBLIC_REF" || "${@: -1}" == "$PREVIOUS_TAG" ]]; then
      if [[ "$FAIL_GATE" == invalid_recorded_revision ]]; then
        printf '%s\n' "$RUNTIME_REVISION"
      else
        printf '%s\n' "$PREVIOUS_REVISION"
      fi
    elif [[ "$FAIL_GATE" == wrong_image ]]; then
      printf '%s\n' "$PREVIOUS_REVISION"
    else
      printf '%s\n' "$CANDIDATE_REVISION"
    fi ;;
  create)
    [[ " $* " == *' --network none '* ]]
    echo scratch-db ;;
  exec)
    case " $* " in
      *' pg_restore '*)
        [[ " $* " == *' --no-privileges '* ]]
        cat >/dev/null
        echo restore-db >> "$TRACE" ;;
      *' database psql -XqAtw '*)
        marker="${TRACE%/trace}/review-gate-held"
        trap 'rm -f -- "$marker"' EXIT
        reads=0
        while IFS= read -r sql; do
          case "$sql" in
            "SELECT count(*) FROM report_ai_review_runs WHERE status IN ('QUEUED','PARSING','REVIEWING','VALIDATING');")
              reads=$((reads + 1))
              case "$FAIL_GATE:$reads" in
                review_query_error:*) printf '查询失败\n'; exit 17 ;;
                review_timeout:*) echo 1 ;;
                review_drain:1)
                  [[ ! -e "$marker" && -e "${TRACE%/trace}/current" ]]
                  echo review-running >> "$TRACE"
                  echo 1 ;;
                review_drain:3)
                  [[ -e "$marker" ]]
                  echo review-admitted-before-lock >> "$TRACE"
                  echo 1 ;;
                *) echo 0 ;;
              esac ;;
            'SELECT pg_try_advisory_lock(271123889);')
              [[ ! -e "$marker" ]]
              touch "$marker"
              [[ "$FAIL_GATE" != review_drain ]] || echo review-gate-lock >> "$TRACE"
              echo t ;;
            'SELECT pg_advisory_unlock(271123889);')
              [[ -e "$marker" ]]
              rm -- "$marker"
              echo review-gate-unlock >> "$TRACE"
              echo t ;;
            'SELECT 1;')
              [[ -e "$marker" ]]
              if [[ "$FAIL_GATE" == review_gate_lost ]] && grep -qx start-candidate "$TRACE"; then
                echo disconnected
                exit 17
              fi
              echo 1 ;;
            *) exit 17 ;;
          esac
        done ;;
      *' psql '*) echo 1 ;;
    esac ;;
  run)
    case "${@: -1}" in
      smoke-config)
        [[ " $* " == *' --network none '* ]]
        echo smoke-config >> "$TRACE"
        [[ -n "$GRADE_SMOKE_ATTACHMENT_ID" ]] || exit 17 ;;
      migrate)
        if [[ " $* " == *' --network container:'* ]]; then
          [[ "$GRADE_BUSINESS_DSN" == *@127.0.0.1:5432/* ]]
          echo migrate-clone >> "$TRACE"
        else
          [[ " $* " == *' --network host '* && "$GRADE_BUSINESS_DSN" == *@127.0.0.1:15446/* ]]
          echo migrate-live >> "$TRACE"
          [[ "$FAIL_GATE" != migrate ]] || exit 17
        fi ;;
      smoke)
        [[ " $* " != *"$GRADE_SMOKE_PASSWORD"* ]]
        if [[ " $* " == *' --network container:'* ]]; then
          [[ " $* " == *'GRADE_SMOKE_METADATA_ONLY=true'* ]]
          echo smoke-previous >> "$TRACE"
          [[ "$FAIL_GATE" != previous ]] || exit 17
        else
          [[ " $* " == *' --network host '* && "$GRADE_SMOKE_BASE_URL" == 'https://test.invalid' ]]
          echo smoke-public >> "$TRACE"
          [[ "$FAIL_GATE" != public && "$FAIL_GATE" != first_public &&
            "$FAIL_GATE" != review_gate_lost &&
            "$FAIL_GATE" != verified_drift_rollback && "$FAIL_GATE" != mutable_previous_rollback &&
            "$FAIL_GATE" != tag_digest_rollback && "$FAIL_GATE" != legacy_unknown_rollback &&
            "$FAIL_GATE" != legacy_unknown_cache_rollback &&
            "$FAIL_GATE" != legacy_unknown_snapshot_rollback ]] || exit 17
        fi ;;
      sha256:*)
        [[ " $* " == *' --network container:'* && " $* " == *'GRADE_BUSINESS_COOKIE_SECURE=false'* ]]
        echo serve-previous >> "$TRACE"
        echo previous-container ;;
    esac ;;
  rm)
    printf 'cleanup-%s\n' "${@: -1}" >> "$TRACE"
    [[ "$FAIL_GATE:${@: -1}" != cleanup:scratch-db ]] || exit 17 ;;
  ps)
    if [[ "$FAIL_GATE" == missing_current ]]; then
      echo unmanaged-app
    fi ;;
  pull)
    case "$FAIL_GATE" in
      legacy_unknown_cache_*)
        case "${@: -1}" in
          "$RUNTIME_REF") echo 'pull-recovery' >> "$TRACE" ;;
          "$CANDIDATE_REF") echo 'pull-candidate' >> "$TRACE" ;;
          *) echo 'pull-unapproved-image' >> "$TRACE"; exit 18 ;;
        esac ;;
      legacy_unknown_snapshot_*)
        [[ "${@: -1}" == "$CANDIDATE_REF" ]]
        echo 'pull-candidate' >> "$TRACE" ;;
      historical_literal_tag|previous_incorrect_tag_digest|previous_incorrect_pin|missing_tag_different_container|\
      previous_missing_pin_other_digest|previous_tag_moved|previous_public_tag_moved|previous_registry_unavailable|\
      legacy_unknown_wrong_launch|legacy_unknown_no_label|legacy_unknown_direct_path|legacy_unknown_no_digest|\
      legacy_unknown_wrong_oci|legacy_unknown_wrong_digest_id)
        echo 'pull-candidate' >> "$TRACE" ;;
    esac ;;
  start) ;;
  *) exit 2 ;;
esac
BASH
chmod +x "$scratch/bin/"*

repository=jszn666test-registry-vpc.cn-hangzhou.cr.aliyuncs.com/full_lifecycle_management/db-assessment-filing-and-supervision-system
public_repository=${repository/-vpc./.}
export PREVIOUS_REF="$repository@sha256:$(printf '%064d' 1)"
export PREVIOUS_PUBLIC_REF="$public_repository@sha256:$(printf '%064d' 1)"
export PREVIOUS_TAG="$repository:historical-release"
export PREVIOUS_PUBLIC_TAG="$public_repository:historical-release"
export PREVIOUS_TAG_DIGEST="$PREVIOUS_TAG@sha256:$(printf '%064d' 1)"
export WRONG_PREVIOUS_TAG_DIGEST="$PREVIOUS_TAG@sha256:$(printf '%064d' 9)"
export WRONG_PREVIOUS_REF="$repository@sha256:$(printf '%064d' 9)"
export OTHER_PREVIOUS_TAG="$repository:other-release"
export CANDIDATE_REF="$repository@sha256:$(printf '%064d' 2)"
export RUNTIME_REF="$repository@sha256:$(printf '%064d' 5)"
export RUNTIME_ID="sha256:$(printf '%064d' 8)"
export PREVIOUS_REVISION=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
export CANDIDATE_REVISION=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
export RUNTIME_REVISION=eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
export PREVIOUS_LEGACY_REF=legacy.example/service:recorded-release
export RUNTIME_LEGACY_REF=legacy.example/service:running-release
export UNRELATED_LEGACY_REF=legacy.example/service:unrelated-release
export GRADE_SMOKE_BASE_URL=https://test.invalid
export GRADE_SMOKE_USERNAME=fixture-user
export GRADE_SMOKE_PASSWORD=fixture-secret
export GRADE_SMOKE_REPORT_ID=00000000-0000-4000-8000-000000000001
export GRADE_SMOKE_ATTACHMENT_ID=00000000-0000-4000-8000-000000000002

# 用途 运行原发布脚本并通过临时目录隔离发布文件及 Docker 调用。
# 参数 scenario 为指定的发布场景，包含可核验的运行版本偏移及失败门禁。
# 返回值 实际发布退出状态、操作顺序及当前版本与预期一致时成功。
run_scenario() {
  local scenario=$1 expected deploy_dir="$scratch/$1" status=0 current
  local expected_runtime='none none none' publishes=false cache_reference=''
  mkdir "$deploy_dir"
  if [[ "$scenario" == owner_override || "$scenario" == override_changes_image ]]; then
    cat > "$deploy_dir/compose.override.yaml" <<'YAML'
services:
  app:
    environment:
      EXTERNAL_FEATURE_CONFIG: /run/feature/config.json
YAML
  fi
  printf 'GRADE_TEST_DB_PASSWORD=%064d\n' 8 > "$deploy_dir/.env"
  if [[ "$scenario" != first && "$scenario" != first_public && "$scenario" != missing_current ]]; then
    mkdir -p "$deploy_dir/releases/previous"
    local previous_record="$deploy_dir/releases/previous/image.env"
    printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_REF" > "$previous_record"
    printf '%s\n' "$PREVIOUS_REVISION" > "$deploy_dir/releases/previous/platform.revision"
    expected_runtime="$PREVIOUS_REVISION $PREVIOUS_REVISION $PREVIOUS_REF"
    touch "$deploy_dir/releases/previous/compose.yaml"
    ln -s "$deploy_dir/releases/previous" "$deploy_dir/current"
    case "$scenario" in
      invalid_recorded_reference)
        printf 'GRADE_TEST_APP_IMAGE=unrecognized.example/service:mutable\n' > "$previous_record" ;;
      legacy_unknown_*)
        printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_LEGACY_REF" > "$previous_record" ;;
      previous_mutable_tag|mutable_previous_rollback|previous_tag_moved|missing_trusted_digest|historical_literal_tag|\
      missing_tag_alias|missing_tag_different_container|previous_registry_unavailable)
        printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_TAG" > "$previous_record" ;;
      previous_tag_with_digest|tag_digest_rollback)
        printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_TAG_DIGEST" > "$previous_record" ;;
      previous_incorrect_tag_digest)
        printf 'GRADE_TEST_APP_IMAGE=%s\n' "$WRONG_PREVIOUS_TAG_DIGEST" > "$previous_record" ;;
      previous_incorrect_pin|previous_missing_pin_other_digest)
        printf 'GRADE_TEST_APP_IMAGE=%s\n' "$WRONG_PREVIOUS_REF" > "$previous_record" ;;
      previous_public_digest)
        printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_PUBLIC_REF" > "$previous_record"
        expected_runtime="$PREVIOUS_REVISION $PREVIOUS_REVISION $PREVIOUS_PUBLIC_REF" ;;
      previous_public_tag_moved)
        printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_PUBLIC_TAG" > "$previous_record" ;;
      quoted_previous_digest)
        printf "GRADE_TEST_APP_IMAGE = '%s' # 由 Compose 解析历史环境记录\n" "$PREVIOUS_REF" \
          > "$previous_record" ;;
    esac
  fi
  sed "s|^deploy_dir=.*|deploy_dir='$deploy_dir'|" "$script_dir/github-test.sh" > "$deploy_dir/script"
  if [[ "$scenario" == review_timeout ]]; then
    sed 's/wait_for_review_drain 18000/wait_for_review_drain 1/' "$deploy_dir/script" > "$deploy_dir/timeout-script"
    mv -- "$deploy_dir/timeout-script" "$deploy_dir/script"
  fi
  export TRACE="$deploy_dir/trace" FAIL_GATE="$scenario"
  export ACTIVE_RELEASE_CONFIG=''
  case "$scenario" in
    verified_drift|verified_drift_alias|verified_drift_rollback|runtime_changed|invalid_runtime_revision)
      mkdir -p "$deploy_dir/releases/incumbent"
      printf 'GRADE_TEST_APP_IMAGE=%s\n' "$RUNTIME_REF" > "$deploy_dir/releases/incumbent/image.env"
      printf '%s\n' "$RUNTIME_REVISION" > "$deploy_dir/releases/incumbent/platform.revision"
      ACTIVE_RELEASE_CONFIG="$deploy_dir/releases/incumbent/compose.yaml"
      touch "$ACTIVE_RELEASE_CONFIG"
      expected_runtime="$PREVIOUS_REVISION $RUNTIME_REVISION $RUNTIME_REF"
      ;;
    legacy_unknown_*)
      local actual_release="$deploy_dir/releases/incumbent"
      if [[ "$scenario" == legacy_unknown_direct_path ]]; then
        actual_release="$deploy_dir/historical-copy"
      fi
      mkdir -p "$actual_release"
      printf 'GRADE_TEST_APP_IMAGE=%s\n' "$RUNTIME_LEGACY_REF" > "$actual_release/image.env"
      printf '%s\n' "$RUNTIME_REVISION" > "$actual_release/platform.revision"
      touch "$actual_release/compose.yaml"
      if [[ "$scenario" != legacy_unknown_no_label ]]; then
        ACTIVE_RELEASE_CONFIG="$actual_release/compose.yaml"
      fi
      expected_runtime="$PREVIOUS_REVISION $RUNTIME_REVISION $RUNTIME_REF"
      ;;
  esac
  touch "$TRACE"
  case "$scenario" in
    missing_trusted_digest|legacy_unknown_wrong_launch|legacy_unknown_wrong_oci|legacy_unknown_no_label|\
    legacy_unknown_direct_path|legacy_unknown_wrong_digest_id)
      if bash -s -- probe-current "$deploy_dir" recover < "$deploy_dir/script" > "$deploy_dir/probe-recover.log" 2>&1 ||
        [[ -s "$TRACE" ]]; then
        printf 'scenario %s must reject recovery without complete provenance\n' "$scenario" >&2
        cat "$TRACE" "$deploy_dir/probe-recover.log" >&2
        return 1
      fi ;;
  esac
  if [[ "$scenario" == legacy_unknown_cache_* || "$scenario" == legacy_unknown_snapshot_* ]]; then
    if bash -s -- probe-current "$deploy_dir" < "$deploy_dir/script" > "$deploy_dir/probe-strict.log" 2>&1 ||
      ! grep -Fq '运行镜像缺少受信镜像库的不可变摘要' "$deploy_dir/probe-strict.log"; then
      printf 'scenario %s did not reject the legacy version without recovery opt-in\n' "$scenario" >&2
      cat "$TRACE" "$deploy_dir/probe-strict.log" >&2
      return 1
    fi
    local recover_probe
    expected_runtime="$PREVIOUS_REVISION $RUNTIME_REVISION needs-cache sha256:$(printf '%064d' 8)"
    if ! recover_probe=$(bash -s -- probe-current "$deploy_dir" recover < "$deploy_dir/script") ||
      [[ "$recover_probe" != "$expected_runtime" || -s "$TRACE" ]]; then
      printf 'scenario %s failed to return the read-only recovery evidence\n' "$scenario" >&2
      printf 'expected: %s\nactual: %s\n' "$expected_runtime" "$recover_probe" >&2
      return 1
    fi
    cache_reference=$RUNTIME_REF
    case "$scenario" in
      legacy_unknown_snapshot_wrong_revision) cache_reference="local-snapshot:$PREVIOUS_REVISION" ;;
      legacy_unknown_snapshot_*) cache_reference="local-snapshot:$RUNTIME_REVISION" ;;
      legacy_unknown_cache_without_proof) cache_reference='' ;;
      legacy_unknown_cache_untrusted_pin) cache_reference=$RUNTIME_LEGACY_REF ;;
      legacy_unknown_cache_identity_mismatch)
        expected_runtime="$PREVIOUS_REVISION $RUNTIME_REVISION needs-cache sha256:$(printf '%064d' 9)" ;;
    esac
  fi
  local GRADE_SMOKE_ATTACHMENT_ID=$GRADE_SMOKE_ATTACHMENT_ID
  [[ "$scenario" != config ]] || GRADE_SMOKE_ATTACHMENT_ID=''
  if [[ "$scenario" == success || "$scenario" == previous_alias || "$scenario" == verified_drift ||
    "$scenario" == first || "$scenario" == root_owned_release || "$scenario" == previous_mutable_tag ||
    "$scenario" == previous_public_digest || "$scenario" == quoted_previous_digest ||
    "$scenario" == previous_tag_with_digest || "$scenario" == missing_tag_alias ||
    "$scenario" == legacy_unknown_verified ]]; then
    local probe
    probe=$(bash -s -- probe-current "$deploy_dir" < "$deploy_dir/script")
    if [[ "$probe" != "$expected_runtime" || -s "$TRACE" ]]; then
      printf 'scenario %s returned an invalid or mutating probe\n' "$scenario" >&2
      return 1
    fi
    if [[ "$scenario" == legacy_unknown_verified || "$scenario" == first ]]; then
      probe=$(bash -s -- probe-current "$deploy_dir" recover < "$deploy_dir/script")
      if [[ "$probe" != "$expected_runtime" || -s "$TRACE" ]]; then
        printf 'scenario %s returned an invalid or mutating opt-in probe\n' "$scenario" >&2
        return 1
      fi
    fi
  fi
  [[ "$scenario" != stale ]] || expected_runtime="$CANDIDATE_REVISION $PREVIOUS_REVISION $PREVIOUS_REF"
  [[ "$scenario" != runtime_changed ]] || expected_runtime="$PREVIOUS_REVISION $RUNTIME_REVISION $PREVIOUS_REF"
  local -a args=("$deploy_dir" "$CANDIDATE_REF" Zml4dHVyZQo= "$CANDIDATE_REVISION" "$expected_runtime")
  [[ -z "$cache_reference" ]] || args+=("$cache_reference")
  bash -s -- "${args[@]}" < "$deploy_dir/script" > "$deploy_dir/output" 2>&1 || status=$?
  current=$(readlink "$deploy_dir/current" || true)
  if [[ -e "$deploy_dir/review-gate-held" ]]; then
    printf 'scenario %s left the review gate open\n' "$scenario" >&2
    return 1
  fi
  local before_public first_public expected_current previous_problem=''
  before_public=$'smoke-config\nrestore-db\nmigrate-clone\nserve-previous\nsmoke-previous'
  before_public+=$'\ncleanup-previous-container\ncleanup-scratch-db'
  first_public=$'smoke-config\nstart-db\nrestore-db\nmigrate-clone\ncleanup-scratch-db'
  first_public+=$'\nmigrate-live\nstart-candidate\nsmoke-public'
  expected_current="$deploy_dir/releases/previous"
  case "$scenario" in
    stale|runtime_changed|wrong_image) expected='' ;;
    independent_review)
      publishes=true
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public'
      ;;
    independent_review_unsafe)
      expected="$before_public"
      previous_problem='候选平台配置会恢复内置审核服务'
      ;;
    review_missing)
      publishes=true
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public' ;;
    owner_override)
      publishes=true
      expected=$'smoke-config\nmerge-host-override\n'"${before_public#$'smoke-config\n'}"
      expected+=$'\nmigrate-live\nstart-candidate\nsmoke-public' ;;
    override_changes_image)
      expected=$'smoke-config\nmerge-host-override'
      previous_problem='主机 Compose 覆盖配置改变了候选应用镜像'
      ;;
    config) expected='smoke-config' ;;
    previous|cleanup) expected=$before_public ;;
    change_after_backup)
      expected=$before_public
      previous_problem='备份后实际运行版本或当前容器已变化'
      ;;
    migrate) expected="$before_public"$'\nmigrate-live' ;;
    review_query_error|review_timeout)
      expected="$before_public"
      previous_problem='未能确认审核队列清空，应用切换已中止'
      ;;
    review_drain)
      publishes=true
      expected="$before_public"$'\nreview-running\nreview-gate-lock\nreview-admitted-before-lock'
      expected+=$'\nreview-gate-unlock\nreview-gate-lock\nmigrate-live\nstart-candidate\nsmoke-public'
      ;;
    review_gate_lost)
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public'
      previous_problem='审核准入会话已断开，已暂停自动回退'
      ;;
    public) expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public\nstart-previous' ;;
    no_previous_app)
      expected=''
      previous_problem='当前发布的 Compose app 容器不存在'
      ;;
    two_previous_apps)
      expected=''
      previous_problem='当前发布匹配到多个 Compose app 容器'
      ;;
    previous_stopped)
      expected=''
      previous_problem='当前发布的 Compose app 容器未运行'
      ;;
    previous_drift|invalid_runtime_revision|invalid_recorded_reference)
      expected=''
      previous_problem='运行容器的镜像 ID 与发布记录不一致'
      ;;
    previous_tag_moved|previous_public_tag_moved|previous_incorrect_tag_digest|previous_incorrect_pin)
      expected=''
      previous_problem='历史发布镜像引用指向另一镜像 ID'
      ;;
    missing_tag_different_container)
      expected=''
      previous_problem='历史发布引用未能由实际容器的启动引用证实'
      ;;
    previous_missing_pin_other_digest)
      expected=''
      previous_problem='本机缺少历史发布记录指定的固定镜像摘要'
      ;;
    previous_registry_unavailable)
      expected=''
      previous_problem='无法查询历史发布镜像引用'
      ;;
    missing_current)
      expected=''
      expected_current=''
      previous_problem='找不到当前发布记录，但已有 Compose app 容器'
      ;;
    untrusted_release_owner)
      expected=''
      previous_problem='其归属超出部署账号和系统管理员'
      ;;
    missing_trusted_digest)
      expected=''
      previous_problem='运行镜像缺少受信镜像库的不可变摘要'
      ;;
    invalid_recorded_revision)
      expected=''
      previous_problem='实际容器镜像的 OCI 修订与其发布记录不对应'
      ;;
    historical_literal_tag)
      expected=''
      previous_problem='历史 Compose 配置无法使用已核验的回滚镜像摘要'
      ;;
    legacy_unknown_wrong_launch)
      expected=''
      previous_problem='历史配置与实际容器的启动引用不同'
      ;;
    legacy_unknown_no_label|legacy_unknown_direct_path)
      expected=''
      previous_problem='实际容器的 Compose 配置无法定位到可信发布目录'
      ;;
    legacy_unknown_no_digest|legacy_unknown_wrong_digest_id)
      expected=''
      previous_problem='运行镜像缺少受信镜像库的不可变摘要'
      ;;
    legacy_unknown_wrong_oci)
      expected=''
      previous_problem='实际容器镜像的 OCI 修订与其发布记录不对应'
      ;;
    legacy_unknown_rollback)
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public\nrollback-pinned\nstart-incumbent'
      ;;
    legacy_unknown_cache_repair)
      publishes=true
      expected=$'pull-recovery\npull-candidate\n'"$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public'
      ;;
    legacy_unknown_cache_rollback)
      expected=$'pull-recovery\npull-candidate\n'"$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public'
      expected+=$'\nrollback-pinned\nstart-incumbent'
      ;;
    legacy_unknown_cache_wrong_pulled_id)
      expected='pull-recovery'
      previous_problem='补齐的回滚镜像与已核验的运行镜像 ID 不一致'
      ;;
    legacy_unknown_cache_identity_mismatch)
      expected=''
      previous_problem='补齐回滚缓存前运行版本已变化'
      ;;
    legacy_unknown_cache_without_proof)
      expected=''
      previous_problem='运行镜像缺少受信镜像库的不可变摘要'
      ;;
    legacy_unknown_cache_untrusted_pin)
      expected=''
      ;;
    legacy_unknown_snapshot_success|legacy_unknown_snapshot_rollback|legacy_unknown_snapshot_candidate_mismatch)
      expected=$'save-local-image\nload-local-image\npull-candidate\n'"$before_public"
      expected+=$'\nmigrate-live\nstart-candidate\nsmoke-public'
      if [[ "$scenario" == legacy_unknown_snapshot_success ]]; then
        publishes=true
      else
        expected+=$'\nload-local-image\nstart-local-rollback'
        if [[ "$scenario" == legacy_unknown_snapshot_candidate_mismatch ]]; then
          previous_problem='候选容器的实际镜像未通过严格核验'
        fi
      fi ;;
    legacy_unknown_snapshot_wrong_revision)
      expected=''
      previous_problem='本机回滚快照与已授权的运行修订不一致'
      ;;
    legacy_unknown_snapshot_save_failed)
      expected='save-local-image'
      previous_problem='无法保存运行镜像的本机回滚归档'
      ;;
    legacy_unknown_snapshot_wrong_archive)
      expected=$'save-local-image\nload-local-image'
      previous_problem='回滚归档未载入预期的运行镜像 ID'
      ;;
    mutable_previous_rollback|tag_digest_rollback)
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public\nrollback-pinned\nstart-previous'
      ;;
    verified_drift_rollback)
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public\nstart-incumbent'
      ;;
    success|previous_alias|verified_drift|verified_drift_alias|root_owned_release|\
    previous_mutable_tag|previous_public_digest|quoted_previous_digest|previous_tag_with_digest|missing_tag_alias|\
    legacy_unknown_verified)
      publishes=true
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public'
      ;;
    first) publishes=true; expected=$first_public ;;
    first_public)
      expected="$first_public"$'\nstop-candidate'
      expected_current='' ;;
  esac
  if [[ -n "$previous_problem" ]] && ! grep -Fq -- "$previous_problem" "$deploy_dir/output"; then
    printf 'scenario %s did not diagnose its release mismatch\n' "$scenario" >&2
    cat "$TRACE" "$deploy_dir/output" >&2
    return 1
  fi
  if [[ $(cat "$TRACE") != "$expected" ]] ||
    { [[ "$publishes" == true ]] &&
      [[ $status != 0 || "$current" != "$deploy_dir"/releases/* || "$current" == */previous ||
        $(cat "$current/platform.revision") != "$CANDIDATE_REVISION" ]]; } ||
    { [[ "$publishes" == false ]] &&
      [[ $status == 0 || "$current" != "$expected_current" ]]; }; then
    printf 'scenario %s failed, status=%s\n' "$scenario" "$status" >&2
    cat "$TRACE" "$deploy_dir/output" >&2
    return 1
  fi
  if [[ "$scenario" == owner_override ]]; then
    grep -Fq 'EXTERNAL_FEATURE_CONFIG: /run/feature/config.json' "$current/compose.yaml"
  fi
  if [[ "$scenario" == legacy_unknown_snapshot_rollback || "$scenario" == legacy_unknown_snapshot_candidate_mismatch ]]; then
    [[ $(bash -s -- probe-current "$deploy_dir" recover < "$deploy_dir/script") == "$expected_runtime" ]]
  fi
}

for scenario in previous_alias no_previous_app two_previous_apps previous_stopped previous_drift change_after_backup \
  verified_drift verified_drift_alias verified_drift_rollback runtime_changed invalid_runtime_revision missing_current \
  root_owned_release untrusted_release_owner invalid_recorded_reference invalid_recorded_revision \
  previous_mutable_tag previous_public_digest quoted_previous_digest previous_tag_moved previous_public_tag_moved \
  missing_trusted_digest \
  mutable_previous_rollback historical_literal_tag previous_tag_with_digest tag_digest_rollback \
  previous_incorrect_tag_digest previous_incorrect_pin previous_missing_pin_other_digest \
  missing_tag_alias missing_tag_different_container previous_registry_unavailable \
  legacy_unknown_verified legacy_unknown_rollback legacy_unknown_wrong_launch legacy_unknown_no_label \
  legacy_unknown_direct_path legacy_unknown_no_digest legacy_unknown_wrong_oci legacy_unknown_wrong_digest_id \
  legacy_unknown_cache_repair legacy_unknown_cache_rollback legacy_unknown_cache_identity_mismatch \
  legacy_unknown_cache_wrong_pulled_id legacy_unknown_cache_without_proof legacy_unknown_cache_untrusted_pin \
  legacy_unknown_snapshot_success legacy_unknown_snapshot_rollback legacy_unknown_snapshot_candidate_mismatch \
  legacy_unknown_snapshot_wrong_revision \
  legacy_unknown_snapshot_save_failed legacy_unknown_snapshot_wrong_archive \
  stale wrong_image review_missing independent_review independent_review_unsafe owner_override override_changes_image \
  config previous cleanup migrate review_query_error review_timeout review_drain review_gate_lost public success first first_public; do
  run_scenario "$scenario"
done
printf '发布门禁顺序、失败中止与应用回滚测试通过。\n'
