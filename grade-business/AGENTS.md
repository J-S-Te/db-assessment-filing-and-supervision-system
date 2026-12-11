# grade-business 开发基线

- 本项目以原路径 `grade-business` 的内网 Gitea 仓库为准。权威远端是
  `http://192.168.3.22:3000/admin/grade-business.git` 的 `refs/heads/main`。
  外层 GitHub 工作区和历史开发分支各有自己的用途。
- 开发前，以及恢复历史任务或工作区时，先查 `git status --short --branch`、
  `git remote get-url origin`、`git rev-parse HEAD` 和
  `git ls-remote origin refs/heads/main`。发现本地基线落后时，先获取该主线版本，
  再在获准的开发工作区应用本次确属新增的差异。
- 准备提交或 PR 时再次核对内网主线是否前移。主线前移时，以新主线重新核对
  本次差异以及冲突，保留新版已有规则、接口、迁移和验收记录。
- 处理历史工作区前先核对分支、主线归属、未提交改动和备份。有在途工作时保护
  原始文件。原路径的 `TASK_STATE.md` 本地验收补记、外层 GitHub 改动、
  本机配置和业务数据按各自归属保护。
