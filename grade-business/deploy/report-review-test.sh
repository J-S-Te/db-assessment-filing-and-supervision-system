#!/usr/bin/env bash
# 测试服专用受限 SSH 入口。由部署管理员安装，通过独立凭据调用。
set -euo pipefail
umask 077
root=/opt/db-assessment-filing-and-supervision-system/report-review-test
registry=ghcr.io
repository=ghcr.io/j-s-te/db-assessment-filing-and-supervision-system-report-review
project=db-assessment-report-review-test
db_container=db-assessment-filing-and-supervision-system-test-postgres-1
platform=db-assessment-filing-and-supervision-system-test-app-1

# SSH 原始命令仅用作数据。只接受一个固定动作或本镜像仓库的摘要。
command_text=${SSH_ORIGINAL_COMMAND:-}
if [[ "$command_text" =~ ^report-review-test\ publish\ (sha256:[a-f0-9]{64})$ ]]; then
    requested="$repository@${BASH_REMATCH[1]}"
elif [[ "$command_text" == 'report-review-test rollback' ]]; then
    requested=''
else
    echo '无效的报告审核发布命令。' >&2
    exit 2
fi
cd "$root"
exec 9>>"$root/deploy.lock"
flock -w 20 9

valid_ref() { [[ "$1" == "$repository@"* && "${1#*@}" =~ ^sha256:[a-f0-9]{64}$ ]]; }
compose() {
    local image=$1
    shift
    GRADE_REPORT_REVIEW_IMAGE="$image" docker compose --project-name "$project" \
        --project-directory "$root" --env-file "$root/review.env" -f "$root/compose.yaml" "$@"
}
running_image() {
    docker inspect -f '{{if .State.Running}}{{.Config.Image}}{{end}}' "$project-review-1" 2>/dev/null || true
}
healthy() {
    local image=$1 result
    for ((attempt=0; attempt<30; attempt++)); do
        if [[ "$(running_image)" == "$image" ]] &&
            curl --noproxy '*' --max-time 2 -fsS -o /dev/null http://127.0.0.1:18461/readyz; then
            result=$(curl --noproxy '*' --max-time 2 -sS -o /dev/null -w '%{http_code}' \
                http://127.0.0.1:18461/review/) || result=''
            [[ "$result" != 303 ]] || return 0
        fi
        sleep 2
    done
    return 1
}

platform_flag=$(docker inspect -f '{{range .Config.Env}}{{if eq . "GRADE_BUSINESS_REPORT_REVIEW_EXTERNAL=true"}}true{{end}}{{end}}' "$platform")
if [[ "$platform_flag" != true ]] ||
    ! curl --noproxy '*' --max-time 3 -fsS -D - -o /dev/null http://127.0.0.1:18460/readyz |
        tr -d '\r' | grep -Fxi 'X-Grade-Report-Review-External: true' >/dev/null; then
    echo '平台仍可能运行内置审核队列，须先完成流量及队列交接。' >&2
    exit 1
fi

active='' previous=''
if [[ -f "$root/state" ]]; then
    read -r active previous <"$root/state"
    valid_ref "$active"
    [[ -z "$previous" ]] || valid_ref "$previous"
fi
[[ "$(running_image)" == "$active" ]] || {
    echo '审核服务实际容器与发布记录不一致。' >&2
    exit 1
}
if [[ -z "$requested" ]]; then
    [[ -n "$previous" ]] || { echo '缺少可核验的上一版审核镜像。' >&2; exit 1; }
    requested=$previous
fi
valid_ref "$requested"
if [[ "$requested" == "$active" ]]; then
    healthy "$active"
    exit
fi

if ! docker image inspect "$requested" >/dev/null 2>&1; then
    IFS= read -r registry_user
    IFS= read -r registry_token
    [[ "$registry_user" =~ ^[A-Za-z0-9_-]{1,80}$ && -n "$registry_token" ]]
    # 注册表登录只写入该次发布的独立 Docker 配置。
    docker_config=$(mktemp -d)
    trap 'if [[ -f "$docker_config/config.json" ]]; then unlink "$docker_config/config.json"; fi; rmdir "$docker_config"' EXIT
    printf '%s\n' "$registry_token" | docker --config "$docker_config" login "$registry" -u "$registry_user" --password-stdin >/dev/null
    unset registry_token
    docker --config "$docker_config" pull "$requested"
fi
[[ "$(compose "$requested" config --services)" == review ]]
compose "$requested" run --rm --no-deps --pull never review report-review-config

# 与审核任务创建使用同一把锁，防止队列检查之后插入新任务。
# PostgreSQL 会话关闭后自动释放。已有任务在旧容器中继续运行。
gate_dir=$(mktemp -d)
mkfifo "$gate_dir/query" "$gate_dir/result"
exec 7<>"$gate_dir/query" 8<>"$gate_dir/result"
docker_config=${docker_config:-}
docker exec -i -e PGOPTIONS='-c statement_timeout=5000' "$db_container" \
    psql -XqAtw -v ON_ERROR_STOP=1 -U grade_business -d grade_business \
    <"$gate_dir/query" >"$gate_dir/result" 7>&- 8<&- 9>&- &
gate_pid=$!
close_gate() {
    exec 7>&- 8<&-
    wait "$gate_pid" 2>/dev/null || true
    unlink "$gate_dir/query"
    unlink "$gate_dir/result"
    rmdir "$gate_dir"
    if [[ -n "$docker_config" ]]; then
        if [[ -f "$docker_config/config.json" ]]; then unlink "$docker_config/config.json"; fi
        rmdir "$docker_config"
    fi
}
trap close_gate EXIT
trap 'exit 1' HUP INT TERM
gate_query() {
    printf '%s\n' "$1" >&7 && IFS= read -r -t 10 gate_value <&8
}
query="SELECT count(*) FROM report_ai_review_runs WHERE status IN ('QUEUED','PARSING','REVIEWING','VALIDATING');"
deadline=$((SECONDS+18000))
while ((SECONDS < deadline)); do
    gate_query "$query"
    [[ "$gate_value" =~ ^[0-9]+$ ]]
    if [[ "$gate_value" == 0 ]]; then
        gate_query 'SELECT pg_try_advisory_lock(271123889);'
        if [[ "$gate_value" == t ]]; then
            gate_query "$query"
            if [[ "$gate_value" == 0 ]]; then break; fi
            gate_query 'SELECT pg_advisory_unlock(271123889);'
            [[ "$gate_value" == t ]]
        fi
    fi
    sleep 5
done
((SECONDS < deadline))
[[ "$(running_image)" == "$active" ]]
gate_query 'SELECT 1;'
[[ "$gate_value" == 1 ]]
if compose "$requested" up -d --no-deps --pull never review && healthy "$requested"; then
    state_next=$(mktemp "$root/.state.XXXXXXXX")
    printf '%s %s\n' "$requested" "$active" >"$state_next"
    mv -T -- "$state_next" "$root/state"
    echo '独立报告审核容器切换及探活通过。'
else
    echo '候选审核服务不可用，恢复审核容器。' >&2
    if [[ -n "$active" ]]; then
        gate_query 'SELECT 1;'
        [[ "$gate_value" == 1 ]]
        compose "$active" up -d --no-deps --pull never review && healthy "$active"
    else
        compose "$requested" stop review
    fi
    exit 1
fi
