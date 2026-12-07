"""只读核对业务仓库、在途改动与内网 main 基线。"""

import os
from pathlib import Path
import re
import subprocess

EXPECTED_ORIGIN = "http://192.168.3.22:3000/admin/grade-business.git"


# 用途 在指定业务检出执行预检所需的只读 Git 查询。
# 参数 root 是待查目录，args 是固定的 Git 子命令与参数。
# 返回值 命令状态和输出，网络或执行异常映射为失败。
def git(root, *args):
    try:
        result = subprocess.run(
            ["git", "--no-optional-locks", "-C", str(root), *args],
            text=True, capture_output=True, timeout=12, check=False,
            env={**os.environ, "GIT_TERMINAL_PROMPT": "0"},
        )
    except (OSError, subprocess.TimeoutExpired):
        return 1, ""
    return result.returncode, result.stdout


# 用途 校验当前代码所属的远端与内网 main 是否已纳入当前版本。
# 参数 root 是待核的业务仓库路径。
# 返回值 退出状态和可打印说明，已有改动只报告。
def check(root):
    code, state = git(root, "status", "--short", "--branch")
    if code:
        return 1, "无法读取当前业务工作区状态"
    code, origin = git(root, "remote", "get-url", "origin")
    origin_url = origin.strip().rstrip("/").removesuffix(".git")
    if code or origin_url != EXPECTED_ORIGIN.removesuffix(".git"):
        return 1, "远端 origin 不是业务版内网 Gitea"
    code, head = git(root, "rev-parse", "--verify", "HEAD")
    if code:
        return 1, "无法确认当前检出的提交"
    code, main = git(root, "ls-remote", "--exit-code", "origin", "refs/heads/main")
    match = re.fullmatch(r"([0-9a-f]{40})\trefs/heads/main\n?", main)
    if code or not match:
        return 1, "无法核对内网 main 的当前版本"
    main_sha, head_sha = match.group(1), head.strip()
    code, _ = git(root, "merge-base", "--is-ancestor", main_sha, head_sha)
    summary = f"{state.rstrip()}\nHEAD {head_sha}\n内网 main {main_sha}"
    if code:
        return 1, summary + "\n无法确认当前提交包含内网主线，请先按工程指令核对并同步。"
    return 0, summary + "\n已确认当前提交包含内网主线。"


if __name__ == "__main__":
    status, message = check(Path.cwd())
    print(message)
    raise SystemExit(status)
