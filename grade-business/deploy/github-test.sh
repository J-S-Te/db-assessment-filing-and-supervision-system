#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

deploy_dir=/opt/db-assessment-filing-and-supervision-system
project=db-assessment-filing-and-supervision-system-test
registry=jszn666test-registry-vpc.cn-hangzhou.cr.aliyuncs.com
image_repository=$registry/full_lifecycle_management/db-assessment-filing-and-supervision-system

# 用途 使用独立项目名和保存在部署目录的配置调用 Compose。
# 参数 release 为发布目录，后续参数原样传给 Compose。
# 返回值 Compose 的退出状态。
compose_release() {
  local release=$1
  shift
  docker compose --project-name "$project" --project-directory "$deploy_dir" \
    --env-file "$deploy_dir/.env" --env-file "$release/image.env" \
    -f "$release/compose.yaml" "$@"
}

# 用途 核对引用来自部署专用镜像库且固定到摘要。
# 参数 image 为候选或已发布镜像的完整引用。
# 返回值 镜像库及 SHA-256 摘要均有效时成功。
valid_image_reference() {
  local image=$1 digest=${1#"$image_repository@sha256:"}
  [[ "$image" == "$image_repository@sha256:$digest" && "$digest" =~ ^[0-9a-f]{64}$ ]]
}

# 用途 运行完成后自动删除的受限候选工具容器。
# 参数 原样传递容器网络、环境、镜像及子命令。
# 返回值 Docker 或候选工具的退出状态。
run_release_tool() {
  docker run --rm --pull never --cap-drop ALL --security-opt no-new-privileges:true "$@"
}

# 用途 校验或执行使用专用账号的认证冒烟。
# 参数 依次为镜像、Docker 网络、是否仅检查附件元数据、子命令和可选 URL。
# 返回值 配置有效或认证业务检查通过时成功。
run_release_smoke() (
  local image=$1 network=$2 metadata_only=$3 command=$4 review=true
  export GRADE_SMOKE_BASE_URL=${5:-${GRADE_SMOKE_BASE_URL:-}}
  if [[ "$metadata_only" == true ]]; then
    review=false
  fi
  run_release_tool --network "$network" \
    -e GRADE_SMOKE_BASE_URL -e GRADE_SMOKE_USERNAME -e GRADE_SMOKE_PASSWORD \
    -e GRADE_SMOKE_AREA_CODE -e GRADE_SMOKE_REPORT_ID -e GRADE_SMOKE_ATTACHMENT_ID \
    -e GRADE_SMOKE_METADATA_ONLY="$metadata_only" -e GRADE_SMOKE_CHECK_REVIEW="$review" \
    "$image" "$command"
)

# 用途 首次发布生成数据库口令，已有数据库时要求沿用原配置。
# 参数 无。
# 返回值 配置存在且有效时成功，无法安全生成时失败。
prepare_database_config() {
  local config="$deploy_dir/.env" volume temporary
  if [[ -f "$config" && ! -L "$config" && -O "$config" ]]; then
    [[ "$(stat -c '%a' "$config")" == 600 ]] || return 1
    grep -qEx 'GRADE_TEST_DB_PASSWORD=[a-f0-9]{64}' "$config"
    return
  fi
  [[ ! -e "$config" && ! -L "$config" ]] || return 1
  volume=$(docker volume ls -q --filter "label=com.docker.compose.project=$project" \
    --filter label=com.docker.compose.volume=database-data) || return 1
  [[ -z "$volume" && ! -L "$deploy_dir/current" ]] || {
    echo '已有发布或数据库卷，必须恢复原有数据库配置。' >&2
    return 1
  }
  temporary=$(mktemp "$deploy_dir/.env.XXXXXXXX") || return 1
  local password
  password=$(openssl rand -hex 32) || return 1
  printf 'GRADE_TEST_DB_PASSWORD=%s\n' "$password" > "$temporary" || return 1
  mv -T -- "$temporary" "$config"
}

# 用途 在断网的临时 PostgreSQL 完成恢复、候选迁移和回滚兼容演练。
# 参数 依次为数据库镜像 ID、备份目录、候选镜像和可选的上一版镜像 ID。
# 返回值 归档恢复、候选迁移和适用的上一版业务检查均通过时成功。
verify_database_backup() (
  local image=$1 backup=$2 candidate=$3 previous_image=$4 name database old_app=''
  local deadline=$((SECONDS + 60))
  name="grade-business-test-restore-$(basename -- "$backup")"
  database=$(docker create --name "$name" --network none --pull never \
    --tmpfs /var/lib/postgresql/data:rw -e POSTGRES_HOST_AUTH_METHOD=trust \
    -e POSTGRES_USER=grade_business -e POSTGRES_DB=grade_business "$image") || return 1
  trap 'status=$?
    if [[ -n "$old_app" ]]; then docker rm --force --volumes "$old_app" >/dev/null || status=1; fi
    docker rm --force --volumes "$database" >/dev/null || status=1
    exit "$status"' EXIT
  restore_database_archive "$database" "$backup" "$deadline" "$previous_image" || return 1

  local GRADE_BUSINESS_DSN=postgres://grade_business@127.0.0.1:5432/grade_business?sslmode=disable
  export GRADE_BUSINESS_DSN
  run_release_tool --network "container:$database" -e GRADE_BUSINESS_DSN "$candidate" migrate ||
    return 1
  if [[ -z "$previous_image" ]]; then
    echo '首次发布已演练备份恢复和迁移，当前没有可演练的上一版应用。'
    return 0
  fi

  old_app=$(docker run --detach --name "$name-app" --pull never --network "container:$database" \
    --cap-drop ALL --security-opt no-new-privileges:true --log-driver none \
    -e GRADE_BUSINESS_DSN -e GRADE_BUSINESS_RUN_MIGRATIONS=false \
    -e GRADE_BUSINESS_ADDR=127.0.0.1:18444 -e GRADE_BUSINESS_COOKIE_SECURE=false \
    "$previous_image") || return 1
  wait_for_isolated_application "$database" "$old_app" || return 1
  run_release_smoke "$candidate" "container:$database" true smoke http://127.0.0.1:18444
)

# 用途 在临时数据库恢复归档并确认已有环境的迁移历史也已恢复。
# 参数 依次为数据库容器、备份目录、就绪期限和可选的上一版镜像 ID。
# 返回值 PostgreSQL 启动、归档恢复和适用的迁移历史校验通过时成功。
restore_database_archive() {
  local database=$1 backup=$2 deadline=$3 previous_image=$4
  docker start "$database" > /dev/null || return 1
  until docker exec "$database" pg_isready -q -h 127.0.0.1 -U grade_business -d grade_business; do
    ((SECONDS < deadline)) || return 1
    sleep 1
  done
  docker exec -i "$database" pg_restore --username=grade_business --dbname=grade_business \
    --no-owner --exit-on-error < "$backup/database.dump" > "$backup/restore.log" 2>&1 || return 1
  if [[ -n "$previous_image" ]]; then
    docker exec "$database" psql -XAtw -v ON_ERROR_STOP=1 -U grade_business -d grade_business \
      -c 'SELECT 1 FROM schema_migrations LIMIT 1' >> "$backup/restore.log" 2>&1 || return 1
    grep -qx '1' "$backup/restore.log" || return 1
  fi
}

# 用途 在上一版应用的隔离网络内等待数据库就绪探针。
# 参数 database 为共享网络的数据库容器，application 为上一版应用容器。
# 返回值 上一版仍在运行且回环就绪探针成功时返回零。
wait_for_isolated_application() {
  local database=$1 application=$2 state deadline=$((SECONDS + 60))
  until ((SECONDS >= deadline)); do
    state=$(docker inspect --format '{{.State.Running}}' "$application") || return 1
    [[ "$state" == true ]] || return 1
    if docker exec "$database" wget -q -T 3 -O /dev/null http://127.0.0.1:18444/readyz 2>/dev/null; then
      return 0
    fi
    sleep 1
  done
  return 1
}

# 用途 保存 PostgreSQL 备份并在隔离数据库演练升级和应用回滚。
# 参数 release 为提供当前数据库的发布目录，candidate 和 previous_image 为应用镜像。
# 返回值 校验和、隔离恢复、候选迁移及适用的回滚兼容检查通过时成功。
backup_database() {
  local release=$1 candidate=$2 previous_image=$3 backup database image
  backup=$(mktemp -d "$deploy_dir/backups/$(date -u +%Y%m%dT%H%M%SZ).XXXXXXXX") || return 1
  database=$(compose_release "$release" ps -q postgres) || return 1
  image=$(docker inspect --format '{{.Image}}' "$database") || return 1
  compose_release "$release" exec -T postgres \
    pg_dump --username=grade_business --dbname=grade_business --format=custom \
    > "$backup/database.dump.partial" || return 1
  test -s "$backup/database.dump.partial" || return 1
  mv -- "$backup/database.dump.partial" "$backup/database.dump" || return 1
  (cd "$backup" && sha256sum database.dump > SHA256SUMS && sha256sum -c --status SHA256SUMS) ||
    return 1
  if ! verify_database_backup "$image" "$backup" "$candidate" "$previous_image"; then
    printf '隔离数据库恢复、候选迁移或上一版兼容验证失败：%s\n' "$backup" >&2
    return 1
  fi
  printf '数据库备份和适用的隔离演练已通过：%s\n' "$backup/database.dump"
}

# 用途 确认记录中的上一版与当前实际在运行的不可变应用镜像一致。
# 参数 release 为已发布目录。
# 返回值 输出实际运行的镜像 ID，记录与运行容器不符时失败。
running_release_image() {
  local release=$1 expected container state image
  expected=$(sed -n 's/^GRADE_TEST_APP_IMAGE=//p' "$release/image.env") || return 1
  valid_image_reference "$expected" || return 1
  container=$(compose_release "$release" ps -q app) || return 1
  [[ -n "$container" ]] || return 1
  state=$(docker inspect --format '{{.State.Running}} {{.Config.Image}} {{.Image}}' "$container") ||
    return 1
  image=${state#"true $expected "}
  [[ "$image" =~ ^sha256:[0-9a-f]{64}$ ]] || return 1
  printf '%s\n' "$image"
}

# 用途 独立应用已通过隔离演练的候选数据库迁移。
# 参数 image 为候选镜像摘要引用。
# 返回值 业务数据库迁移命令的退出状态。
apply_live_migration() (
  local image=$1 password
  password=$(sed -n 's/^GRADE_TEST_DB_PASSWORD=//p' "$deploy_dir/.env") || return 1
  [[ "$password" =~ ^[a-f0-9]{64}$ ]] || return 1
  export GRADE_BUSINESS_DSN="postgres://grade_business:$password@127.0.0.1:15446/grade_business?sslmode=disable"
  run_release_tool --network host -e GRADE_BUSINESS_DSN "$image" migrate
)

# 用途 核对预期镜像的容器和应用本地健康响应。
# 参数 release 为发布目录，image 为应运行的镜像摘要引用。
# 返回值 限时内容器、数据库就绪探针和首页均可用时成功。
wait_for_application() {
  local release=$1 image=$2 container state deadline=$((SECONDS + 90))
  until ((SECONDS >= deadline)); do
    container=$(compose_release "$release" ps -q app) || return 1
    if [[ -n "$container" ]]; then
      state=$(docker inspect --format '{{.State.Running}} {{.Config.Image}}' "$container") ||
        return 1
      if [[ "$state" == "true $image" ]] &&
        curl --noproxy '*' -fsS --max-time 3 http://127.0.0.1:18444/readyz > /dev/null &&
        curl --noproxy '*' -fsS --max-time 3 http://127.0.0.1:18444/ > /dev/null; then
        return 0
      fi
    fi
    sleep 2
  done
  return 1
}

# 用途 核对候选应用已收到流水线注入的 DeepSeek 密钥。
# 参数 release 为候选发布目录。
# 返回值 候选容器已收到密钥时成功，且仅记录核验结果。
verify_deepseek_key() {
  local release=$1
  [[ -n "${DEEPSEEK_API_KEY:-}" ]] || return 0
  compose_release "$release" exec -T app sh -c 'test -n "${DEEPSEEK_API_KEY:-}"' || return 1
  echo '已核对候选应用收到 DeepSeek 运行密钥。'
}

# 用途 应用发布失败时重新启动上一版，首发失败时停止候选应用。
# 参数 candidate 为失败的发布目录，previous 为上一版目录或空值。
# 返回值 完成应用回退或停止时成功，处理失败时返回错误。
restore_application() {
  local candidate=$1 previous=$2 previous_image
  if [[ -z "$previous" ]]; then
    compose_release "$candidate" stop app
    return
  fi
  previous_image=$(sed -n 's/^GRADE_TEST_APP_IMAGE=//p' "$previous/image.env") || return 1
  compose_release "$previous" up --detach --no-deps --pull never app &&
    wait_for_application "$previous" "$previous_image"
}

# 用途 备份并演练升级后迁移数据库，通过内外探针后切换当前发布记录。
# 参数 依次为部署目录、ACR 摘要引用、Compose 配置、候选提交和已核对的线上提交。
# 返回值 发布实际健康时成功，失败时返回非零。
deploy_test() {
  if [[ $# != 5 || "$1" != "$deploy_dir" || ! -d "$deploy_dir" ||
    ! -O "$deploy_dir" || ! -w "$deploy_dir" ||
    "$(realpath -e -- "$deploy_dir")" != "$deploy_dir" ]]; then
    echo '需要管理员预先创建由部署账号拥有的独立 /opt 目录。' >&2
    return 1
  fi

  local image=$2 payload=$3 revision=$4 expected_previous=$5
  local candidate previous='' previous_image='' previous_revision=none database_release
  local current_app review_enabled
  local digest=${image#"$image_repository@sha256:"}
  valid_image_reference "$image" &&
    [[ ${#payload} -le 16384 && "$revision" =~ ^[0-9a-f]{40}$ ]] || return 1
  unset GRADE_TEST_APP_IMAGE GRADE_TEST_DB_PASSWORD
  [[ ! -L "$deploy_dir/.deploy.lock" ]] || return 1
  exec 9>>"$deploy_dir/.deploy.lock"
  flock -w 60 9
  [[ ! -L "$deploy_dir/releases" && ! -L "$deploy_dir/backups" ]] || return 1
  mkdir -p -- "$deploy_dir/releases" "$deploy_dir/backups"
  if [[ -e "$deploy_dir/current" || -L "$deploy_dir/current" ]]; then
    [[ -L "$deploy_dir/current" ]] || return 1
    previous=$(realpath -e -- "$deploy_dir/current")
    [[ "$previous" == "$deploy_dir/releases/"* && -f "$previous/compose.yaml" &&
      -f "$previous/image.env" ]] || return 1
    previous_revision=$(cat -- "$previous/platform.revision") || return 1
  fi
  if [[ "$previous_revision" != "$expected_previous" ]]; then
    echo '线上修订已变化，发布必须重新核对提交历史。' >&2
    return 1
  fi

  docker pull "$image"
  if [[ "$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")" != "$revision" ]]; then
    echo '候选镜像的来源提交与流水线提交不一致。' >&2
    return 1
  fi
  if ! run_release_smoke "$image" none false smoke-config; then
    echo '公网认证冒烟配置无效，发布已中止。' >&2
    return 1
  fi
  prepare_database_config
  candidate=$(mktemp -d "$deploy_dir/releases/${digest:0:12}.XXXXXXXX")
  printf '%s' "$payload" | base64 --decode > "$candidate/compose.yaml"
  printf 'GRADE_TEST_APP_IMAGE=%s\n' "$image" > "$candidate/image.env"
  printf '%s\n' "$revision" > "$candidate/platform.revision"
  compose_release "$candidate" config --quiet
  database_release=$candidate
  if [[ -n "$previous" ]]; then
    previous_image=$(running_release_image "$previous") || {
      echo '无法确认实际运行的上一版应用镜像，发布已中止。' >&2
      return 1
    }
    current_app=$(compose_release "$previous" ps -q app) || return 1
    review_enabled=$(docker inspect --format '{{range .Config.Env}}{{if and (eq (index (split . "=") 0) "GRADE_BUSINESS_AI_REVIEW_CONFIG") (ne . "GRADE_BUSINESS_AI_REVIEW_CONFIG=")}}true{{end}}{{end}}' "$current_app") || return 1
    if [[ "$review_enabled" == true ]] &&
      ! compose_release "$candidate" run --rm -T --no-deps --pull never app report-review-config </dev/null; then
      echo '候选镜像或 Compose 缺少可用的报告审核运行配置，已保留线上版本。' >&2
      return 1
    fi
    database_release=$previous
  else
    compose_release "$candidate" up --detach --wait --wait-timeout 90 postgres
  fi
  backup_database "$database_release" "$image" "$previous_image"
  if ! apply_live_migration "$image"; then
    echo '测试环境数据库迁移失败，应用切换已中止。' >&2
    return 1
  fi

  if compose_release "$candidate" up --detach --no-deps --pull never app &&
    verify_deepseek_key "$candidate" &&
    wait_for_application "$candidate" "$image" &&
    run_release_smoke "$image" host false smoke &&
    ln -s -- "$candidate" "$candidate/.current" &&
    mv -Tf -- "$candidate/.current" "$deploy_dir/current"; then
    echo '公网认证冒烟已通过。'
    printf '测试环境发布成功：%s\n' "$image"
    return 0
  fi

  echo '候选应用启动、健康检查或公网认证冒烟失败，尝试恢复应用，保留数据库与备份。' >&2
  if ! restore_application "$candidate" "$previous"; then
    echo '应用恢复失败，需人工核查应用和数据库状态。' >&2
  fi
  return 1
}

deploy_test "$@"
