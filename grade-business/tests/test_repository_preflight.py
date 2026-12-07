"""验证仓库基线检查仅使用只读 Git 命令，并区分主线过时和错误仓库。"""

from pathlib import Path
import unittest
from unittest.mock import patch

import repository_preflight


class RepositoryPreflightTest(unittest.TestCase):
    # 用途 验证当前分支包含远端主线时允许继续，包括已有未提交改动。
    # 参数 self 为 unittest 的测试实例。
    # 返回值 无。
    def test_accepts_branch_containing_main_without_cleaning(self):
        replies = [
            (0, "## feature\n M existing.go\n"),
            (0, repository_preflight.EXPECTED_ORIGIN + "\n"),
            (0, "c" * 40 + "\n"),
            (0, "b" * 40 + "\trefs/heads/main\n"),
            (0, ""),
        ]
        with patch.object(repository_preflight, "git", side_effect=replies) as read:
            status, message = repository_preflight.check(Path("/fixture"))
        self.assertEqual(status, 0)
        self.assertIn("existing.go", message)
        self.assertEqual(
            read.call_args.args[1:], ("merge-base", "--is-ancestor", "b" * 40, "c" * 40)
        )

    # 用途 验证错误远端在发起网络查询前被识别。
    # 参数 self 为 unittest 的测试实例。
    # 返回值 无。
    def test_rejects_wrong_origin_before_network(self):
        with patch.object(repository_preflight, "git", side_effect=[
            (0, "## main\n"), (0, "https://example.invalid/grade-business.git\n"),
        ]) as read:
            status, message = repository_preflight.check(Path("/fixture"))
        self.assertNotEqual(status, 0)
        self.assertIn("远端", message)
        self.assertEqual(read.call_count, 2)

    # 用途 验证远端主线无法证明为当前版本的祖先时请求人工同步。
    # 参数 self 为 unittest 的测试实例。
    # 返回值 无。
    def test_rejects_missing_or_advanced_main(self):
        for return_code in (1, 128):
            with self.subTest(return_code=return_code):
                with patch.object(repository_preflight, "git", side_effect=[
                    (0, "## feature\n"), (0, repository_preflight.EXPECTED_ORIGIN + "\n"),
                    (0, "c" * 40 + "\n"), (0, "b" * 40 + "\trefs/heads/main\n"),
                    (return_code, ""),
                ]):
                    status, message = repository_preflight.check(Path("/fixture"))
                self.assertNotEqual(status, 0)
                self.assertIn("主线", message)


if __name__ == "__main__":
    unittest.main()
