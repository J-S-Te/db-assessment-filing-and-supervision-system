"""验证 GitHub API 回包下的 PR CI 复用边界。"""

import importlib.util
from pathlib import Path
import unittest


SPEC = importlib.util.spec_from_file_location(
    "github_ci_reuse", Path(__file__).with_name("github-ci-reuse.py")
)
REUSE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(REUSE)
REPOSITORY = "owner/repo"
MERGE = "1" * 40
HEAD = "2" * 40
TREE = "3" * 40
PREFIX = f"repos/{REPOSITORY}"
PULLS = f"{PREFIX}/commits/{MERGE}/pulls"
RUNS = (
    f"{PREFIX}/actions/workflows/ci-cd.yml/runs"
    f"?event=pull_request&status=success&head_sha={HEAD}&per_page=20"
)
JOBS = f"{PREFIX}/actions/runs/71/attempts/2/jobs?per_page=100"


class ReuseTest(unittest.TestCase):
    def test_requires_merge_identity_and_successful_matching_tree(self):
        """用途：验证只复用同一 PR、同一源码树且通过验收的运行。
        参数：无，使用三种 GitHub API 响应夹具。
        返回值：无，身份、源码树、范围或成功状态处理错误时失败。
        """
        cases = [
            (MERGE, "main", 10, TREE, "full", "success", "success", "full", 71),
            (MERGE, "main", 10, TREE, "none", "success", "success", "none", 71),
            (MERGE, "main", 10, TREE, "full", "success", "success", "none", 71),
            (MERGE, "main", 10, TREE, "none", "success", "success", "full", None),
            (MERGE, "main", 10, "4" * 40, "full", "success", "success", "full", None),
            (MERGE, "main", 11, TREE, "full", "success", "success", "full", None),
            (MERGE, "main", 10, TREE, "full", "failure", "success", "full", None),
            (MERGE, "main", 10, TREE, "full", "success", "skipped", "full", None),
            ("5" * 40, "main", 10, TREE, "full", "success", "success", "full", None),
            (MERGE, "test", 10, TREE, "full", "success", "success", "full", None),
        ]
        for revision, branch, pr, tree, checked, run_state, job_state, required, expected in cases:
            with self.subTest(case=(revision, branch, pr, tree, checked, run_state, job_state)):
                endpoints = {
                    PULLS: [{
                        "number": 10, "merge_commit_sha": revision, "merged_at": "2026-12-11",
                        "head": {"sha": HEAD, "repo": {"full_name": REPOSITORY}},
                        "base": {"ref": branch, "repo": {"full_name": REPOSITORY}},
                    }],
                    RUNS: {"workflow_runs": [{
                        "event": "pull_request", "status": "completed", "conclusion": run_state,
                        "head_sha": HEAD, "head_repository": {"full_name": REPOSITORY},
                        "id": 71, "run_attempt": 2,
                    }]},
                    JOBS: {"jobs": [{
                        "name": f"CI gate PR #{pr} tree {tree} scope {checked}",
                        "conclusion": job_state,
                    }]},
                }
                self.assertEqual(
                    REUSE.matching_run(endpoints.__getitem__, REPOSITORY, MERGE, TREE, required),
                    expected,
                )

    def test_push_without_associated_pr_runs_fresh_tests(self):
        """用途：验证直接推送不命中 PR 验收记录。
        参数：无，提交关联的 PR 列表为空。
        返回值：无，尝试复用测试时失败。
        """
        self.assertIsNone(
            REUSE.matching_run({PULLS: []}.__getitem__, REPOSITORY, MERGE, TREE, "full")
        )


if __name__ == "__main__":
    unittest.main()
