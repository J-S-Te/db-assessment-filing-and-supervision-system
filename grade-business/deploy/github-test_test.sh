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
cat > "$scratch/bin/docker" <<'BASH'
#!/usr/bin/env bash
set -euo pipefail

command=$1
shift
case "$command" in
  compose)
    shift 8
    release=${2%/compose.yaml}
    shift 2
    phase=candidate
    case "$release" in
      */previous) phase=previous ;;
      */incumbent) phase=incumbent ;;
    esac
    case "$*" in
      'ps -q postgres') echo database ;;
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
      'run --rm -T --no-deps --pull never app report-review-config')
        echo 'report-review-config' >> "$TRACE"
        [[ "$FAIL_GATE" == review_ready ]] || exit 17 ;;
      'exec -T postgres pg_dump '*) printf 'fixture-database-archive' ;;
      'up '*" app") printf '%s\n' "start-$phase" >> "$TRACE" ;;
      'up '*" postgres") echo 'start-db' >> "$TRACE" ;;
      'stop app') echo 'stop-candidate' >> "$TRACE" ;;
    esac ;;
  inspect)
    if [[ "$2" == *'com.docker.compose.project.config_files'* ]]; then
      printf '%s\n' "$ACTIVE_RELEASE_CONFIG"
      exit 0
    fi
    if [[ "$2" == *'.Config.Env'* ]]; then
      if [[ "$FAIL_GATE" == review_missing || "$FAIL_GATE" == review_ready ]]; then
        echo true
      fi
      exit 0
    fi
    case "${@: -1}" in
      previous-app)
        case "$FAIL_GATE" in
          previous_alias) echo "true local-alias:test sha256:$(printf '%064d' 3)" ;;
          previous_drift) echo "true local-alias:test sha256:$(printf '%064d' 8)" ;;
          verified_drift_alias) echo "true local-alias:test sha256:$(printf '%064d' 8)" ;;
          verified_drift|verified_drift_rollback|runtime_changed|invalid_runtime_revision)
            echo "true $RUNTIME_REF sha256:$(printf '%064d' 8)" ;;
          previous_stopped) echo "false $PREVIOUS_REF sha256:$(printf '%064d' 3)" ;;
          *) echo "true $PREVIOUS_REF sha256:$(printf '%064d' 3)" ;;
        esac ;;
      candidate-app) echo "true $CANDIDATE_REF" ;;
      incumbent-app) echo "true $RUNTIME_REF" ;;
      replacement-app) echo "true $PREVIOUS_REF sha256:$(printf '%064d' 3)" ;;
      database) echo "sha256:$(printf '%064d' 4)" ;;
      previous-container) echo true ;;
    esac | if [[ "$2" == '{{.State.Running}} {{.Config.Image}}' ]]; then cut -d ' ' -f 1-2; else cat; fi ;;
  image)
    if [[ "${3:-}" == '{{.Id}}' ]]; then
      case "${@: -1}" in
        "$PREVIOUS_REF") printf 'sha256:%064d\n' 3 ;;
        "$RUNTIME_REF") printf 'sha256:%064d\n' 8 ;;
        *) exit 17 ;;
      esac
    elif [[ "$*" == *"sha256:$(printf '%064d' 8)"* ]]; then
      if [[ "$FAIL_GATE" == invalid_runtime_revision ]]; then
        printf '%s\n' "$PREVIOUS_REVISION"
      else
        printf '%s\n' "$RUNTIME_REVISION"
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
      *' pg_restore '*) cat >/dev/null; echo restore-db >> "$TRACE" ;;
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
            "$FAIL_GATE" != verified_drift_rollback ]] || exit 17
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
  pull|start) ;;
  *) exit 2 ;;
esac
BASH
chmod +x "$scratch/bin/"*

repository=jszn666test-registry-vpc.cn-hangzhou.cr.aliyuncs.com/full_lifecycle_management/db-assessment-filing-and-supervision-system
export PREVIOUS_REF="$repository@sha256:$(printf '%064d' 1)"
export CANDIDATE_REF="$repository@sha256:$(printf '%064d' 2)"
export RUNTIME_REF="$repository@sha256:$(printf '%064d' 5)"
export PREVIOUS_REVISION=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
export CANDIDATE_REVISION=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
export RUNTIME_REVISION=eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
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
  local expected_runtime='none none none' publishes=false
  mkdir "$deploy_dir"
  printf 'GRADE_TEST_DB_PASSWORD=%064d\n' 8 > "$deploy_dir/.env"
  if [[ "$scenario" != first && "$scenario" != first_public && "$scenario" != missing_current ]]; then
    mkdir -p "$deploy_dir/releases/previous"
    printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_REF" > "$deploy_dir/releases/previous/image.env"
    printf '%s\n' "$PREVIOUS_REVISION" > "$deploy_dir/releases/previous/platform.revision"
    expected_runtime="$PREVIOUS_REVISION $PREVIOUS_REVISION $PREVIOUS_REF"
    touch "$deploy_dir/releases/previous/compose.yaml"
    ln -s "$deploy_dir/releases/previous" "$deploy_dir/current"
    if [[ "$scenario" == invalid_recorded_reference ]]; then
      printf 'GRADE_TEST_APP_IMAGE=unrecognized.example/service:mutable\n' \
        > "$deploy_dir/releases/previous/image.env"
    fi
  fi
  sed "s|^deploy_dir=.*|deploy_dir='$deploy_dir'|" "$script_dir/github-test.sh" > "$deploy_dir/script"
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
  esac
  touch "$TRACE"
  local GRADE_SMOKE_ATTACHMENT_ID=$GRADE_SMOKE_ATTACHMENT_ID
  [[ "$scenario" != config ]] || GRADE_SMOKE_ATTACHMENT_ID=''
  if [[ "$scenario" == success || "$scenario" == previous_alias || "$scenario" == verified_drift ||
    "$scenario" == first || "$scenario" == root_owned_release ]]; then
    local probe
    probe=$(bash -s -- probe-current "$deploy_dir" < "$deploy_dir/script")
    if [[ "$probe" != "$expected_runtime" || -s "$TRACE" ]]; then
      printf 'scenario %s returned an invalid or mutating probe\n' "$scenario" >&2
      return 1
    fi
  fi
  [[ "$scenario" != stale ]] || expected_runtime="$CANDIDATE_REVISION $PREVIOUS_REVISION $PREVIOUS_REF"
  [[ "$scenario" != runtime_changed ]] || expected_runtime="$PREVIOUS_REVISION $RUNTIME_REVISION $PREVIOUS_REF"
  bash -s -- "$deploy_dir" "$CANDIDATE_REF" Zml4dHVyZQo= \
    "$CANDIDATE_REVISION" "$expected_runtime" < "$deploy_dir/script" \
    > "$deploy_dir/output" 2>&1 || status=$?
  current=$(readlink "$deploy_dir/current" || true)
  local before_public first_public expected_current previous_problem=''
  before_public=$'smoke-config\nrestore-db\nmigrate-clone\nserve-previous\nsmoke-previous'
  before_public+=$'\ncleanup-previous-container\ncleanup-scratch-db'
  first_public=$'smoke-config\nstart-db\nrestore-db\nmigrate-clone\ncleanup-scratch-db'
  first_public+=$'\nmigrate-live\nstart-candidate\nsmoke-public'
  expected_current="$deploy_dir/releases/previous"
  case "$scenario" in
    stale|runtime_changed|wrong_image) expected='' ;;
    review_missing) expected=$'smoke-config\nreport-review-config' ;;
    config) expected='smoke-config' ;;
    previous|cleanup) expected=$before_public ;;
    change_after_backup)
      expected=$before_public
      previous_problem='备份后实际运行版本或当前容器已变化'
      ;;
    migrate) expected="$before_public"$'\nmigrate-live' ;;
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
    previous_drift|invalid_runtime_revision)
      expected=''
      previous_problem='运行容器的镜像 ID 与发布记录不一致'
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
    invalid_recorded_reference)
      expected=''
      previous_problem='发布记录的镜像引用不是部署镜像库的固定摘要'
      ;;
    verified_drift_rollback)
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public\nstart-incumbent'
      ;;
    success|review_ready|previous_alias|verified_drift|verified_drift_alias|root_owned_release)
      publishes=true
      expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public'
      if [[ "$scenario" == review_ready ]]; then
        expected=${expected/$'smoke-config\n'/$'smoke-config\nreport-review-config\n'}
      fi ;;
    first) publishes=true; expected=$first_public ;;
    first_public)
      expected="$first_public"$'\nstop-candidate'
      expected_current='' ;;
  esac
  if [[ -n "$previous_problem" ]] && ! grep -Fq -- "$previous_problem" "$deploy_dir/output"; then
    printf 'scenario %s did not diagnose its release mismatch\n' "$scenario" >&2
    cat "$deploy_dir/output" >&2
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
}

for scenario in previous_alias no_previous_app two_previous_apps previous_stopped previous_drift change_after_backup \
  verified_drift verified_drift_alias verified_drift_rollback runtime_changed invalid_runtime_revision missing_current \
  root_owned_release untrusted_release_owner invalid_recorded_reference \
  stale wrong_image review_missing review_ready config previous cleanup migrate public success first first_public; do
  run_scenario "$scenario"
done
printf '发布门禁顺序、失败中止与应用回滚测试通过。\n'
