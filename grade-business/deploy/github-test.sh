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
  local image=$1 network=$2 metadata_only=$3 command=$4
  export GRADE_SMOKE_BASE_URL=${5:-${GRADE_SMOKE_BASE_URL:-}}
  run_release_tool --network "$network" \
    -e GRADE_SMOKE_BASE_URL -e GRADE_SMOKE_USERNAME -e GRADE_SMOKE_PASSWORD \
    -e GRADE_SMOKE_AREA_CODE -e GRADE_SMOKE_REPORT_ID -e GRADE_SMOKE_ATTACHMENT_ID \
    -e GRADE_SMOKE_METADATA_ONLY="$metadata_only" \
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

# 用途 在临时数据库恢复结构与数据，并确认已有环境的迁移历史也已恢复。
# 参数 依次为数据库容器、备份目录、就绪期限和可选的上一版镜像 ID。
# 返回值 PostgreSQL 启动、归档恢复和适用的迁移历史校验通过时成功。
restore_database_archive() {
  local database=$1 backup=$2 deadline=$3 previous_image=$4
  docker start "$database" > /dev/null || return 1
  until docker exec "$database" pg_isready -q -h 127.0.0.1 -U grade_business -d grade_business; do
    ((SECONDS < deadline)) || return 1
    sleep 1
  done
  # 临时库只有演练账号，跳过正式环境角色授权。归档保留完整授权。
  docker exec -i "$database" pg_restore --username=grade_business --dbname=grade_business \
    --no-owner --no-privileges --exit-on-error < "$backup/database.dump" > "$backup/restore.log" 2>&1 || return 1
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
  if ! run_release_tool --network host -e GRADE_BUSINESS_DSN "$image" migrate; then
    echo '测试环境数据库迁移失败，应用切换已中止。' >&2
    return 1
  fi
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

# 用途 核对候选应用已收到流水线注入的 DeepSeek 密钥及已配置的视觉型号。
# 参数 release 为候选发布目录。
# 返回值 候选容器已收到密钥时成功，且仅记录核验结果。
verify_deepseek_key() {
  local release=$1
  [[ -n "${DEEPSEEK_API_KEY:-}" ]] || return 0
  compose_release "$release" exec -T app sh -c 'test -n "${DEEPSEEK_API_KEY:-}"' || return 1
  if [[ -n "${DEEPSEEK_VISION_MODEL:-}" ]]; then
    compose_release "$release" exec -T app sh -c 'test "${DEEPSEEK_VISION_MODEL:-}" = "$1"' \
      _ "$DEEPSEEK_VISION_MODEL" || return 1
    echo '已核对候选应用收到备案视觉模型配置。'
  fi
  echo '已核对候选应用收到 DeepSeek 运行密钥。'
}

# 用途 在已部署的对应 test 应用容器中只运行一次合成拓扑视觉验收。
# 参数 path、expected 为测试发布目录及授权验收的 GitHub 提交。
# 返回值 运行版本一致且图文回执通过时成功，失败时不触发发布或重试。
probe_filing_topology_vision() {
  local path=$1 expected=$2 runtime recorded running reference release container image
  [[ "$expected" =~ ^[0-9a-f]{40}$ ]] && valid_deploy_directory "$path" || return 1
  unset GRADE_TEST_APP_IMAGE GRADE_TEST_DB_PASSWORD
  runtime=$(current_runtime strict) || return 1
  read -r recorded running reference release container image <<< "$runtime"
  if [[ "$recorded" != "$expected" || "$running" != "$expected" || -z "$container" ]]; then
    echo '测试服运行版本与验收请求不一致，未发起视觉调用。' >&2
    return 1
  fi
  docker exec "$container" /usr/local/bin/grade-business filing-topology-vision-smoke
}

# 用途 将部署管理员安装的通用 Compose 覆盖项写入本次发布快照。
# 参数 release 为候选发布目录，image 为流水线核验过的候选镜像摘要。
# 返回值 没有覆盖项或合并后沿用候选镜像时成功。
apply_host_compose_override() {
  local release=$1 image=$2 override="$deploy_dir/compose.override.yaml" effective
  if [[ ! -f "$override" ]]; then
    return 0
  fi
  compose_release "$release" -f "$override" config --no-interpolate --no-env-resolution \
    > "$release/compose.merged.yaml" || return 1
  mv -- "$release/compose.merged.yaml" "$release/compose.yaml" || return 1
  effective=$(compose_release "$release" config --images app) || return 1
  if [[ "$effective" != "$image" ]]; then
    echo '主机 Compose 覆盖配置改变了候选应用镜像，发布已中止。' >&2
    return 1
  fi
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

# 用途 等待已受理的审核任务结束并锁住审核提交入口。
# 参数 wait_seconds 为最长等待时间，标准输入和标准输出分别连接同一个 psql 会话的响应与请求。
# 返回值 持有准入锁且队列为空时成功，查询异常或超时时失败。
wait_for_review_drain() {
  local wait_seconds=$1 deadline=$((SECONDS + $1)) next_notice=$SECONDS
  local count locked=f unlocked
  local query="SELECT count(*) FROM report_ai_review_runs WHERE status IN ('QUEUED','PARSING','REVIEWING','VALIDATING');"
  while ((SECONDS < deadline)); do
    printf '%s\n' "$query" || return 1
    IFS= read -r -t 10 count && [[ "$count" =~ ^[0-9]+$ ]] || return 1
    if [[ "$count" == 0 ]]; then
      if [[ "$locked" == t ]]; then
        echo '审核队列已清空，持有准入锁，开始切换应用。' >&2
        return 0
      fi
      # 与审核任务创建事务使用同一把锁。拿到锁后用下一条查询取得新快照。
      printf '%s\n' 'SELECT pg_try_advisory_lock(271123889);' || return 1
      IFS= read -r -t 10 locked && [[ "$locked" == t || "$locked" == f ]] || return 1
      if [[ "$locked" == t ]]; then
        continue
      fi
    elif [[ "$locked" == t ]]; then
      printf '%s\n' 'SELECT pg_advisory_unlock(271123889);' || return 1
      IFS= read -r -t 10 unlocked && [[ "$unlocked" == t ]] || return 1
      locked=f
    fi
    if ((SECONDS >= next_notice)); then
      printf '等待审核队列清空，当前有 %s 个未结束任务。\n' "$count" >&2
      next_notice=$((SECONDS + 60))
    fi
    sleep 5
  done
  printf '等待审核队列清空超过 %s 秒，取消本次发布。\n' "$wait_seconds" >&2
  return 1
}

# 用途 确认持有审核准入锁的数据库会话仍然可用。
# 参数 标准输入和标准输出连接原 psql 会话。
# 返回值 会话能响应时成功，会话中断或超时时失败。
check_review_gate() {
  local response
  printf 'SELECT 1;\n' &&
    IFS= read -r -t 10 response && [[ "$response" == 1 ]]
}

# 用途 备份并演练升级后迁移数据库，通过内外探针后切换当前发布记录。
# 参数 依次为部署目录、ACR 摘要、Compose 配置、候选提交和已核验的线上快照。
# 参数 可选第六项为匹配的回滚 ACR 摘要，或手动批准本机快照的运行修订。
# 返回值 发布实际健康时成功，失败时返回非零。
deploy_test() (
  if [[ $# != 5 && $# != 6 ]] || ! valid_deploy_directory "$1"; then
    echo '需要管理员预先创建由部署账号拥有的独立 /opt 目录。' >&2
    return 1
  fi

  local image=$2 payload=$3 revision=$4 expected_runtime=$5 rollback_image=${6:-}
  local candidate previous previous_image database_release snapshot
  local recorded_revision running_revision running_reference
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
  read -r recorded_revision running_revision running_reference previous _ previous_image <<< "$snapshot"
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
  apply_host_compose_override "$candidate" "$image" || return 1
  compose_release "$candidate" config --quiet
  database_release=$candidate
  if [[ -n "$previous" ]]; then
    if [[ "$recorded_revision" != "$running_revision" ]]; then
      printf '已核验实际运行版本 %s，将使用其发布目录备份和演练回滚。\n' "$running_revision"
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
  if [[ -z "$previous" ]]; then
    # 初次部署先建表，此时没有正在提供审核服务的旧应用。
    apply_live_migration "$image" || return 1
  fi

  local independent_review=false previous_container
  if [[ -n "$previous" ]]; then
    previous_container=$(compose_release "$previous" ps -q app) || return 1
    [[ -n "$previous_container" ]] || return 1
    independent_review=$(docker inspect -f '{{range .Config.Env}}{{if eq . "GRADE_BUSINESS_REPORT_REVIEW_EXTERNAL=true"}}true{{end}}{{end}}' "$previous_container") || return 1
  fi
  if [[ "$independent_review" == true ]]; then
    # 已完成拆分后，平台发布与平台回退均不得重新启动内置审核器。
    local next_review_mode
    next_review_mode=$(compose_release "$candidate" config --format json |
      python3 -c 'import json, sys; print(json.load(sys.stdin)["services"]["app"]["environment"].get("GRADE_BUSINESS_REPORT_REVIEW_EXTERNAL", ""))') || return 1
    if [[ "$next_review_mode" != true ]]; then
      echo '候选平台配置会恢复内置审核服务，拒绝切换。' >&2
      return 1
    fi
    echo '报告审核已独立部署，本次仅切换平台。'
  else
    local database gate_dir gate_pid
    database=$(compose_release "$database_release" ps -q postgres) || return 1
    [[ -n "$database" ]] || return 1
    gate_dir=$(mktemp -d "$candidate/.review-gate.XXXXXXXX") || return 1
    gate_pid=''
    trap 'exec 7>&- 8<&-; [[ -z "$gate_pid" ]] || wait "$gate_pid" 2>/dev/null || true
      rm -f -- "$gate_dir/query" "$gate_dir/result"; rmdir -- "$gate_dir"' EXIT
    trap 'exit 1' HUP INT TERM
    mkfifo "$gate_dir/query" "$gate_dir/result" || return 1
    # 父进程先打开管道两端，避免 psql 启动失败时阻塞于打开管道。
    exec 7<>"$gate_dir/query" 8<>"$gate_dir/result"
    docker exec -i -e PGOPTIONS='-c statement_timeout=5000' "$database" \
      psql -XqAtw -v ON_ERROR_STOP=1 -U grade_business -d grade_business \
      <"$gate_dir/query" >"$gate_dir/result" 7>&- 8<&- 9>&- &
    gate_pid=$!
    if ! wait_for_review_drain 18000 <&8 >&7; then
      echo '未能确认审核队列清空，应用切换已中止。' >&2
      return 1
    fi
  fi
  if [[ "$(current_runtime "$runtime_mode")" != "$snapshot" ]] ||
    { [[ "$independent_review" != true ]] && ! check_review_gate <&8 >&7; }; then
    echo '等待期间实际运行版本或审核准入会话已变化，应用切换已中止。' >&2
    return 1
  fi
  if [[ -n "$previous" ]]; then
    apply_live_migration "$image" || return 1
    if [[ "$independent_review" != true ]] && ! check_review_gate <&8 >&7; then
      echo '数据库迁移后审核准入会话已断开，应用切换已中止。' >&2
      return 1
    fi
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
  if [[ "$independent_review" != true ]] && ! check_review_gate <&8 >&7; then
    echo '审核准入会话已断开，已暂停自动回退，需核查审核队列。' >&2
    return 1
  fi
  if ! restore_application "$candidate" "${rollback_release:-$previous}" "$running_reference" "$rollback_archive"; then
    echo '应用恢复失败，需人工核查应用和数据库状态。' >&2
  fi
  return 1
)

if [[ ( $# == 2 || ( $# == 3 && "$3" == recover ) ) && "$1" == probe-current ]]; then
  probe_current_runtime "$2" "${3:-strict}"
elif [[ $# == 3 && "$1" == probe-filing-topology-vision ]]; then
  probe_filing_topology_vision "$2" "$3"
else
  deploy_test "$@"
fi
