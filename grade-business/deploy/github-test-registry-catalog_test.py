#!/usr/bin/env python3
"""在内存中模拟私有镜像库，验证只读查询及信任边界。"""

import base64
from email.message import Message
import hashlib
from importlib.util import module_from_spec, spec_from_file_location
import io
import json
from pathlib import Path
import unittest
from unittest import mock
from urllib.error import HTTPError
from urllib.parse import parse_qs, urlsplit


spec = spec_from_file_location(
    "registry_catalog", Path(__file__).with_name("github-test-registry-catalog.py")
)
catalog = module_from_spec(spec)
spec.loader.exec_module(catalog)

HOST = "sample-registry.cn-hangzhou.cr.aliyuncs.com"
PATH = "namespace/project"
PUBLIC_REPO = f"{HOST}/{PATH}"
VPC_REPO = f"sample-registry-vpc.cn-hangzhou.cr.aliyuncs.com/{PATH}"
REALM = "https://dockerauth.cn-hangzhou.aliyuncs.com/auth"
SERVICE = "registry.aliyuncs.com:cn-hangzhou:china:cri-sample"
SCOPE = f"repository:{PATH}:pull"
TAG = "old-release"
EXPECTED_ID = "sha256:" + "a" * 64
OTHER_ID = "sha256:" + "b" * 64
OCI_MANIFEST = "application/vnd.oci.image.manifest.v1+json"
OCI_INDEX = "application/vnd.oci.image.index.v1+json"
OCI_CONFIG = "application/vnd.oci.image.config.v1+json"


# 用途 计算模拟仓库返回的原始 JSON 与其地址。
# 参数 value 为响应对应的数据对象。
# 返回值 JSON 原始字节及完整 SHA256。
def digest_response(value):
    raw = json.dumps(value, separators=(",", ":")).encode()
    return raw, "sha256:" + hashlib.sha256(raw).hexdigest()


class Response(io.BytesIO):
    """提供查询所需的响应接口。"""

    # 用途 初始化一个确定长度的模拟 HTTP 响应。
    # 参数 raw 为响应字节，headers 为附加头字段。
    # 返回值 无。
    def __init__(self, raw, headers=()):
        super().__init__(raw)
        self.status = 200
        self.headers = Message()
        self.headers["Content-Length"] = str(len(raw))
        for name, value in headers:
            self.headers[name] = value


class Registry:
    """模拟私有 ACR 的标签、认证、摘要和清单接口。"""

    # 用途 建立索引、平台清单和一份额外的证明清单描述符。
    # 参数 scenario 控制服务端响应场景。
    # 返回值 无。
    def __init__(self, scenario):
        self.scenario = scenario
        self.calls = []
        self.config = OTHER_ID if scenario == "wrong-config" else EXPECTED_ID
        self.child_raw, self.child_digest = digest_response({
            "schemaVersion": 2, "mediaType": OCI_MANIFEST,
            "config": {
                "mediaType": [] if scenario == "bad-config-shape" else OCI_CONFIG,
                "digest": self.config,
            },
            "layers": [],
        })
        child = {
            "mediaType": OCI_MANIFEST, "digest": self.child_digest,
            "platform": {"os": "linux", "architecture": "amd64"},
        }
        attest = {
            "mediaType": OCI_MANIFEST, "digest": OTHER_ID,
            "platform": {"os": "unknown", "architecture": "unknown"},
            "annotations": {"vnd.docker.reference.type": "attestation-manifest"},
        }
        manifests = [child, attest, child] if scenario == "ambiguous" else [child, attest]
        self.root_raw, self.root_digest = digest_response({
            "schemaVersion": 2, "mediaType": OCI_INDEX, "manifests": manifests,
        })
        if scenario == "single-manifest":
            self.root_raw, self.root_digest = self.child_raw, self.child_digest

    # 用途 模拟仅允许此仓库拉取范围的 HTTP 请求。
    # 参数 request 为实际发出的请求，timeout 为查询规定的秒数。
    # 返回值 模拟响应。越界请求触发测试失败。
    def open(self, request, timeout):
        parts = urlsplit(request.full_url)
        auth = request.get_header("Authorization")
        self.calls.append((parts.hostname, parts.path, bool(auth)))
        assert request.get_method() == "GET"
        assert parts.scheme == "https" and timeout > 0

        if parts.path == "/auth":
            assert parts.hostname == "dockerauth.cn-hangzhou.aliyuncs.com"
            assert auth == "Basic " + base64.b64encode(b"sample-user:sample-password").decode()
            assert parse_qs(parts.query) == {"service": [SERVICE], "scope": [SCOPE]}
            if self.scenario == "auth-redirect":
                raise HTTPError(
                    request.full_url, 302, "", {"Location": "https://other.test"}, io.BytesIO()
                )
            return Response(b'{"token":"sample.bearer.token"}')

        assert parts.hostname == HOST
        if parts.path == f"/v2/{PATH}/tags/list":
            return self.tags_reply(request, auth, parts.query)

        assert auth == "Bearer sample.bearer.token"
        prefix = f"/v2/{PATH}/manifests/"
        assert parts.path.startswith(prefix)
        ref = parts.path[len(prefix):]
        if self.scenario == "next-page" and ref == "first":
            raise HTTPError(request.full_url, 404, "", {}, io.BytesIO())
        if ref == TAG:
            digest = OTHER_ID if self.scenario == "bad-digest" else self.root_digest
            return Response(self.root_raw, [("Docker-Content-Digest", digest)])
        if ref == self.child_digest:
            return Response(self.child_raw)
        assert ref == self.root_digest
        raw = self.child_raw if self.scenario == "rebound-digest" else self.root_raw
        return Response(raw)

    # 用途 生成认证质询及指定的标签页。
    # 参数 request、auth、query 为本次请求、认证头与查询参数。
    # 返回值 首次抛出认证质询，其余返回模拟目录。
    def tags_reply(self, request, auth, query):
        args = parse_qs(query)
        assert "n" in args
        if auth is None:
            realm = "https://other.test/auth" if self.scenario == "bad-realm" else REALM
            scope = SCOPE + ",push" if self.scenario == "bad-scope" else SCOPE
            header = f'Bearer realm="{realm}",service="{SERVICE}",scope="{scope}"'
            raise HTTPError(
                request.full_url, 401, "", {"WWW-Authenticate": header}, io.BytesIO()
            )
        assert auth == "Bearer sample.bearer.token"
        if self.scenario == "bad-page":
            return Response(b'{"name":"namespace/another","tags":["old-release"]}')
        if self.scenario == "offhost-page":
            link = f'<https://example.test/v2/{PATH}/tags/list?n=100&last={TAG}>; rel="next"'
            return Response(json.dumps({"name": PATH, "tags": [TAG]}).encode(), [("Link", link)])
        if self.scenario in {"next-page", "pagination-loop"} and "last" not in args:
            link = f'</v2/{PATH}/tags/list?n=100&last=first>; rel="next"'
            return Response(json.dumps({"name": PATH, "tags": ["first"]}).encode(), [("Link", link)])
        if self.scenario == "pagination-loop":
            link = f'</v2/{PATH}/tags/list?n=100&last=first>; rel="next"'
            return Response(json.dumps({"name": PATH, "tags": ["first"]}).encode(), [("Link", link)])
        return Response(json.dumps({"name": PATH, "tags": [TAG]}).encode())


class CatalogTests(unittest.TestCase):
    # 用途 通过模拟仓库执行完整的目录解析。
    # 参数 scenario 为模拟情景。
    # 返回值 解析出的固定镜像和记录过的请求。
    def resolve(self, scenario):
        fixture = Registry(scenario)
        result = catalog.resolve(
            EXPECTED_ID, PUBLIC_REPO, VPC_REPO, "sample-user", "sample-password", fixture
        )
        return result, fixture

    # 用途 验证手工标签只有在平台配置摘要相等后才能返回顶级固定引用。
    # 参数 无。
    # 返回值 无。
    def test_exact_match_on_legacy_tag(self):
        for scenario in ("good", "single-manifest"):
            with self.subTest(scenario=scenario):
                result, fixture = self.resolve(scenario)
                self.assertEqual(result, f"{VPC_REPO}@{fixture.root_digest}")
                pinned = (HOST, f"/v2/{PATH}/manifests/{fixture.root_digest}", True)
                self.assertIn(pinned, fixture.calls)

    # 用途 验证只读查询允许同仓库链接并能查到下一页。
    # 参数 无。
    # 返回值 无。
    def test_follow_same_repo_next_page(self):
        result, fixture = self.resolve("next-page")
        self.assertEqual(result, f"{VPC_REPO}@{fixture.root_digest}")

    # 用途 验证配置摘要、内容摘要或平台不可信时无法选中镜像。
    # 参数 无。
    # 返回值 无。
    def test_reject_wrong_platform_or_content(self):
        for scenario in (
            "wrong-config", "bad-digest", "rebound-digest", "ambiguous", "bad-config-shape"
        ):
            with self.subTest(scenario=scenario), self.assertRaises(catalog.CatalogError):
                self.resolve(scenario)

    # 用途 验证凭据不发送到未经核验的认证地址、仓库范围或跳转地址。
    # 参数 无。
    # 返回值 无。
    def test_reject_foreign_or_redirected_auth(self):
        for scenario in ("bad-realm", "bad-scope", "auth-redirect"):
            fixture = Registry(scenario)
            with self.subTest(scenario=scenario), self.assertRaises(catalog.CatalogError):
                catalog.resolve(
                    EXPECTED_ID, PUBLIC_REPO, VPC_REPO, "sample-user", "sample-password", fixture
                )
            expected_paths = [f"/v2/{PATH}/tags/list"]
            if scenario == "auth-redirect":
                expected_paths += ["/auth"]
            self.assertEqual([call[1] for call in fixture.calls], expected_paths)

    # 用途 验证错误仓库、越界链接和循环分页均中止查询。
    # 参数 无。
    # 返回值 无。
    def test_reject_untrusted_catalog_pages(self):
        for scenario in ("bad-page", "offhost-page", "pagination-loop"):
            fixture = Registry(scenario)
            with self.subTest(scenario=scenario), self.assertRaises(catalog.CatalogError):
                catalog.resolve(
                    EXPECTED_ID, PUBLIC_REPO, VPC_REPO, "sample-user", "sample-password", fixture
                )
            self.assertFalse(any("/manifests/" in call[1] for call in fixture.calls))

    # 用途 验证 HTTP 请求器拒绝自动重定向。
    # 参数 无。
    # 返回值 无。
    def test_redirect_handler_refuses_forwarding(self):
        redirect = catalog.RejectRedirects()
        self.assertIsNone(redirect.redirect_request(None, None, 307, "", {}, "https://other.test"))

    # 用途 验证目录预算用尽时报告已查询数量和有界上限。
    # 参数 无。
    # 返回值 无。
    def test_report_bounded_catalog(self):
        with mock.patch.object(catalog, "MAX_PAGES", 1):
            with self.assertRaisesRegex(catalog.CatalogError, "发现 1 个标签.*查询上限：是"):
                self.resolve("next-page")


if __name__ == "__main__":
    unittest.main()
