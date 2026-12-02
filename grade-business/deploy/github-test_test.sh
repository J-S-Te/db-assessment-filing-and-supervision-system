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
  ln -s "$(command -v gstat)" "$scratch/bin/stat"
  ln -s "$(command -v gmv)" "$scratch/bin/mv"
  printf '#!/usr/bin/env bash\nexit 0\n' > "$scratch/bin/flock"
fi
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
    [[ "$release" != */previous ]] || phase=previous
    case "$*" in
      'ps -q postgres') echo database ;;
      'ps -q app') echo "$phase-app" ;;
      'run --rm -T --no-deps --pull never app report-review-config')
        echo 'report-review-config' >> "$TRACE"
        [[ "$FAIL_GATE" == review_ready ]] || exit 17 ;;
      'exec -T postgres pg_dump '*) printf 'fixture-database-archive' ;;
      'up '*" app") printf '%s\n' "start-$phase" >> "$TRACE" ;;
      'up '*" postgres") echo 'start-db' >> "$TRACE" ;;
      'stop app') echo 'stop-candidate' >> "$TRACE" ;;
    esac ;;
  inspect)
    if [[ "$2" == *'.Config.Env'* ]]; then
      if [[ "$FAIL_GATE" == review_missing || "$FAIL_GATE" == review_ready ]]; then
        echo true
      fi
      exit 0
    fi
    case "${@: -1}" in
      previous-app) echo "true $PREVIOUS_REF sha256:$(printf '%064d' 3)" ;;
      candidate-app) echo "true $CANDIDATE_REF" ;;
      database) echo "sha256:$(printf '%064d' 4)" ;;
      previous-container) echo true ;;
    esac | if [[ "$2" == '{{.State.Running}} {{.Config.Image}}' ]]; then cut -d ' ' -f 1-2; else cat; fi ;;
  image)
    if [[ "$FAIL_GATE" == wrong_image ]]; then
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
          [[ "$FAIL_GATE" != public && "$FAIL_GATE" != first_public ]] || exit 17
        fi ;;
      sha256:*)
        [[ " $* " == *' --network container:'* && " $* " == *'GRADE_BUSINESS_COOKIE_SECURE=false'* ]]
        echo serve-previous >> "$TRACE"
        echo previous-container ;;
    esac ;;
  rm)
    printf 'cleanup-%s\n' "${@: -1}" >> "$TRACE"
    [[ "$FAIL_GATE:${@: -1}" != cleanup:scratch-db ]] || exit 17 ;;
  pull|start) ;;
  *) exit 2 ;;
esac
BASH
chmod +x "$scratch/bin/"*

repository=jszn666test-registry-vpc.cn-hangzhou.cr.aliyuncs.com/full_lifecycle_management/db-assessment-filing-and-supervision-system
export PREVIOUS_REF="$repository@sha256:$(printf '%064d' 1)"
export CANDIDATE_REF="$repository@sha256:$(printf '%064d' 2)"
export PREVIOUS_REVISION=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
export CANDIDATE_REVISION=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
export GRADE_SMOKE_BASE_URL=https://test.invalid
export GRADE_SMOKE_USERNAME=fixture-user
export GRADE_SMOKE_PASSWORD=fixture-secret
export GRADE_SMOKE_REPORT_ID=00000000-0000-4000-8000-000000000001
export GRADE_SMOKE_ATTACHMENT_ID=00000000-0000-4000-8000-000000000002

# 用途 运行原发布脚本并通过临时目录隔离发布文件及 Docker 调用。
# 参数 scenario 为指定的失败环节或 success。
# 返回值 实际发布退出状态、操作顺序及当前版本与预期一致时成功。
run_scenario() {
  local scenario=$1 expected deploy_dir="$scratch/$1" status=0 current
  local expected_previous=none publishes=false
  mkdir "$deploy_dir"
  printf 'GRADE_TEST_DB_PASSWORD=%064d\n' 8 > "$deploy_dir/.env"
  if [[ "$scenario" != first && "$scenario" != first_public ]]; then
    mkdir -p "$deploy_dir/releases/previous"
    printf 'GRADE_TEST_APP_IMAGE=%s\n' "$PREVIOUS_REF" > "$deploy_dir/releases/previous/image.env"
    printf '%s\n' "$PREVIOUS_REVISION" > "$deploy_dir/releases/previous/platform.revision"
    expected_previous=$PREVIOUS_REVISION
    touch "$deploy_dir/releases/previous/compose.yaml"
    ln -s "$deploy_dir/releases/previous" "$deploy_dir/current"
  fi
  sed "s|^deploy_dir=.*|deploy_dir='$deploy_dir'|" "$script_dir/github-test.sh" > "$deploy_dir/script"
  export TRACE="$deploy_dir/trace" FAIL_GATE="$scenario"
  touch "$TRACE"
  local GRADE_SMOKE_ATTACHMENT_ID=$GRADE_SMOKE_ATTACHMENT_ID
  [[ "$scenario" != config ]] || GRADE_SMOKE_ATTACHMENT_ID=''
  [[ "$scenario" != stale ]] || expected_previous=$CANDIDATE_REVISION
  bash -s -- "$deploy_dir" "$CANDIDATE_REF" Zml4dHVyZQo= \
    "$CANDIDATE_REVISION" "$expected_previous" < "$deploy_dir/script" \
    > "$deploy_dir/output" 2>&1 || status=$?
  current=$(readlink "$deploy_dir/current" || true)
  local before_public first_public expected_current
  before_public=$'smoke-config\nrestore-db\nmigrate-clone\nserve-previous\nsmoke-previous'
  before_public+=$'\ncleanup-previous-container\ncleanup-scratch-db'
  first_public=$'smoke-config\nstart-db\nrestore-db\nmigrate-clone\ncleanup-scratch-db'
  first_public+=$'\nmigrate-live\nstart-candidate\nsmoke-public'
  expected_current="$deploy_dir/releases/previous"
  case "$scenario" in
    stale|wrong_image) expected='' ;;
    review_missing) expected=$'smoke-config\nreport-review-config' ;;
    config) expected='smoke-config' ;;
    previous|cleanup) expected=$before_public ;;
    migrate) expected="$before_public"$'\nmigrate-live' ;;
    public) expected="$before_public"$'\nmigrate-live\nstart-candidate\nsmoke-public\nstart-previous' ;;
    success|review_ready)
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

for scenario in stale wrong_image review_missing review_ready config previous cleanup migrate public success first first_public; do
  run_scenario "$scenario"
done
printf '发布门禁顺序、失败中止与应用回滚测试通过。\n'
