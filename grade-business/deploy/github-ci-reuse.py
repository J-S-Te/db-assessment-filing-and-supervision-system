"""仅复用 GitHub 记录的、已验证当前源码树的 PR 检查。"""

import json
import subprocess
import sys


def github_api(path):
    """用途：通过 GitHub Actions 的只读凭据查询运行记录。
    参数：path 为仓库内固定的 GitHub REST API 路径。
    返回值：API 返回的 JSON，查询或解析失败时抛出异常。
    """
    response = subprocess.run(
        ["gh", "api", path], check=True, capture_output=True, timeout=10
    )
    return json.loads(response.stdout)


def matching_run(query, repository, revision, tree, scope):
    """用途：查找能够覆盖本次主分支测试要求的已通过 PR 运行。
    参数：query 查询 GitHub API，repository 为仓库名，revision 为合并提交，
          tree 为当前源码树哈希，scope 为当前推送要求的 Go 测试范围。
    返回值：可复用的运行 ID，无匹配时为 None。
    """
    if scope not in {"full", "none"}:
        return None
    repo = f"repos/{repository}"
    pull_requests = query(f"{repo}/commits/{revision}/pulls")
    merged = [
        pr for pr in pull_requests
        if pr["merge_commit_sha"] == revision and pr["merged_at"]
        and pr["base"]["ref"] == "main" and pr["base"]["repo"]["full_name"] == repository
    ]
    if len(merged) != 1:
        return None
    pr = merged[0]
    head = pr["head"]["sha"]
    head_repo = pr["head"]["repo"]
    if not head_repo:
        return None
    names = {f"CI gate PR #{pr['number']} tree {tree} scope full"}
    if scope == "none":
        names.add(f"CI gate PR #{pr['number']} tree {tree} scope none")

    endpoint = f"{repo}/actions/workflows/ci-cd.yml/runs"
    runs = query(f"{endpoint}?event=pull_request&status=success&head_sha={head}&per_page=20")
    for run in runs["workflow_runs"]:
        if (run["event"] != "pull_request" or run["status"] != "completed"
                or run["conclusion"] != "success" or run["head_sha"] != head
                or (run["head_repository"] or {}).get("full_name") != head_repo["full_name"]):
            continue
        run_id, attempt = run["id"], run["run_attempt"]
        jobs = query(f"{repo}/actions/runs/{run_id}/attempts/{attempt}/jobs?per_page=100")
        if any(job["name"] in names and job["conclusion"] == "success" for job in jobs["jobs"]):
            return run_id
    return None


if __name__ == "__main__":
    try:
        run_id = matching_run(github_api, *sys.argv[1:])
    except (subprocess.SubprocessError, KeyError, TypeError, ValueError) as error:
        print(f"PR CI 核验记录不可用（{type(error).__name__}），执行当前提交检查。", file=sys.stderr)
        sys.exit(1)
    if run_id is not None:
        print(run_id)
