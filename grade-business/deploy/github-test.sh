#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

deploy_dir=/opt/db-assessment-filing-and-supervision-system
project=db-assessment-filing-and-supervision-system-test
registry=jszn666test-registry-vpc.cn-hangzhou.cr.aliyuncs.com
image_repository=$registry/full_lifecycle_management/db-assessment-filing-and-supervision-system
public_image_repository=${image_repository/-vpc./.}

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

# 用途 确认旧版 Compose 会实际应用已核验的回滚镜像。
# 参数 release 为历史发布目录，image 为经核验的固定摘要或本机镜像 ID。
# 返回值 应用生效镜像等于该引用时成功，否则中止应用切换。
verify_rollback_image() {
  local release=$1 image=$2 effective
  effective=$(GRADE_TEST_APP_IMAGE="$image" compose_release "$release" config --images app) || return 1
  if [[ "$effective" != "$image" ]]; then
    echo '历史 Compose 配置无法使用已核验的回滚镜像摘要。' >&2
    return 1
  fi
}

# 用途 核对引用来自部署专用镜像库且固定到摘要。
# 参数 image 为候选或已发布镜像的完整引用。
# 返回值 镜像库及 SHA-256 摘要均有效时成功。
valid_image_reference() {
  local image=$1 digest=${1#"$image_repository@sha256:"}
  [[ "$image" == "$image_repository@sha256:$digest" && "$digest" =~ ^[0-9a-f]{64}$ ]]
}

# 用途 解析已知镜像库的历史引用，用固定摘要优先于同一引用中的标签。
# 参数 reference 为 Compose 发布记录或容器启动时使用的镜像引用。
# 返回值 输出规范化后的标签或固定摘要后缀，仓库或格式未知时失败。
trusted_reference_suffix() {
  local reference=$1 canonical suffix
  canonical=${reference/#"$public_image_repository"/"$image_repository"}
  suffix=${canonical#"$image_repository"}
  [[ "$canonical" == "$image_repository$suffix" ]] || return 1
  if [[ "$suffix" =~ ^(:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127})?(@sha256:[0-9a-f]{64})$ ]]; then
    printf '%s\n' "${BASH_REMATCH[2]}"
  elif [[ "$suffix" =~ ^:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]]; then
    printf '%s\n' "$suffix"
  else
    return 1
  fi
}

# 用途 为允许的历史镜像引用找到本机实际可用的镜像身份。
# 参数 suffix 为核验过的标签或摘要后缀，image 为当前运行的不可变镜像 ID。
# 参数 reference 为原引用，用于优先查询其指定的镜像库。
# 返回值 输出匹配的 ACR 引用。镜像不同返回 1，地址均不存在返回 2，查询异常返回 3。
matching_registry_reference() {
  local suffix=$1 image=$2 reference=$3 alias actual
  local primary=$image_repository mirror=$public_image_repository
  if [[ "$reference" == "$public_image_repository"* ]]; then
    primary=$public_image_repository
    mirror=$image_repository
  fi
  for alias in "$primary$suffix" "$mirror$suffix"; do
    if ! actual=$(LC_ALL=C docker image inspect --format '{{.Id}}' "$alias" 2>&1); then
      if [[ "$actual" == *'No such image:'* || "$actual" == *'No such object:'* ]]; then
        continue
      fi
      echo '无法查询历史发布镜像引用。' >&2
      return 3
    fi
    if [[ "$actual" == "$image" ]]; then
      printf '%s\n' "$alias"
      return 0
    fi
    return 1
  done
  return 2
}

# 用途 从实际运行镜像的本机记录中核验可用于回滚的受信仓库固定摘要。
# 参数 image 为实际容器记录的不可变镜像 ID。
# 返回值 输出解析到同一镜像 ID 的受信摘要，缺少摘要返回 2，证据冲突或查询异常返回 1。
trusted_running_digest() {
  local image=$1 digests item suffix resolved status conflicting=false
  digests=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$image") || return 1
  while IFS= read -r item; do
    suffix=$(trusted_reference_suffix "$item") || continue
    [[ "$suffix" == @sha256:* ]] || continue
    if resolved=$(matching_registry_reference "$suffix" "$image" "$item"); then
      printf '%s\n' "$resolved"
      return 0
    else
      status=$?
      ((status != 3)) || return 1
      if ((status == 1)); then
        conflicting=true
      fi
    fi
  done <<< "$digests"
  echo '运行镜像缺少受信镜像库的不可变摘要。' >&2
  [[ "$conflicting" == false ]] || return 1
  return 2
}

# 用途 用实际容器镜像绑定历史引用和源码修订，并为回滚选取固定摘要。
# 参数 reference、image、revision 为发布记录中的镜像、实际镜像 ID 和记录的 Git 修订。
# 参数 launch_reference 为 Docker 记录的实际容器启动镜像引用。
# 参数 verified_runtime_record 为 true 时，允许按实际容器的可信发布目录补证历史别名。
# 参数 mode 为 recover 时，在已核实历史容器来源后允许报告缺少回滚摘要。
# 返回值 输出同一镜像可用的受信固定摘要，缺少身份或出处证明时失败。
pinned_running_reference() {
  local reference=$1 image=$2 revision=$3 launch_reference=$4 verified_runtime_record=${5:-false}
  local mode=${6:-strict} suffix resolved actual_revision status=0
  suffix=$(trusted_reference_suffix "$reference") || {
    if [[ "$verified_runtime_record" != true ]]; then
      echo '历史发布镜像不是受信仓库中的有效引用。' >&2
      return 1
    fi
    if [[ "$reference" != "$launch_reference" ]]; then
      echo '历史配置与实际容器的启动引用不同，无法从运行镜像补证。' >&2
      return 1
    fi
  }
  actual_revision=$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image") ||
    return 1
  if [[ "$actual_revision" != "$revision" ]]; then
    echo '实际容器镜像的 OCI 修订与其发布记录不对应。' >&2
    return 1
  fi
  if [[ -z "$suffix" ]]; then
    if resolved=$(trusted_running_digest "$image"); then
      echo '已从实际容器核验历史发布记录及受信固定镜像摘要。' >&2
      printf '%s\n' "$resolved"
      return 0
    else
      status=$?
    fi
    [[ "$mode" == recover && "$status" == 2 ]] || return 1
    printf 'needs-cache\n'
    return 0
  fi
  resolved=$(matching_registry_reference "$suffix" "$image" "$reference") || status=$?
  ((status != 3)) || return 1
  if ((status == 1)); then
    echo '历史发布镜像引用指向另一镜像 ID。' >&2
    return 1
  fi
  if ((status == 2)) && [[ "$suffix" == @sha256:* ]]; then
    echo '本机缺少历史发布记录指定的固定镜像摘要。' >&2
    return 1
  fi
  if ((status == 2)) && [[ "$(trusted_reference_suffix "$launch_reference")" != "$suffix" ]]; then
    echo '历史发布引用未能由实际容器的启动引用证实。' >&2
    return 1
  fi
  if [[ "$resolved" == *@sha256:* ]]; then
    printf '%s\n' "$resolved"
    return 0
  fi
  trusted_running_digest "$image"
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

# 用途 确认调用目标为发布账号拥有的专用目录。
# 参数 path 为调用方提供的测试发布目录。
# 返回值 路径有效时成功，否则拒绝探测或发布。
valid_deploy_directory() {
  local path=$1
  [[ "$path" == "$deploy_dir" && -d "$path" && -O "$path" && -w "$path" &&
    "$(realpath -e -- "$path")" == "$path" ]]
}

# 用途 校验发布记录属于当前部署账号或系统管理员。
# 参数 path 为已经定位的目录或发布文件。
# 返回值 受信属主返回零，无法读取或归属其他账号时失败。
trusted_release_owner() {
  local owner
  owner=$(stat -c '%u' -- "$1") || return 1
  [[ "$owner" == 0 || "$owner" == "$EUID" ]]
}

# 用途 从 Compose 文件位置识别专用发布目录下的一次完整发布。
# 参数 config 为当前指针或 Docker Compose 标记中的配置文件路径。
# 返回值 输出可信发布目录，路径越界、存在软链或缺少发布文件时失败。
release_directory() {
  local config=$1 directory=${1%/compose.yaml} leaf
  leaf=${directory#"$deploy_dir/releases/"}
  [[ "$config" == "$directory/compose.yaml" && "$directory" == "$deploy_dir/releases/$leaf" &&
    "$leaf" =~ ^[a-zA-Z0-9._-]+$ && "$leaf" != . && "$leaf" != .. &&
    "$(realpath -e -- "$directory")" == "$directory" ]] || return 1
  trusted_release_owner "$directory" || return 1
  local name
  for name in compose.yaml image.env platform.revision; do
    [[ -f "$directory/$name" && ! -L "$directory/$name" ]] &&
      trusted_release_owner "$directory/$name" || return 1
  done
  printf '%s\n' "$directory"
}

# 用途 读取一份发布记录中的源码修订和 Compose 实际解析的应用镜像。
# 参数 directory 为通过路径约束的发布目录。
# 返回值 输出 Git 修订及镜像引用，文件无法读取或不可解析时失败。
read_release_record() {
  local directory=$1 revision reference
  revision=$(cat -- "$directory/platform.revision") || return 1
  if [[ ! "$revision" =~ ^[0-9a-f]{40}$ ]]; then
    echo '发布记录的源码修订缺失或格式无效。' >&2
    return 1
  fi
  reference=$(compose_release "$directory" config --images app) || return 1
  if [[ -z "$reference" || "$reference" =~ [[:space:]] ]]; then
    echo '发布记录未解析出唯一的 Compose app 镜像。' >&2
    return 1
  fi
  printf '%s %s\n' "$revision" "$reference"
}

# 用途 在当前记录落后时，从实际 Compose 容器验证可用于回滚的发布记录。
# 参数 container、image、launch_reference 为当前容器、不可变镜像 ID 和启动引用，mode 为探测模式。
# 返回值 输出真实运行的修订、摘要和 Compose 发布目录，证据不一致时拒绝。
resolve_running_release() {
  local container=$1 image=$2 launch_reference=$3 mode=$4
  local config directory record revision expected pinned
  config=$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project.config_files"}}' "$container") ||
    return 1
  directory=$(release_directory "$config") || {
    echo '实际容器的 Compose 配置无法定位到可信发布目录。' >&2
    return 1
  }
  record=$(read_release_record "$directory") || return 1
  read -r revision expected <<< "$record"
  if ! pinned=$(pinned_running_reference "$expected" "$image" "$revision" "$launch_reference" true "$mode"); then
    echo 'Compose 发布引用无法证实为受信镜像库中的实际运行镜像。' >&2
    return 1
  fi
  printf '%s %s %s\n' "$revision" "$pinned" "$directory"
}

# 用途 核对当前 Compose 应用与发布记录，建立后续发布的回滚依据。
# 参数 recorded 为当前发布目录，recorded_revision 和 expected 为其中记录的修订及镜像。
# 参数 mode 控制是否允许返回受信历史容器的缓存缺失状态。
# 返回值 输出运行修订、引用、目录、容器和镜像 ID，无法确认时拒绝发布。
running_release_image() {
  local recorded=$1 recorded_revision=$2 expected=$3 mode=$4
  local container state running launch_reference image verified pinned
  container=$(compose_release "$recorded" ps --all --quiet app) || return 1
  if [[ -z "$container" ]]; then
    echo '当前发布的 Compose app 容器不存在。' >&2
    return 1
  fi
  if [[ "$container" == *$'\n'* ]]; then
    echo '当前发布匹配到多个 Compose app 容器。' >&2
    return 1
  fi
  state=$(docker inspect --format '{{.State.Running}} {{.Config.Image}} {{.Image}}' "$container") || return 1
  read -r running launch_reference image <<< "$state"
  if [[ "$running" != true ]]; then
    echo '当前发布的 Compose app 容器未运行。' >&2
    return 1
  fi
  if [[ ! "$image" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    echo '无法从实际 Compose app 容器读取有效的不可变镜像 ID。' >&2
    return 1
  fi
  if pinned=$(pinned_running_reference "$expected" "$image" "$recorded_revision" "$launch_reference"); then
    printf '%s %s %s %s %s\n' "$recorded_revision" "$pinned" "$recorded" "$container" "$image"
    return 0
  fi
  verified=$(resolve_running_release "$container" "$image" "$launch_reference" "$mode") || {
    echo '运行容器的镜像 ID 与发布记录不一致，且未找到可验证的运行发布目录。' >&2
    return 1
  }
  printf '%s %s %s\n' "$verified" "$container" "$image"
}

# 用途 同时读取发布指针和实际运行应用的可信状态。
# 参数 mode 默认为严格核验，recover 仅允许只读识别历史回滚缓存缺失。
# 返回值 输出记录修订及实际运行详情，首次发布返回 none，无法核对时失败。
current_runtime() {
  local mode=${1:-strict}
  local current="$deploy_dir/current" link directory record revision expected runtime unmanaged
  local running_revision pinned previous unused
  if [[ ! -e "$current" && ! -L "$current" ]]; then
    unmanaged=$(docker ps --all --quiet --filter "label=com.docker.compose.project=$project" \
      --filter label=com.docker.compose.service=app) || return 1
    if [[ -n "$unmanaged" ]]; then
      echo '找不到当前发布记录，但已有 Compose app 容器，拒绝按首次发布处理。' >&2
      return 1
    fi
    printf 'none none none\n'
    return 0
  fi
  if [[ ! -L "$current" ]]; then
    echo '当前发布入口不是有效的软链接。' >&2
    return 1
  fi
  link=$(realpath -e -- "$current") || return 1
  directory=$(release_directory "$link/compose.yaml") || {
    echo '当前发布目录缺少完整的发布记录，或其归属超出部署账号和系统管理员。' >&2
    return 1
  }
  record=$(read_release_record "$directory") || return 1
  read -r revision expected <<< "$record"
  runtime=$(running_release_image "$directory" "$revision" "$expected" "$mode") || return 1
  read -r running_revision pinned previous unused <<< "$runtime"
  if [[ "$pinned" != needs-cache ]]; then
    verify_rollback_image "$previous" "$pinned" || return 1
  fi
  printf '%s %s\n' "$revision" "$runtime"
}

# 用途 给流水线返回候选历史需要包含的记录版本与实际运行版本。
# 参数 path 为测试发布目录，mode 为严格或缓存恢复探测模式。
# 返回值 输出两个修订及镜像引用，待缓存时附运行镜像 ID，不写入测试环境。
probe_current_runtime() {
  local path=$1 mode=${2:-strict} runtime recorded running reference directory container image
  unset GRADE_TEST_APP_IMAGE GRADE_TEST_DB_PASSWORD
  if ! valid_deploy_directory "$path"; then
    echo '无法读取测试环境的专用发布目录。' >&2
    return 1
  fi
  runtime=$(current_runtime "$mode") || {
    echo '读取实际运行版本快照失败，本次部署尚未开始。' >&2
    return 1
  }
  read -r recorded running reference directory container image <<< "$runtime"
  if [[ "$reference" == needs-cache ]]; then
    printf '%s %s %s %s\n' "$recorded" "$running" "$reference" "$image"
  else
    printf '%s %s %s\n' "$recorded" "$running" "$reference"
  fi
}

# 用途 在发布锁内补齐已匹配运行镜像 ID 的受信 ACR 回滚缓存。
# 参数 expected 为流水线核验的只读快照，rollback_image 为匹配的 ACR 固定摘要。
# 返回值 输出补齐后通过严格核验的快照，容器变化、摘要或镜像 ID 不一致时失败。
cache_rollback_image() {
  local expected=$1 rollback_image=$2 before after cached_id
  local recorded running reference directory container image
  local after_recorded after_running after_reference after_directory after_container after_image
  valid_image_reference "$rollback_image" || return 1
  before=$(current_runtime recover) || return 1
  read -r recorded running reference directory container image <<< "$before"
  if [[ "$reference" != needs-cache || "$recorded $running $reference $image" != "$expected" ]]; then
    echo '补齐回滚缓存前运行版本已变化，发布已中止。' >&2
    return 1
  fi
  verify_rollback_image "$directory" "$rollback_image" || return 1
  docker pull "$rollback_image" >&2 || return 1
  cached_id=$(docker image inspect --format '{{.Id}}' "$rollback_image") || return 1
  if [[ "$cached_id" != "$image" ]]; then
    echo '补齐的回滚镜像与已核验的运行镜像 ID 不一致。' >&2
    return 1
  fi
  after=$(current_runtime) || return 1
  read -r after_recorded after_running after_reference after_directory after_container after_image <<< "$after"
  if [[ "$after_recorded $after_running $after_directory $after_container $after_image" != \
    "$recorded $running $directory $container $image" ]]; then
    echo '补齐回滚缓存后运行容器或发布记录已变化，发布已中止。' >&2
    return 1
  fi
  echo '已按实际运行镜像 ID 核验并补齐可信回滚缓存。' >&2
  printf '%s\n' "$after"
}

# 用途 核对本机回滚归档并确认 Docker 从该归档载入了原运行镜像。
# 参数 archive 为回滚归档目录，image 为实际运行镜像的不可变 ID。
# 返回值 归档校验和、载入证明和本机镜像 ID 均一致时成功。
load_local_rollback_image() {
  local archive=$1 image=$2 loaded
  if ! (cd -- "$archive" && sha256sum -c --status SHA256SUMS); then
    echo '本机回滚归档校验失败。' >&2
    return 1
  fi
  loaded=$(docker image load --input "$archive/image.tar") || return 1
  if ! grep -Fxq -- "Loaded image ID: $image" <<< "$loaded" ||
    [[ "$(docker image inspect --format '{{.Id}}' "$image")" != "$image" ]]; then
    echo '回滚归档未载入预期的运行镜像 ID。' >&2
    return 1
  fi
}

# 用途 按实际镜像 ID 保存本机回滚归档，保留可验证的副本。
# 参数 image 为实际运行镜像的不可变 ID，revision 为已核验的运行修订。
# 返回值 归档写入、校验与重新载入成功后输出目录，任一失败时返回非零。
save_local_rollback_image() {
  local image=$1 revision=$2 archive
  archive=$(mktemp -d "$deploy_dir/backups/rollback-${revision:0:12}.XXXXXXXX") || return 1
  if ! docker image save --output "$archive/image.tar.partial" "$image" ||
    [[ ! -s "$archive/image.tar.partial" ]]; then
    rm -f -- "$archive/image.tar.partial"
    echo '无法保存运行镜像的本机回滚归档。' >&2
    return 1
  fi
  mv -- "$archive/image.tar.partial" "$archive/image.tar" || return 1
  (cd -- "$archive" && sha256sum image.tar > SHA256SUMS) || return 1
  load_local_rollback_image "$archive" "$image" || return 1
  printf '已保存并重新载入实际运行镜像的本机回滚归档：%s\n' "$archive/image.tar" >&2
  printf '%s\n' "$archive"
}

# 用途 创建按本机镜像 ID 启动的历史发布副本，供失败回滚及后续探测使用。
# 参数 previous 为可信历史发布目录，image 为已归档的实际运行镜像 ID。
# 返回值 输出通过 Compose 镜像核验的副本目录，复制或核验失败时返回非零。
prepare_local_rollback_release() {
  local previous=$1 image=$2 release
  release=$(mktemp -d "$deploy_dir/releases/local-rollback.XXXXXXXX") || return 1
  cp -- "$previous/compose.yaml" "$previous/image.env" "$previous/platform.revision" "$release/" ||
    return 1
  # 追加镜像 ID，保留历史发布中的其余环境配置和原发布记录。
  printf '\nGRADE_TEST_APP_IMAGE=%s\n' "$image" >> "$release/image.env" || return 1
  if [[ "$(compose_release "$release" config --images app)" != "$image" ]]; then
    echo '历史 Compose 配置无法按已归档的本机镜像 ID 启动。' >&2
    return 1
  fi
  printf '%s\n' "$release"
}

# 用途 在恢复发布切换指针前严格核对候选容器的实际镜像。
# 参数 release、revision、image 分别为候选发布目录、Git 修订及 ACR 摘要。
# 返回值 容器实际镜像属于该候选发布且通过常规镜像核验时成功。
verify_recovery_candidate() {
  local release=$1 revision=$2 image=$3 runtime
  if ! runtime=$(running_release_image "$release" "$revision" "$image" strict) ||
    [[ "$runtime" != "$revision $image $release "* ]]; then
    echo '候选容器的实际镜像未通过严格核验，已中止发布指针切换。' >&2
    return 1
  fi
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

# 用途 从已核验的应用容器读取单个报告审核路径。
# 参数 container 为实际运行容器，key 为部署脚本指定的配置或工件路径变量。
# 返回值 输出路径，未设置时输出空值，Docker 查询失败时返回非零。
read_report_review_path() {
  local container=$1 key=$2 start=$((${#2} + 1))
  local format='{{range .Config.Env}}{{if eq (index (split . "=") 0) "%s"}}{{println (slice . %d)}}{{end}}{{end}}'
  docker inspect --format "$(printf "$format" "$key" "$start")" "$container"
}

# 用途 保留旧应用用于读取报告配置的原有附加组。
# 参数 container 为已核验的运行容器，config 为报告配置文件路径。
# 返回值 输出旧容器已有且与配置文件相符的非零 GID，未使用时输出空值。
report_review_config_group() {
  local container=$1 config=$2 groups group
  groups=$(docker inspect --format '{{range .HostConfig.GroupAdd}}{{println .}}{{end}}' "$container") ||
    return 1
  [[ -n "$groups" ]] || return 0
  group=$(docker exec "$container" stat -c %g -- "$config") || return 1
  if [[ "$group" =~ ^[1-9][0-9]*$ ]] && grep -Fxq -- "$group" <<< "$groups"; then
    printf '%s\n' "$group"
  fi
}

# 用途 从已留存回滚快照的旧镜像提取报告 CLI、模板及 Python 3.12 运行依赖。
# 参数 image 为经核对和归档的原应用镜像 ID。
# 返回值 输出只读依赖的绑定清单，镜像或依赖无法读取时失败。
stage_bundled_report_review() (
  local image=$1 bundle temporary alias
  [[ "$image" =~ ^sha256:[0-9a-f]{64}$ ]] || return 1
  bundle=$(mktemp -d "$deploy_dir/backups/report-runtime-${image:7:12}.XXXXXXXX") || return 1
  temporary=$(docker create --network none --pull never --read-only "$image") || {
    rmdir -- "$bundle"
    return 1
  }
  trap 'result=$?
    docker rm --volumes "$temporary" >/dev/null || result=1
    if ((result != 0)); then rm -rf -- "$bundle"; fi
    exit "$result"' EXIT

  # 仅保留报告工具链，应用程序及前端继续来自本次候选镜像。
  docker cp "$temporary:/opt/report-review" "$bundle/report-review" || return 1
  docker cp "$temporary:/opt/report-python" "$bundle/report-python" || return 1
  docker cp "$temporary:/usr/local/bin/python3.12" "$bundle/python3.12" || return 1
  docker cp "$temporary:/usr/local/lib/libpython3.12.so.1.0" "$bundle/libpython3.12.so.1.0" ||
    return 1
  docker cp "$temporary:/usr/local/lib/python3.12" "$bundle/python-stdlib" || return 1

  printf 'bind %s/report-review /opt/report-review false\n' "$bundle"
  printf 'bind %s/report-python /opt/report-python false\n' "$bundle"
  printf 'bind %s/libpython3.12.so.1.0 /usr/local/lib/libpython3.12.so.1.0 false\n' "$bundle"
  printf 'bind %s/python-stdlib /usr/local/lib/python3.12 false\n' "$bundle"
  for alias in python python3 python3.12; do
    printf 'bind %s/python3.12 /usr/local/bin/%s false\n' "$bundle" "$alias"
  done
  echo '已从原镜像留存报告审核 CLI、模板及 Python 运行依赖。' >&2
)

# 用途 校验可直接写入 Compose 的原容器绝对路径。
# 参数 path 为已存在的报告审核路径或 Docker 挂载路径。
# 返回值 路径格式有效且没有相对路径片段时成功。
valid_report_review_path() {
  local path=$1
  [[ "$path" =~ ^/[a-zA-Z0-9._/-]+$ &&
    "/${path#/}/" != *'//'* && "/${path#/}/" != *'/../'* && "/${path#/}/" != *'/./'* ]]
}

# 用途 确认用于报告审核的宿主机绑定由现有安装目录提供。
# 参数 source 为旧容器正在使用的宿主机绑定路径。
# 返回值 输出核验过的真实路径，文件、目录或归属无效时失败。
resolve_report_review_source() {
  local source=$1 resolved
  valid_report_review_path "$source" || return 1
  resolved=$(realpath -e -- "$source") || return 1
  valid_report_review_path "$resolved" || return 1
  [[ "$resolved" != "$deploy_dir" && "$resolved" != "$deploy_dir/.env" ]] || return 1
  case "$resolved" in
    "$deploy_dir"/*|/opt/*|/srv/*|/etc/grade-business|/etc/grade-business/*|\
    /data/*|/var/lib/grade-business/*) [[ -f "$resolved" || -d "$resolved" ]] || return 1 ;;
    *) return 1 ;;
  esac
  printf '%s\n' "$resolved"
}

# 用途 限定可复用的容器内挂载范围，保留新版程序、前端及附件数据。
# 参数 target、source 为容器内挂载点及其来源，work 为审核工件路径。
# 返回值 运行依赖目录或明确覆盖工件路径的附件子挂载返回成功。
valid_report_review_mount_target() {
  local target=$1 work=$2 source=$3
  case "$target" in
    /usr/local/bin/python|/usr/local/bin/python3|/usr/local/bin/python3.12|\
    /usr/local/lib/python3.12|/usr/local/lib/libpython3.12.so.1.0)
      [[ "$source" == "$deploy_dir/backups/report-runtime-"* ]]
      ;;
    /var/lib/grade-business/attachments/*)
      [[ "$work" == "$target" || "$work" == "$target/"* || "$target" == "$work/"* ]] ;;
    /var/lib/grade-business/attachments) return 1 ;;
    /opt/*|/srv/*|/etc/grade-business|/etc/grade-business/*|/run/secrets|/run/secrets/*|\
    /run/report-review|/run/report-review/*|\
    /app/config|/app/config/*|/app/report-review|/app/report-review/*|/var/lib/grade-business/*|\
    /data/*|/report-review|/report-review/*|/review-runtime|/review-runtime/*) return 0 ;;
    *) return 1 ;;
  esac
}

# 用途 将现有报告审核目录的绑定及 Docker 卷接入候选。
# 参数 mounts 为旧容器挂载清单，config、work 为原报告审核配置和工件的内部路径。
# 返回值 输出 Compose 挂载及已有卷，配置或可写工件目录无法复用时失败。
write_report_review_mounts() {
  local mounts=$1 config=$2 work=$3 type source target writable extra volume
  local attachments=/var/lib/grade-business/attachments
  local config_target='' work_target='' config_mounted=false work_mounted=false
  local read_only external=''
  while read -r type source target writable extra; do
    [[ -z "$extra" && "$writable" =~ ^(true|false)$ ]] && valid_report_review_path "$target" ||
      continue
    # 子挂载会遮盖父挂载，用覆盖实际路径的最具体挂载判断。
    if [[ "$config" == "$target" || "$config" == "$target/"* ]] && ((${#target} > ${#config_target})); then
      config_target=$target config_mounted=false
    fi
    if [[ "$work" == "$target" || "$work" == "$target/"* ]] && ((${#target} > ${#work_target})); then
      work_target=$target work_mounted=false
    fi
    if [[ "$target" == "$attachments" ]]; then
      [[ "$type" == volume && "$source" == "${project}_attachments" ]] || continue
      [[ "$target" != "$config_target" ]] || config_mounted=true
      [[ "$target" != "$work_target" ]] || work_mounted=$writable
      continue
    fi
    if [[ "$type" == bind ]]; then
      source=$(resolve_report_review_source "$source") || continue
    fi
    valid_report_review_mount_target "$target" "$work" "$source" || continue
    read_only=true
    if [[ "$work" == "$target" || "$work" == "$target/"* || "$target" == "$work/"* ]]; then
      [[ "$writable" != true ]] || read_only=false
    fi
    case "$type" in
      bind)
        printf '      - type: bind\n        source: "%s"\n' "$source"
        printf '        bind:\n          create_host_path: false\n'
        ;;
      volume)
        [[ "$source" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.-]*$ ]] || continue
        printf '      - type: volume\n        source: "report_review_%s"\n' "$source"
        external+="$source"$'\n'
        ;;
      *) continue ;;
    esac
    printf '        target: "%s"\n        read_only: %s\n' "$target" "$read_only"
    [[ "$target" != "$config_target" ]] || config_mounted=true
    [[ "$target" != "$work_target" ]] || work_mounted=$writable
  done <<< "$mounts"
  if [[ "$config_mounted" != true || "$work_mounted" != true ]]; then
    echo '报告审核配置缺少可复用的挂载，或工件目录缺少可写的现有存储。' >&2
    return 1
  fi
  if [[ -n "$external" ]]; then
    printf 'volumes:\n'
    while IFS= read -r volume; do
      [[ -n "$volume" ]] || continue
      printf '  report_review_%s:\n    external: true\n    name: "%s"\n' "$volume" "$volume"
    done < <(printf '%s' "$external" | sort -u)
  fi
}

# 用途 在新版 Compose 中接入现有报告审核运行器并验证可用性。
# 参数 release 为候选发布目录，container 为原应用容器，config 为报告审核配置路径。
# 参数 bundled_image 为恢复发布时经核对和归档的原镜像 ID，常规发布传空。
# 返回值 保留配置和工件路径且新版运行器依赖检查通过时成功。
prepare_report_review() {
  local release=$1 container=$2 config=$3 bundled_image=$4 work old_attachments mounts group bundled=''
  local overlay="$release/report-review.compose.yaml"
  work=$(read_report_review_path "$container" GRADE_BUSINESS_AI_REVIEW_DIR) || return 1
  if [[ -z "$work" ]]; then
    old_attachments=$(read_report_review_path "$container" GRADE_BUSINESS_ATTACHMENT_DIR) || return 1
    old_attachments=${old_attachments:-/var/lib/grade-business/attachments}
    work="${old_attachments%/}/.ai-review"
  fi
  if ! valid_report_review_path "$config" || ! valid_report_review_path "$work"; then
    echo '报告审核运行路径格式无效。' >&2
    return 1
  fi
  if [[ -f "$deploy_dir/v2-runtime/config/runner.json" && -d "$deploy_dir/v2-runtime/current/bin" ]]; then
    local v2_root v2_cfg v2_group
    v2_root=$(realpath -e -- "$deploy_dir/v2-runtime") || return 1
    v2_cfg=$(realpath -e -- "$deploy_dir/v2-runtime/config") || return 1
    v2_group=$(stat -c '%g' -- "$v2_cfg/runner.json" 2>/dev/null || stat -f '%g' -- "$v2_cfg/runner.json" 2>/dev/null || true)
    {
      printf 'services:\n  app:\n    environment:\n'
      printf '      GRADE_BUSINESS_AI_REVIEW_CONFIG: "/run/report-review/runner.json"\n'
      printf '      GRADE_BUSINESS_AI_REVIEW_DIR: "%s"\n' "$work"
      if [[ "$v2_group" =~ ^[0-9]+$ && "$v2_group" != 0 ]]; then
        printf '    group_add: ["%s"]\n' "$v2_group"
      fi
      printf '    volumes:\n'
      printf '      - type: bind\n        source: "%s"\n        bind:\n          create_host_path: false\n        target: "/opt/dbreport-v2"\n        read_only: true\n' "$v2_root"
      printf '      - type: bind\n        source: "%s"\n        bind:\n          create_host_path: false\n        target: "/run/report-review"\n        read_only: true\n' "$v2_cfg"
    } > "$overlay" || return 1
  else
    local mount_format='{{range .Mounts}}{{if eq .Type "volume"}}{{println .Type .Name .Destination .RW}}'
    mount_format+='{{else}}{{println .Type .Source .Destination .RW}}{{end}}{{end}}'
    mounts=$(docker inspect --format "$mount_format" "$container") || return 1
    group=$(report_review_config_group "$container" "$config") || return 1
    if [[ -n "$bundled_image" && "$config" == /run/report-review/runner.json ]] &&
      ! awk '$3 == "/opt/report-review" || $3 == "/opt/report-python" { mounted=1 } END { exit !mounted }' <<< "$mounts"; then
      bundled=$(stage_bundled_report_review "$bundled_image") || return 1
      mounts+=$'\n'"$bundled"
    fi
    {
      printf 'services:\n  app:\n    environment:\n'
      printf '      GRADE_BUSINESS_AI_REVIEW_CONFIG: "%s"\n' "$config"
      printf '      GRADE_BUSINESS_AI_REVIEW_DIR: "%s"\n' "$work"
      if [[ -n "$group" ]]; then
        printf '    group_add: ["%s"]\n' "$group"
      fi
      printf '    volumes:\n'
      write_report_review_mounts "$mounts" "$config" "$work"
    } > "$overlay" || return 1
  fi

  # 合并时保留凭据变量，发布记录里只保存 Compose 引用和挂载元数据。
  compose_release "$release" -f "$overlay" config --no-interpolate --no-env-resolution \
    > "$release/compose.merged.yaml" || return 1
  mv -- "$release/compose.merged.yaml" "$release/compose.yaml" || return 1
  rm -f -- "$overlay" || return 1
  compose_release "$release" run --rm -T --no-deps --pull never app report-review-config </dev/null ||
    return 1
  if [[ -n "$bundled" ]]; then
    compose_release "$release" run --rm -T --no-deps --pull never \
      --entrypoint /opt/report-python/bin/python app --version </dev/null || return 1
  fi
  if ! compose_release "$release" run --rm -T --no-deps --pull never --entrypoint sh app -ec '
    root=${GRADE_BUSINESS_AI_REVIEW_DIR:?}
    for requested in "$root" "$root/uploads"; do
      [ ! -L "$requested" ] || exit 1
      if [ -e "$requested" ]; then
        case "$(stat -c "%a" -- "$requested")" in
          *00) ;;
          *) exit 1 ;;
        esac
      fi
      folder=$requested
      while [ ! -e "$folder" ]; do
        [ ! -L "$folder" ] || exit 1
        folder=${folder%/*}
        [ -n "$folder" ] || exit 1
      done
      [ -d "$folder" ] && [ -w "$folder" ] && [ -x "$folder" ] || exit 1
    done
  ' </dev/null; then
    echo '候选应用无法写入现有报告审核工件目录。' >&2
    return 1
  fi
  echo '候选应用已复用现有报告审核运行器，并通过配置检查。'
}

# 用途 应用发布失败时重新启动上一版，首发失败时停止候选应用。
# 参数 candidate、previous 为候选与旧版发布目录，previous_image 为已核验镜像。
# 参数 archive 为选填的本机回滚归档目录。
# 返回值 完成应用回退或停止时成功，处理失败时返回错误。
restore_application() {
  local candidate=$1 previous=$2 previous_image=$3 archive=$4
  if [[ -z "$previous" ]]; then
    compose_release "$candidate" stop app
    return
  fi
  if [[ -n "$archive" ]]; then
    load_local_rollback_image "$archive" "$previous_image" || return 1
  fi
  verify_rollback_image "$previous" "$previous_image" &&
    GRADE_TEST_APP_IMAGE="$previous_image" compose_release "$previous" up --detach --no-deps --pull never app &&
    GRADE_TEST_APP_IMAGE="$previous_image" wait_for_application "$previous" "$previous_image"
}

# 用途 备份并演练升级后迁移数据库，通过内外探针后切换当前发布记录。
# 参数 依次为部署目录、ACR 摘要、Compose 配置、候选提交和已核验的线上快照。
# 参数 可选第六项为匹配的回滚 ACR 摘要，或手动批准本机快照的运行修订。
# 返回值 发布实际健康时成功，失败时返回非零。
deploy_test() {
  if [[ $# != 5 && $# != 6 ]] || ! valid_deploy_directory "$1"; then
    echo '需要管理员预先创建由部署账号拥有的独立 /opt 目录。' >&2
    return 1
  fi

  local image=$2 payload=$3 revision=$4 expected_runtime=$5 rollback_image=${6:-}
  local candidate previous previous_image database_release snapshot
  local recorded_revision running_revision running_reference current_app report_review bundled_image=''
  local runtime_mode=strict approved_revision rollback_archive='' rollback_release=''
  local digest=${image#"$image_repository@sha256:"}
  valid_image_reference "$image" &&
    [[ ${#payload} -le 16384 && "$revision" =~ ^[0-9a-f]{40}$ ]] || return 1
  unset GRADE_TEST_APP_IMAGE GRADE_TEST_DB_PASSWORD
  [[ ! -L "$deploy_dir/.deploy.lock" ]] || return 1
  exec 9>>"$deploy_dir/.deploy.lock"
  flock -w 60 9
  [[ ! -L "$deploy_dir/releases" && ! -L "$deploy_dir/backups" ]] || return 1
  case "$rollback_image" in
    local-snapshot:*)
      approved_revision=${rollback_image#local-snapshot:}
      [[ "$approved_revision" =~ ^[0-9a-f]{40}$ ]] || return 1
      runtime_mode=recover
      snapshot=$(current_runtime "$runtime_mode") || return 1
      ;;
    '')
      snapshot=$(current_runtime) || {
        echo '无法确认实际运行的上一版应用镜像，发布已中止。' >&2
        return 1
      }
      ;;
    *) snapshot=$(cache_rollback_image "$expected_runtime" "$rollback_image") || return 1 ;;
  esac
  read -r recorded_revision running_revision running_reference previous current_app previous_image <<< "$snapshot"
  if [[ -z "$rollback_image" && "$recorded_revision $running_revision $running_reference" != "$expected_runtime" ]]; then
    echo '线上修订已变化，发布必须重新核对提交历史。' >&2
    return 1
  fi
  mkdir -p -- "$deploy_dir/releases" "$deploy_dir/backups"
  if [[ "$runtime_mode" == recover ]]; then
    if [[ "$running_reference" != needs-cache || "$running_revision" != "$approved_revision" ||
      "$recorded_revision $running_revision $running_reference $previous_image" != "$expected_runtime" ]]; then
      echo '本机回滚快照与已授权的运行修订不一致，发布已中止。' >&2
      return 1
    fi
    rollback_archive=$(save_local_rollback_image "$previous_image" "$running_revision") || return 1
    rollback_release=$(prepare_local_rollback_release "$previous" "$previous_image") || return 1
    running_reference=$previous_image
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
    if [[ "$recorded_revision" != "$running_revision" ]]; then
      printf '已核验实际运行版本 %s，将使用其发布目录备份和演练回滚。\n' "$running_revision"
    fi
    report_review=$(read_report_review_path "$current_app" GRADE_BUSINESS_AI_REVIEW_CONFIG) || return 1
    if [[ "$runtime_mode" == recover ]]; then
      bundled_image=$previous_image
    fi
    if [[ -n "$report_review" ]] &&
      ! prepare_report_review "$candidate" "$current_app" "$report_review" "$bundled_image"; then
      echo '候选镜像或 Compose 缺少可用的报告审核运行配置，已保留线上版本。' >&2
      return 1
    fi
    database_release=$previous
  else
    compose_release "$candidate" up --detach --wait --wait-timeout 90 postgres
  fi
  backup_database "$database_release" "$image" "$previous_image"
  if [[ "$(current_runtime "$runtime_mode")" != "$snapshot" ]]; then
    echo '备份后实际运行版本或当前容器已变化，发布已中止。' >&2
    return 1
  fi
  if ! apply_live_migration "$image"; then
    echo '测试环境数据库迁移失败，应用切换已中止。' >&2
    return 1
  fi

  if compose_release "$candidate" up --detach --no-deps --pull never app &&
    verify_deepseek_key "$candidate" &&
    wait_for_application "$candidate" "$image" &&
    run_release_smoke "$image" host false smoke &&
    { [[ "$runtime_mode" == strict ]] || verify_recovery_candidate "$candidate" "$revision" "$image"; } &&
    ln -s -- "$candidate" "$candidate/.current" &&
    mv -Tf -- "$candidate/.current" "$deploy_dir/current"; then
    echo '公网认证冒烟已通过。'
    printf '测试环境发布成功：%s\n' "$image"
    return 0
  fi

  echo '候选应用切换未通过，尝试恢复应用，保留数据库与备份。' >&2
  if ! restore_application "$candidate" "${rollback_release:-$previous}" "$running_reference" "$rollback_archive"; then
    echo '应用恢复失败，需人工核查应用和数据库状态。' >&2
  fi
  return 1
}

if [[ ( $# == 2 || ( $# == 3 && "$3" == recover ) ) && "$1" == probe-current ]]; then
  probe_current_runtime "$2" "${3:-strict}"
else
  deploy_test "$@"
fi
