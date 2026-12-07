"""生成手工标注和虚拟负载供评估器复现，无审核服务或供应商调用。"""

import hashlib
import json
from pathlib import Path
from random import Random
from statistics import mean


SEEDS = (127, 739, 2843)
JOBS_PER_SEED, CAPACITY = 375, 8
LOADS = ("low", "sustained80", "sustained95", "burst", "mixed")
HEAVY_FAMILIES = {"长文", "矩阵", "图像", "截断续审"}
FAULTS = ("429", "5xx", "connection", "interrupted", "timeout", "truncated",
          "missing_response", "invalid_citation", "invalid_response", "stale")


def fixture_labels():
    """用途 加载分族独立描述的评分与虚拟负载案例。
    参数 无。
    返回值 手工契约样本，非已运行的审核材料。
    """
    source = Path(__file__).with_name("filing_audit_fixtures.json")
    families = json.loads(source.read_text(encoding="utf-8"))
    cases = []
    for family_id, (family, rows) in enumerate(families.items(), 1):
        for offset, (condition, status, reusable) in enumerate(rows, 1):
            identifier = f"fixture-{family_id:02d}-{offset:02d}"
            case = {"id": identifier, "materialRevision": 1, "family": family,
                    "condition": condition, "reusable": reusable}
            cases.append(fixture_contract(case, status, offset))
    return cases


def fixture_contract(case, status, offset):
    """用途 形成可离线评分的术语、原件定位及独立缺陷记录。
    参数 case 为手工语义描述，status 为其预先标注状态，offset 为分族编号。
    返回值 带结构化标签的样本，原件定位为合成元数据。
    """
    name, group = case["id"], case["family"]
    contexts = [f"{name}:表/第{offset}行", f"{name}:报告/第{offset}段"]
    points = [{"attachmentId": f"{name}-form", "location": f"表格第 {offset} 行"},
              {"attachmentId": f"{name}-report", "location": f"第 {offset} 段"}]
    defects = []
    if status == "issue_found":
        defects = [
            dict(point, ruleId=group, subject=name, field=f"字段 {index}")
            for index, point in enumerate(points if group == "独立缺陷" else points[:1], 1)
        ]
    business = "review" if status in {"execution_failed", "insufficient_evidence"} else status
    label = {"ruleId": group, "key": "标注义务", "scopeKey": name, "status": status,
             "subject": name, "applicability": "excluded" if status == "not_applicable" else "applies",
             "businessStatus": business,
             "technicalStatus": "incomplete" if status == "execution_failed" else "complete",
             "pair": contexts if group == "跨材料等级" else [],
             "pendingReason": case["condition"] if business == "review" else "",
             "requiredRead": contexts, "evidence": points}
    return dict(case, defects=defects, subchecks=[label], strata=[group])


def authored_observations(cases):
    """用途 为评分器建立明确标为手工的输出形状样本。
    参数 cases 为手工合同样本。
    返回值 从标注构造的结果形状示例，无解析、引文校验或落库证据。
    """
    return [{"id": row["id"], "materialRevision": row["materialRevision"],
             "automated": [dict(defect, status="confirmed") for defect in row["defects"]],
             "coverage": {"subchecks": [dict(label, actualRead=label["requiredRead"])
                                        for label in row["subchecks"]]}} for row in cases]


def shared_draw(seed, identifier, task, attempt):
    """用途 使任务抖动和故障身份不受两臂请求计数变化影响。
    参数 seed 为种子，identifier 为运行身份，task 为求证职责，attempt 为逻辑尝试。
    返回值 同一对运行、任务和尝试共用的随机源。
    """
    identity = json.dumps([seed, identifier, task, attempt]).encode()
    return Random(int.from_bytes(hashlib.sha256(identity).digest()[:8], "big"))


def model_attempts(seed, job_id, name, stage, ms, dependencies, *, reason="initial"):
    """用途 建立可出错的逻辑任务、实发请求及后续重试。
    参数 seed、job_id 为成对种子与运行身份，name、stage 为职责和阶段，
    ms、dependencies 为基础服务时间和依赖，reason 为首次调用原因。
    返回值 两臂可按职责配对的节点列表，末节点为完整尝试终点。
    """
    rng = shared_draw(seed, job_id, name, 1)
    fault = rng.choice(FAULTS) if rng.randrange(100) < 7 else "ok"
    out = []
    for index in (1, 2) if fault != "ok" else (1,):
        rng = shared_draw(seed, job_id, name, index)
        service = round(ms * rng.uniform(0.76, 1.28))
        status = fault if index == 1 else "ok"
        settlement = service // 2 if status == "timeout" else 0
        unknown = status in {"timeout", "connection"}
        retry_reasons = {"truncated": "continue", "invalid_citation": "repair",
                         "missing_response": "missing_context"}
        node = {"id": f"{name}:{index}", "taskId": name, "attempt": index,
                "stage": stage, "kind": "model", "dependsOn": dependencies,
                "durationMs": service + settlement + 14, "holdMs": service + settlement,
                "httpMs": service, "reason": reason if index == 1 else retry_reasons.get(fault, "retry"),
                "status": status, "subchecks": [name], "inputTokens": None if unknown else ms * 3,
                "outputTokens": None if unknown else service,
                "firstContentMs": service // 3 if status not in {"timeout", "connection"} else None,
                "delayMs": 0 if index == 1 else 20}
        out.append(node)
        dependencies = [node["id"]]
    return out


def virtual_job(seed, job_id, case, arrival, enabled):
    """用途 用同一案件描述构造具有并行、依赖、结算和落库的模型负载。
    参数 seed、job_id、case、arrival 为成对种子、运行身份、样本和到达时刻，
    enabled 为跳过已完成的精确求证职责的开关。
    返回值 手工定义的运行图，耗时和用量均为估算。
    """
    heavy = case["family"] in HEAVY_FAMILIES
    parse = {"id": "parse", "dependsOn": [], "stage": "parse", "kind": "local",
             "durationMs": 72 if heavy else 37}
    left = model_attempts(seed, job_id, "left", "attachment", 370 if heavy else 155, ["parse"])
    right = model_attempts(seed, job_id, "right", "attachment", 300 if heavy else 130, ["parse"])
    evidence = [left[-1]["id"], right[-1]["id"]]
    nodes = [parse, *left, *right]
    if case["reusable"] and not enabled:
        duplicate = model_attempts(seed, job_id, "completed-search", "grade", 240, evidence,
                                   reason="repeated_completed")
        nodes.extend(duplicate)
        evidence = [duplicate[-1]["id"]]
    grade = model_attempts(seed, job_id, "relation", "grade", 280 if heavy else 180, evidence)
    final = model_attempts(seed, job_id, "final", "review", 240 if heavy else 145,
                           [grade[-1]["id"]], reason="independent_review")
    endpoint = {"id": "persist", "dependsOn": [final[-1]["id"]], "stage": "persist",
                "kind": "local", "durationMs": 31}
    return {"id": job_id, "caseId": case["id"], "arrivalMs": arrival, "materialRevision": 1,
            "terminal": "stable", "resultIdentity": case["id"], "endpointId": "persist",
            "nodes": [*nodes, *grade, *final, endpoint]}


def build_load(cases, scene, seed):
    """用途 冻结一组 A/B 到达、共用变慢时间和工作量组合。
    参数 cases 为基础样本，scene 为压力场景，seed 为抽样与时间种子。
    返回值 两臂运行记录，保持相同到达和共同服务故障轨迹。
    """
    rng = Random(seed)
    population = list(cases)
    if scene == "mixed":
        population.extend(case for case in cases for _ in range(2)
                          if case["family"] in HEAVY_FAMILIES)
    drawn = [rng.choice(population) for _ in range(JOBS_PER_SEED)]
    jobs = [virtual_job(seed, f"job-{i:04d}", case, 0, False) for i, case in enumerate(drawn)]
    work = mean(sum(node.get("holdMs", 0) for node in job["nodes"]) for job in jobs)
    utilization = {"low": 0.25, "sustained80": 0.8, "sustained95": 0.95,
                   "burst": 0.73, "mixed": 0.85}[scene]
    spacing = work / (CAPACITY * utilization)
    arrival = 0.0
    candidate = []
    for index, (baseline, case) in enumerate(zip(jobs, drawn)):
        baseline["arrivalMs"] = round(arrival)
        candidate.append(virtual_job(seed, baseline["id"], case, round(arrival), True))
        if scene == "burst":
            arrival += 3 if index % 18 != 17 else max(3, spacing * 18 - 17 * 3)
        else:
            arrival += spacing * rng.uniform(0.75, 1.25)
    slowdowns = [[round(arrival * p), round(arrival * p) + 930, 2] for p in (0.23, 0.52, 0.79)]
    common = {"seed": seed, "sharedSlowdowns": slowdowns}
    return dict(common, jobs=jobs), dict(common, jobs=candidate)


def synthetic_inputs():
    """用途 为现有命令行评估器生成冻结金标和模拟的两臂输入。
    参数 无。
    返回值 金标、基线和候选三份数据，来源为 hand_authored。
    """
    cases = fixture_labels()
    targets = [case["id"] for case in cases if case["reusable"]]
    required = sorted({(label["ruleId"], label["key"]) for case in cases for label in case["subchecks"]})
    protocol = {"source": "hand_authored", "parserVersion": "fixture-only",
                "budgetVersion": "scripted-estimates", "terminalEvent": "stable_persisted_reviewable",
                "optimization": "exact_completed_grade_obligation", "caseConcurrency": 2,
                "capacity": CAPACITY, "dispatchPolicy": "fifo_eligible",
                "targetCases": targets, "requiredRuleSubchecks": [list(row) for row in required],
                "bootstrapSamples": 400,
                "bootstrapSeed": 73}
    meta = {"datasetVersion": "authored-contract-1", "ruleVersion": "synthetic-rule-shapes-1",
            "modelVersion": "scripted-service-1"}
    scenarios = ([], [])
    for scene in LOADS:
        both_arms = [build_load(cases, scene, seed) for seed in SEEDS]
        for index in range(2):
            scenarios[index].append({"id": scene, "runs": [pair[index] for pair in both_arms]})
    common = {"cases": authored_observations(cases), "protocol": protocol, "metadata": meta,
              "captureSource": "hand_authored"}
    return ({"cases": cases, "protocol": protocol, "metadata": meta},
            dict(common, scenarios=scenarios[0], optimizationEnabled=False),
            dict(common, scenarios=scenarios[1], optimizationEnabled=True))
