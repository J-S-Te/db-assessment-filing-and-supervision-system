#!/usr/bin/env bash
set -euo pipefail
self=$(cd "$(dirname "$0")" && pwd)
scratch=$(mktemp -d)
trap 'find "$scratch" -depth -type f -delete; find "$scratch" -depth -type d -empty -delete' EXIT
mkdir "$scratch/bin" "$scratch/release"
sed "s|^root=.*|root=$scratch/release|" "$self/report-review-test.sh" >"$scratch/script"
export RELEASE_TEST_DIR=$scratch
export PATH="$scratch/bin:$PATH"
export PLATFORM_EXTERNAL=true

cat >"$scratch/bin/docker" <<'DOCKER'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  'inspect -f '*' db-assessment-filing-and-supervision-system-test-app-1')
    if [[ "$PLATFORM_EXTERNAL" == true ]]; then echo true; fi ;;
  'inspect -f '*' db-assessment-report-review-test-review-1')
    if [[ -f "$RELEASE_TEST_DIR/image" ]]; then cat "$RELEASE_TEST_DIR/image"; fi ;;
  'image inspect '*)
    [[ "$3" == ghcr.io/j-s-te/db-assessment-filing-and-supervision-system-report-review@sha256:* ]] ;;
  'exec -i '*' psql '*)
    while IFS= read -r query; do
        case "$query" in
          'SELECT count(*)'*) echo 0 ;;
          'SELECT pg_try_advisory_lock(271123889);') : >"$RELEASE_TEST_DIR/gate"; echo t ;;
          'SELECT 1;') [[ -f "$RELEASE_TEST_DIR/gate" ]]; echo 1 ;;
          *) exit 12 ;;
        esac
    done
    unlink "$RELEASE_TEST_DIR/gate" ;;
  'compose --project-name db-assessment-report-review-test '*)
    case "$*" in
      *' config --services') echo review ;;
      *' run --rm --no-deps --pull never review report-review-config') ;;
      *' up -d --no-deps --pull never review')
        [[ -f "$RELEASE_TEST_DIR/gate" ]]
        printf '%s\n' "$GRADE_REPORT_REVIEW_IMAGE" >"$RELEASE_TEST_DIR/image" ;;
      *) exit 13 ;;
    esac ;;
  *) exit 14 ;;
esac
DOCKER
cat >"$scratch/bin/curl" <<'CURL'
#!/usr/bin/env bash
set -euo pipefail
if [[ -n "${FAIL_DIGEST:-}" && "$(cat "$RELEASE_TEST_DIR/image")" == *"$FAIL_DIGEST" ]]; then exit 22; fi
case "${@: -1}" in
  'http://127.0.0.1:18444/readyz')
    if [[ "${FAKE_LEGACY_IMAGE:-false}" != true ]]; then
        printf 'X-Grade-Report-Review-External: true\r\n'
    fi ;;
  'http://127.0.0.1:18461/readyz') ;;
  'http://127.0.0.1:18461/review/') printf 303 ;;
  *) exit 15 ;;
esac
CURL
printf '#!/usr/bin/env bash\nexit 0\n' >"$scratch/bin/sleep"
chmod +x "$scratch/bin/"*
a=$(printf 'sha256:%064d' 1)
b=$(printf 'sha256:%064d' 2)
c=$(printf 'sha256:%064d' 3)
if PLATFORM_EXTERNAL=false SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"; then exit 21; fi
if SSH_ORIGINAL_COMMAND='uname -a' bash "$scratch/script"; then exit 22; fi
if FAKE_LEGACY_IMAGE=true SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"; then exit 24; fi
SSH_ORIGINAL_COMMAND="report-review-test publish $a" bash "$scratch/script"
SSH_ORIGINAL_COMMAND="report-review-test publish $b" bash "$scratch/script"
[[ "$(cat "$scratch/image")" == *"$b" ]]
SSH_ORIGINAL_COMMAND='report-review-test rollback' bash "$scratch/script"
[[ "$(cat "$scratch/image")" == *"$a" ]]
if FAIL_DIGEST="$c" SSH_ORIGINAL_COMMAND="report-review-test publish $c" bash "$scratch/script"; then exit 23; fi
[[ "$(cat "$scratch/image")" == *"$a" ]]
[[ "$(cut -d ' ' -f 1 "$scratch/release/state")" == *"$a" ]]
echo '审核专用发布、回退、拒绝越界和失败恢复测试通过。'
