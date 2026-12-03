#!/usr/bin/env python3
"""从受信 ACR 仓库只读恢复已运行镜像的固定回滚引用。"""

import base64
from concurrent.futures import ThreadPoolExecutor, as_completed
import hashlib
from http.client import HTTPException
import json
import os
import re
import sys
from time import monotonic
from urllib.error import HTTPError, URLError
from urllib.parse import parse_qs, urlencode, urljoin, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener, parse_http_list


DIGEST = re.compile(r"sha256:[0-9a-f]{64}")
TAG = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}")
CI_TAG = re.compile(r"[0-9a-f]{40}-[1-9][0-9]*-[1-9][0-9]*")
ACR_HOST = re.compile(r"([a-z0-9][a-z0-9-]*-registry)\.(cn-[a-z0-9-]+)\.cr\.aliyuncs\.com")
REPO_PATH = re.compile(r"[a-z0-9][a-z0-9_.-]{0,127}/[a-z0-9][a-z0-9_.-]{0,127}")
INDEX_TYPES = {
    "application/vnd.oci.image.index.v1+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
}
MANIFEST_TYPES = {
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.docker.distribution.manifest.v2+json",
}
CONFIG_TYPES = {
    "application/vnd.oci.image.config.v1+json",
    "application/vnd.docker.container.image.v1+json",
}
PAGE_SIZE = 100
MAX_PAGES = 12
MAX_CANDIDATES = 200
MAX_METADATA = 4 * 1024 * 1024
MAX_AUTH = 64 * 1024
REQUEST_TIMEOUT = 5
TOTAL_TIMEOUT = 100
WORKERS = 8


class CatalogError(Exception):
    """目录查询可安全报告的失败。"""


class RejectRedirects(HTTPRedirectHandler):
    # 用途 拒绝转发携带仓库凭据的请求。
    # 参数 req、fp、code、msg、headers、newurl 为标准库提供的重定向信息。
    # 返回值 无，标准库随后将这次请求作为 HTTP 错误处理。
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


# 用途 校验公网 ACR 和对应 VPC 地址，得到公开入口、仓库名和认证区域。
# 参数 public_repository、pull_repository 为平台已核实的两种仓库引用。
# 返回值 公网 HTTPS 根地址、仓库名称和区域；输入越界时抛错。
def registry_location(public_repository, pull_repository):
    host, sep, repo = public_repository.partition("/")
    match = ACR_HOST.fullmatch(host)
    if not (match and sep and REPO_PATH.fullmatch(repo)):
        raise CatalogError("镜像目录查询的仓库地址无效。")
    instance, region = match.groups()
    if pull_repository != f"{instance}-vpc.{region}.cr.aliyuncs.com/{repo}":
        raise CatalogError("公网和 VPC 镜像仓库不一致。")
    return f"https://{host}", repo, region


# 用途 拒绝重复 JSON 字段，避免对同一清单产生不同解释。
# 参数 entries 为解码时保留原顺序的键值对。
# 返回值 字典；发现重复键时抛错。
def unique_object(entries):
    value = dict(entries)
    if len(value) != len(entries):
        raise ValueError("duplicate JSON key")
    return value


# 用途 读取镜像库返回的结构化对象。
# 参数 raw 为已经过大小限制的 HTTP 响应，stage 为可安全显示的步骤。
# 返回值 解析出的 JSON 对象；结构或编码异常时抛错。
def json_object(raw, stage):
    try:
        value = json.loads(raw, object_pairs_hook=unique_object)
    except (ValueError, RecursionError) as exc:
        raise CatalogError(f"{stage}返回了无效的 JSON。") from exc
    if not isinstance(value, dict):
        raise CatalogError(f"{stage}返回了无效的对象。")
    return value


# 用途 从认证质询中核对固定区域授权路径和单一仓库只读权限。
# 参数 header 为 WWW-Authenticate，repo、region 分别为已核实的仓库和区域。
# 返回值 已核验的认证 URL；认证目标或权限越界时抛错。
def authorization_url(header, repo, region):
    scheme, _, parameters = header.partition(" ")
    fields = {}
    for item in parse_http_list(parameters):
        pair = re.fullmatch(r'([a-z]+)="([^"\\]+)"', item.strip())
        if not pair or pair.group(1) in fields:
            raise CatalogError("镜像目录返回了无效的认证质询。")
        fields[pair.group(1)] = pair.group(2)
    expected_realm = f"https://dockerauth.{region}.aliyuncs.com/auth"
    service_prefix = re.escape(f"registry.aliyuncs.com:{region}:china:cri-")
    if (scheme.lower() != "bearer" or set(fields) != {"realm", "service", "scope"}
            or fields["realm"] != expected_realm
            or not re.fullmatch(service_prefix + "[a-z0-9]+", fields["service"])
            or fields["scope"] != f"repository:{repo}:pull"):
        raise CatalogError("镜像目录的认证地址或只读范围未经核验。")
    query = urlencode({"service": fields["service"], "scope": fields["scope"]})
    return f"{expected_realm}?{query}"


# 用途 解析下一页并重新构造相同仓库的安全分页地址。
# 参数 base、path 为授权的公网根地址和列表路径，link 为响应分页头，tags 为当前页标签。
# 返回值 下一页地址或 None；跨站、越权或无法证明连续的分页时抛错。
def next_page_url(base, path, link, tags):
    if not link:
        if len(tags) < PAGE_SIZE:
            return None
        if sorted(tags) != tags:
            raise CatalogError("镜像目录缺少可验证的分页游标。")
        return f"{base}{path}?{urlencode({'n': PAGE_SIZE, 'last': tags[-1]})}"
    match = re.fullmatch(r'<([^\s<>]+)>\s*;\s*rel="next"', link.strip(), re.IGNORECASE)
    if not match:
        raise CatalogError("镜像目录返回了无法验证的分页链接。")
    try:
        target = urlsplit(urljoin(base, match.group(1)))
        query = parse_qs(target.query, strict_parsing=True, max_num_fields=2)
    except ValueError as exc:
        raise CatalogError("镜像目录分页链接无效。") from exc
    page_size = query.get("n", [str(PAGE_SIZE)])
    last = query.get("last", [])
    if (target.scheme != "https" or target.netloc != urlsplit(base).netloc
            or target.path != path or target.fragment or set(query) - {"n", "last"}
            or len(page_size) != 1 or not re.fullmatch(r"[1-9][0-9]{0,2}", page_size[0])
            or int(page_size[0]) > PAGE_SIZE or len(last) != 1 or last[0] not in tags):
        raise CatalogError("镜像目录分页链接超出受信仓库范围。")
    return f"{base}{path}?{urlencode({'n': page_size[0], 'last': last[0]})}"


# 用途 核对普通镜像清单的配置类型及完整摘要。
# 参数 manifest 是读取并按原始字节校验过的镜像清单。
# 返回值 配置摘要；清单结构无效时抛错。
def image_config_digest(manifest):
    config = manifest.get("config")
    if (manifest.get("mediaType") not in MANIFEST_TYPES or not isinstance(config, dict)
            or not isinstance(config.get("mediaType"), str)
            or config.get("mediaType") not in CONFIG_TYPES
            or not isinstance(config.get("digest"), str) or not DIGEST.fullmatch(config["digest"])):
        raise CatalogError("镜像清单未提供有效的镜像配置摘要。")
    return config["digest"]


# 用途 为镜像索引确定唯一的 linux/amd64 镜像描述符。
# 参数 index 为读取并校验过的 OCI 或 Docker 镜像索引。
# 返回值 镜像清单摘要；平台缺失或出现歧义时抛错。
def platform_manifest_digest(index):
    manifests = index.get("manifests")
    if not isinstance(manifests, list) or any(not isinstance(item, dict) for item in manifests):
        raise CatalogError("镜像索引的平台列表无效。")
    candidates = [
        item for item in manifests
        if isinstance(item.get("platform"), dict)
        and item["platform"].get("os") == "linux"
        and item["platform"].get("architecture") == "amd64"
    ]
    if len(candidates) != 1:
        raise CatalogError("镜像索引未提供唯一的 linux/amd64 镜像。")
    selected = candidates[0]
    annotations = selected.get("annotations", {})
    digest = selected.get("digest")
    media_type = selected.get("mediaType")
    if (not isinstance(media_type, str) or media_type not in MANIFEST_TYPES
            or not isinstance(annotations, dict)
            or annotations.get("vnd.docker.reference.type") == "attestation-manifest"
            or not isinstance(digest, str) or not DIGEST.fullmatch(digest)):
        raise CatalogError("镜像索引的平台描述符无效。")
    return digest


class Registry:
    # 用途 建立受限的 ACR 客户端和共享查询期限。
    # 参数 base、repo、region 为已核验的 ACR 信息，opener 是 HTTP 传输。
    # 返回值 无。
    def __init__(self, base, repo, region, opener):
        self.base = base
        self.repo = repo
        self.region = region
        self.opener = opener
        self.deadline = monotonic() + TOTAL_TIMEOUT
        self.tags_path = f"/v2/{repo}/tags/list"
        self.token = ""

    # 用途 发出有大小限制和超时的 HTTPS GET。
    # 参数 url、headers 为经调用方核验的地址和请求头，stage 为诊断阶段。
    # 参数 limit 为响应字节上限，challenge 表示只接受 401 认证质询。
    # 返回值 原始响应字节及响应头；访问失败时抛错而不打印请求内容。
    def get(self, url, headers, stage, limit=MAX_METADATA, challenge=False):
        request = Request(url, headers={"Accept-Encoding": "identity", **headers}, method="GET")
        timeout = min(REQUEST_TIMEOUT, self.deadline - monotonic())
        if timeout <= 0:
            raise CatalogError(f"{stage}超过目录查询时限。")
        try:
            with self.opener.open(request, timeout=timeout) as response:
                if response.status != 200 or challenge:
                    raise CatalogError(f"{stage}返回了意外的 HTTP 状态。")
                length = response.headers.get("Content-Length")
                if length and (not length.isdecimal() or len(length) > 9 or int(length) > limit):
                    raise CatalogError(f"{stage}响应大小超出限制。")
                raw = response.read(limit + 1)
                if len(raw) > limit:
                    raise CatalogError(f"{stage}响应大小超出限制。")
                return raw, response.headers
        except HTTPError as exc:
            try:
                if challenge and exc.code == 401:
                    return b"", exc.headers
                raise CatalogError(f"{stage}失败（HTTP {exc.code}）。") from exc
            finally:
                exc.close()
        except (URLError, OSError, HTTPException) as exc:
            raise CatalogError(f"{stage}网络请求失败。") from exc

    # 用途 只向已验证的区域认证服务交换仓库只读令牌。
    # 参数 username、password 由现有 GitHub 流水线凭据提供。
    # 返回值 无，成功后客户端持有仅用于读取该仓库的令牌。
    def authenticate(self, username, password):
        _, headers = self.get(
            f"{self.base}{self.tags_path}?n={PAGE_SIZE}", {}, "镜像目录认证", challenge=True
        )
        token_url = authorization_url(headers.get("WWW-Authenticate", ""), self.repo, self.region)
        basic = base64.b64encode(f"{username}:{password}".encode()).decode("ascii")
        raw, _ = self.get(
            token_url, {"Authorization": f"Basic {basic}"}, "镜像仓库授权", MAX_AUTH
        )
        auth = json_object(raw, "镜像仓库授权")
        token = auth.get("token") or auth.get("access_token")
        if (not isinstance(token, str) or len(token) > 8192
                or not re.fullmatch(r"[A-Za-z0-9._~+/-]+=*", token)
                or auth.get("access_token", token) != token):
            raise CatalogError("镜像仓库授权没有提供有效令牌。")
        self.token = token

    # 用途 分页读取单个受信仓库的标签元数据。
    # 参数 无。
    # 返回值 唯一标签列表及是否由于页数上限结束。
    def list_tags(self):
        url = f"{self.base}{self.tags_path}?n={PAGE_SIZE}"
        visited = set()
        tags = set()
        for _ in range(MAX_PAGES):
            if url in visited:
                raise CatalogError("镜像目录返回了循环分页。")
            visited.add(url)
            raw, headers = self.get(
                url, {"Authorization": f"Bearer {self.token}"}, "镜像标签目录"
            )
            result = json_object(raw, "镜像标签目录")
            page = result.get("tags")
            if "tags" in result and page is None:
                page = []
            if (result.get("name") != self.repo or not isinstance(page, list)
                    or len(page) > PAGE_SIZE
                    or any(not isinstance(tag, str) or not TAG.fullmatch(tag) for tag in page)):
                raise CatalogError("镜像目录返回了超出范围的仓库或标签。")
            tags.update(page)
            url = next_page_url(self.base, self.tags_path, headers.get("Link"), page)
            if url is None:
                return tags, False
        return tags, True

    # 用途 只读取清单并校验其原始 HTTP 响应摘要。
    # 参数 reference 为验证通过的标签或固定摘要。
    # 返回值 清单对象与原始响应的完整摘要，读取或摘要不符时抛错。
    def manifest(self, reference):
        headers = {
            "Authorization": f"Bearer {self.token}",
            "Accept": ", ".join(sorted(INDEX_TYPES | MANIFEST_TYPES)),
        }
        raw, response_headers = self.get(
            f"{self.base}/v2/{self.repo}/manifests/{reference}", headers, "镜像清单"
        )
        actual = "sha256:" + hashlib.sha256(raw).hexdigest()
        advertised = response_headers.get("Docker-Content-Digest")
        if (advertised is not None and advertised != actual) or (
            DIGEST.fullmatch(reference) and reference != actual
        ):
            raise CatalogError("镜像清单内容与固定摘要不一致。")
        manifest = json_object(raw, "镜像清单")
        if manifest.get("schemaVersion") != 2 or not isinstance(manifest.get("mediaType"), str):
            raise CatalogError("镜像清单版本或媒体类型无效。")
        return manifest, actual

    # 用途 检查某标签是否可以证明同一实际运行镜像并固定到不可变地址。
    # 参数 tag 为目录返回的标签，expected 为运行容器的 Docker 配置 ID。
    # 返回值 顶层固定摘要、明确不匹配时的 None；异常清单时抛错。
    def matching_digest(self, tag, expected):
        root, digest = self.manifest(tag)
        image = root
        if root["mediaType"] in INDEX_TYPES:
            image, _ = self.manifest(platform_manifest_digest(root))
        if image_config_digest(image) != expected:
            return None
        # 确认计算出的顶层摘要可以按内容重新读取，而不依赖可变标签。
        self.manifest(digest)
        return digest


# 用途 在固定查询预算内证明运行镜像存在于指定受信仓库。
# 参数 image_id 为容器镜像配置摘要。
# 参数 public_repository 和 pull_repository 为成对仓库。
# 参数 username、password 为凭据，opener 为可选的测试 HTTP 传输。
# 返回值 唯一固定拉取引用；无法证明时抛出不含凭据的错误。
def resolve(image_id, public_repository, pull_repository, username, password, opener=None):
    if not DIGEST.fullmatch(image_id) or not username or not password or ":" in username:
        raise CatalogError("镜像查询缺少有效的镜像 ID 或仓库认证。")
    base, repo, region = registry_location(public_repository, pull_repository)
    registry = Registry(base, repo, region, opener or build_opener(RejectRedirects()))
    registry.authenticate(username, password)
    tags, truncated = registry.list_tags()
    # 先查本流程尚未验证的历史标签，再考虑 CI 格式标签。
    candidates = sorted(tags, key=lambda tag: (bool(CI_TAG.fullmatch(tag)), tag))
    checked = errors = 0
    first_error = ""
    with ThreadPoolExecutor(max_workers=WORKERS) as pool:
        futures = [
            pool.submit(registry.matching_digest, tag, image_id)
            for tag in candidates[:MAX_CANDIDATES]
        ]
        for future in as_completed(futures):
            checked += 1
            try:
                digest = future.result()
            except CatalogError as exc:
                errors += 1
                if not first_error:
                    first_error = str(exc)
                continue
            if digest:
                for pending in futures:
                    pending.cancel()
                return f"{pull_repository}@{digest}"
    limit_hit = truncated or len(candidates) > MAX_CANDIDATES or monotonic() >= registry.deadline
    raise CatalogError(
        f"受信镜像目录未找到与运行镜像 ID 一致的摘要（发现 {len(tags)} 个标签，"
        f"尝试检查 {checked} 个，其中异常 {errors} 个，"
        f"达到查询上限：{'是' if limit_hit else '否'}）。{first_error}"
    )


# 用途 运行一次只读镜像目录查询。
# 参数 依序读取三个命令行参数，并从环境变量读取仓库凭据。
# 返回值 0 时标准输出仅含固定引用，非零时标准错误含无凭据诊断。
def main():
    if len(sys.argv) != 4:
        print("镜像目录查询参数数量无效。", file=sys.stderr)
        return 1
    try:
        result = resolve(
            *sys.argv[1:], os.getenv("ACR_USERNAME", ""), os.getenv("ACR_PASSWORD", "")
        )
    except CatalogError as exc:
        print(str(exc), file=sys.stderr)
        return 1
    print(result)
    return 0


if __name__ == "__main__":
    sys.exit(main())
