"""对冻结标注、离线采集和调度场景执行 A/B 准入检查。"""

from collections import Counter, defaultdict

from filing_audit_eval import (SUBCHECK_STATUSES, case_index, check_replay_revisions, evaluate,
                               replay_cases, replay_versions, subcheck_details, subcheck_records)
from filing_audit_capture import (MATCH_FIELDS, official_rule_report, planned_subcheck_report,
                                  scored_snapshot_identity)
from filing_audit_replay import (concurrent_duplicates, integer, nonempty, peak_overlap,
                                 performance_report, replay_jobs)


REQUIRED_LOADS = {"low", "sustained80", "sustained95", "burst", "mixed"}
REQUIRED_FAMILIES = {"完整一致", "适用性", "业务待核", "技术缺项", "独立缺陷", "跨材料等级",
                     "多对象", "长文", "旧版 Word", "矩阵", "图像", "截断续审"}
PROVENANCE = {
    "hand_authored": "手工数据，仅验证评分和虚拟时间模型",
    "go_loopback": "Go 回环采集，外部模型由合成响应替代",
    "provider": "供应商离线采集，稳定终点时钟另行汇总",
}


def quality_gate(gold, observed):
    """用途 对单臂独立采集的覆盖、状态和原件定位运行质量硬门槛。
    参数 gold 为冻结金标，observed 为该臂的业务结果快照。
    返回值 现有评估指标、结构化差异及逐项门槛。
    """
    score = evaluate(gold, observed)
    expected = subcheck_records(case_index(gold), observed=False)
    actual = subcheck_records(case_index(observed), observed=True)
    fields, contexts = [], []
    for key, (label,) in expected.items():
        check_expected_label(label)
        candidates = actual.get(key, [])
        if len(candidates) != 1:
            fields.append(dict(subcheck_details([key])[0], fields=["observation"]))
            contexts.extend(subcheck_details([key]))
            continue
        row = candidates[0]
        wrong = [name for name in MATCH_FIELDS if name not in row or label[name] != row[name]]
        if wrong:
            fields.append(dict(subcheck_details([key])[0], fields=wrong))
        actual_read = row.get("actualRead")
        if not isinstance(actual_read, list) or set(label["requiredRead"]) - set(actual_read):
            contexts.extend(subcheck_details([key]))
    auto = score["automated"]
    coverage, evidence = score.get("subcheckCoverage"), score.get("evidenceExactMatch")
    checks = {
        "defectsExact": not any(auto[name] for name in
                                ("missed", "falsePositives", "duplicates", "unscorable", "missingCases")),
        "completeSubchecks": bool(expected and coverage["recorded"] == coverage["expected"]
                                  and not coverage["unexpected"]),
        "allSubcheckStates": bool(expected) and not fields,
        "allRequiredRead": bool(expected) and not contexts,
        "exactEvidenceLocations": evidence is not None and evidence["rate"] == 1,
    }
    return {"quality": score, "subcheckDifferences": fields, "requiredReadDifferences": contexts,
            "checks": checks}


def check_expected_label(label):
    """用途 校验金标明确区分业务判断、技术状态、配对及允许的待核原因。
    参数 label 为单条冻结原子子项标注。
    返回值 无，缺少冻结字段、必读范围或原件定位时抛出 ValueError。
    """
    if set(MATCH_FIELDS) - label.keys() or label["status"] not in SUBCHECK_STATUSES:
        raise ValueError("A/B 金标子项缺少结构化业务状态、技术状态或配对标注")
    required = label.get("requiredRead")
    if not isinstance(required, list) or not required:
        raise ValueError("A/B 金标子项必须有独立定义的必读范围")
    for scope in required:
        nonempty(scope, "requiredRead")
    if label["status"] in {"checked", "issue_found", "not_applicable"} and not label.get("evidence"):
        raise ValueError("确定结论和不适用必须标注必要证据或依据")


def verify_arm(gold, arm, *, enabled):
    """用途 冻结材料、模型预算、规则、解析器、终点和单一开关。
    参数 gold 为金标和运行协议，arm 为采集，enabled 表示候选臂的优化开关。
    返回值 业务结果和冻结版本断言，版本或协议不一致时抛出 ValueError。
    """
    if replay_versions(gold) != replay_versions(arm) or arm.get("protocol") != gold["protocol"]:
        raise ValueError("A/B 采集必须使用同一冻结标注、模型、规则及运行协议")
    if arm.get("optimizationEnabled") is not enabled:
        raise ValueError("A/B 必须单独关闭或开启登记的优化项")
    source = gold["protocol"]["source"]
    if arm.get("captureSource") != source or source not in PROVENANCE:
        raise ValueError("A/B 结果必须明确使用相同的证据来源")
    revisions = {key: integer(case.get("materialRevision"), "materialRevision")
                 for key, case in case_index(gold).items()}
    observed = {"cases": arm["cases"], "metadata": arm["metadata"]}
    cases = replay_cases(observed, revisions)
    result = quality_gate(gold, observed)
    check_replay_revisions(cases, revisions, result["quality"].get("issuePageInputs", {}))
    return result


def indexed(rows, field):
    """用途 构造场景、种子或案件的唯一索引。
    参数 rows 为同层级记录列表，field 为身份字段。
    返回值 以指定字段索引的映射，空组和重复身份抛出 ValueError。
    """
    if not isinstance(rows, list) or any(not isinstance(row, dict) for row in rows):
        raise ValueError(f"{field} 所在集合必须是 JSON 对象列表")
    values = {row[field]: row for row in rows}
    if not values or len(values) != len(rows):
        raise ValueError(f"{field} 不能为空集合或出现重复")
    return values


def compare_run(left, right, protocol, revisions, scored):
    """用途 校验同一故障种子、到达时钟和基础案件再回放两个方案。
    参数 left、right 为同种子两臂，protocol 为运行协议，revisions 为冻结材料，
    scored 为每臂实际评分快照的摘要集合，虚拟运行可传 None。
    返回值 两臂的配对回放和可选的真实时钟结果。
    """
    baseline, candidate = (indexed(arm["jobs"], "id") for arm in (left, right))
    if baseline.keys() != candidate.keys():
        raise ValueError("A/B 场景中的案件运行集合不一致")
    for identifier, row in baseline.items():
        identity = (row["caseId"], row["arrivalMs"], row["materialRevision"])
        other = candidate[identifier]
        if identity != (other["caseId"], other["arrivalMs"], other["materialRevision"]):
            raise ValueError(f"同一案件的材料或到达时钟不一致：{identifier}")
        revision = revisions.get(row["caseId"])
        if any(integer(item["materialRevision"], "materialRevision") != revision
               for item in (row, other)):
            raise ValueError(f"运行案件未使用冻结材料版本：{identifier}")
    intervals = left.get("sharedSlowdowns", [])
    if right.get("sharedSlowdowns", []) != intervals:
        raise ValueError("两臂必须共享相同的供应商变慢时钟轨迹")
    if intervals and protocol["source"] != "hand_authored":
        raise ValueError("真实采集已经包含响应耗时，不能叠加虚拟服务变慢时窗")
    policy = protocol.get("dispatchPolicy", "fifo_eligible")
    replayed = tuple(replay_jobs(arm.values(), protocol["capacity"], intervals, policy=policy)
                     for arm in (baseline, candidate))
    if protocol["source"] == "hand_authored":
        return replayed, None
    observations = (None, None) if scored is None else scored
    measured = tuple(observed_clock(arm, replay, evidence) for arm, replay, evidence in
                     zip((baseline, candidate), replayed, observations))
    return replayed, measured


def observed_clock(captures, replayed, scored=None):
    """用途 保留真实采集终点及全局等待，与重算结果分别出具。
    参数 captures 为归一的真实采集案件，replayed 为离散事件重放，scored 为已评分摘要。
    返回值 替换为真实观测时钟后的逐案结果，缺时钟抛出 ValueError。
    """
    measured, shared_slots = {}, []
    for identifier, capture in captures.items():
        row = dict(replayed[identifier])
        if row["terminal"] == "stable":
            nonempty(row["resultIdentity"], "resultIdentity")
        if scored is not None:
            row["scoredSnapshotMatches"] = (row["resultIdentity"] == scored.get(row["caseId"])
                                            if row["terminal"] == "stable" else None)
        row["wallMs"] = integer(capture.get("observedWallMs"), "observedWallMs")
        row["globalWaitMs"] = integer(capture.get("observedGlobalWaitMs"), "observedGlobalWaitMs")
        work = observed_work(capture, row["wallMs"])
        job_slots = [interval for intervals in work.values() for interval in intervals]
        row["concurrentDuplicateDispatches"] = concurrent_duplicates(work)
        row["peakJobSlots"] = peak_overlap(job_slots)
        shared_slots.extend(job_slots)
        cross = integer(capture.get("observedCrossMaterialMs"), "observedCrossMaterialMs")
        row["stages"] = dict(row["stages"], grade=dict(row["stages"].get("grade", {}),
                                                      wallMs=cross))
        measured[identifier] = row
    shared_peak = peak_overlap(shared_slots)
    for row in measured.values():
        row["peakSharedSlots"] = shared_peak
    return measured


def observed_work(capture, elapsed):
    """用途 按实际名额归还计算在途重叠，独立于虚拟调度。
    参数 capture 为观测运行及实发请求，elapsed 为观察到终止或截止的毫秒数。
    返回值 精确工作身份到实测名额占用时窗，越界或缺测抛出 ValueError。
    """
    work = defaultdict(list)
    arrival = capture["arrivalMs"]
    for node in capture["nodes"]:
        if node["kind"] != "model":
            continue
        start = integer(node.get("observedSlotStartMs"), "observedSlotStartMs", arrival)
        end = integer(node.get("observedSlotEndMs"), "observedSlotEndMs", start)
        if end - start < node["httpMs"]:
            raise ValueError("观测占位时长不能短于同一次 HTTP 的耗时")
        if end > arrival + elapsed:
            raise ValueError("观测名额结束时间超过该案终点或观察截止")
        work[node.get("workIdentity", node["taskId"])].append((start, end))
    return work


def compare_scenario(baseline, candidate, protocol, revisions, *, scored=None):
    """用途 重放多个独立种子的负载并出具虚拟时钟和真实时钟报告。
    参数 baseline、candidate 为同一场景的两臂，protocol、revisions 为协议和材料版本，
    scored 为已评分摘要，虚拟运行可省略。
    返回值 该场景的两种时钟指标、门槛和关键路径代表样本。
    """
    arms = [indexed(arm["runs"], "seed") for arm in (baseline, candidate)]
    if arms[0].keys() != arms[1].keys():
        raise ValueError("A/B 场景使用的故障和到达种子不一致")
    replayed, measured = ({}, {}), ({}, {})
    source = protocol["source"]
    for seed, left in arms[0].items():
        integer(seed, "faultSeed")
        replay, observed = compare_run(left, arms[1][seed], protocol, revisions, scored)
        for index in range(2):
            replayed[index].update({f"{seed}:{key}": value for key, value in replay[index].items()})
            if observed:
                measured[index].update({f"{seed}:{key}": value for key, value in observed[index].items()})
    targets = set(protocol["targetCases"])
    sampling = {"bootstrap": protocol["bootstrapSamples"], "seed": protocol["bootstrapSeed"]}
    report = performance_report(*replayed, targets, **sampling)
    examples = sorted(key for key, row in replayed[0].items() if row["caseId"] in targets)
    if examples:
        path_case = examples[0]
        report["exampleCriticalPath"] = {
            "job": path_case, "baseline": replayed[0][path_case], "candidate": replayed[1][path_case]}
    report["seeds"] = sorted(arms[0])
    report["loadEvidence"] = len(arms[0]) >= 2 and report["jobsPerArm"] >= 1000
    if source != "hand_authored":
        report["observedClockComparison"] = observed_report(*measured, targets, sampling)
    return report



def observed_report(baseline, candidate, targets, sampling):
    """用途 输出实际采集的时钟和用量门槛，不附带重算的队列及阶段统计。
    参数 baseline、candidate 为真实观测结果，targets 为目标样本，
    sampling 为注册重采样配置。
    返回值 仅含已观测时钟字段的性能和归因报告。
    """
    report = performance_report(baseline, candidate, targets, **sampling)
    for role in ("baseline", "candidate"):
        row = report[role]
        for field in ("jobWaitMs", "firstQueueMs", "resumeQueueMs", "httpUnionMs",
                      "dependencyCriticalMs", "queueByReason"):
            row.pop(field)
        row["totalsMs"] = {name: row["totalsMs"][name] for name in ("httpWorkMs", "globalWaitMs")}
        row["stages"] = {"grade": {"wallMs": row["stages"]["grade"]["wallMs"]}}
    return report


def registration_coverage(gold, families):
    """用途 核对质量样本族及从真实规则清单冻结的原子子项覆盖。
    参数 gold 为冻结标注和协议，families 为按样本族实际计数。
    返回值 完整样本族和已登记规则子项的覆盖门槛。
    """
    names = gold["protocol"].get("requiredRuleSubchecks", [])
    if not isinstance(names, list):
        raise ValueError("requiredRuleSubchecks 需提供登记的规则和子项二元组列表")
    for pair in names:
        if not isinstance(pair, list) or len(pair) != 2:
            raise ValueError("每条登记规则子项必须给出规则与子项编号")
        for name in pair:
            nonempty(name, "requiredRuleSubchecks")
    required = set(map(tuple, names))
    actual = {(key[1], key[2]) for key in subcheck_records(case_index(gold), observed=False)}
    return {"familyCoverage": all(families[name] >= 10 for name in REQUIRED_FAMILIES),
            "registeredRuleSubcheckCoverage": bool(required) and required <= actual}


def compare_audit_ab(gold, baseline, candidate):
    """用途 使用同一冻结金标和运行方案计算分别独立的 A、B 准入结果。
    参数 gold 为金标及运行协议，baseline 为基线采集，candidate 为候选采集。
    返回值 标明来源的质量与性能门槛、参考关键路径以及待验证项。
    """
    protocol = gold["protocol"]
    for key in ("parserVersion", "budgetVersion", "terminalEvent", "optimization"):
        nonempty(protocol.get(key), key)
    integer(protocol.get("capacity"), "capacity", 1)
    integer(protocol.get("bootstrapSamples"), "bootstrapSamples", 1)
    integer(protocol.get("bootstrapSeed"), "bootstrapSeed")
    if protocol.get("caseConcurrency") != 2:
        raise ValueError("该项 A/B 回放必须使用单案双并发")
    quality = {"baseline": verify_arm(gold, baseline, enabled=False),
               "candidate": verify_arm(gold, candidate, enabled=True)}
    arms = [indexed(arm["scenarios"], "id") for arm in (baseline, candidate)]
    if arms[0].keys() != arms[1].keys():
        raise ValueError("A/B 负载场景集合不一致")
    revisions = {key: row["materialRevision"] for key, row in case_index(gold).items()}
    targets = protocol.get("targetCases")
    if not isinstance(targets, list) or not targets or set(targets) - revisions.keys():
        raise ValueError("需预先登记标注集内的目标案件")
    source = protocol["source"]
    rule_plan, scored = {}, None
    if source != "hand_authored":
        rule_plan, scored = capture_evidence(gold, baseline, candidate, revisions)
    scenarios = {key: compare_scenario(left, arms[1][key], protocol, revisions, scored=scored)
                 for key, left in arms[0].items()}
    families = Counter(row.get("family", "unclassified") for row in case_index(gold).values())
    performance = [check for scene in scenarios.values()
                   for check in scene.get("observedClockComparison", scene)["checks"].values()]
    checks = {"quality": all(all(arm["checks"].values()) for arm in quality.values()),
              "performance": False if False in performance else (None if None in performance else True),
              "fullLoadCoverage": REQUIRED_LOADS <= scenarios.keys()
              and all(scenarios[key]["loadEvidence"] for key in REQUIRED_LOADS)}
    checks.update(registration_coverage(gold, families))
    if rule_plan:
        checks.update({key: rule_plan[key]
                       for key in ("officialRuleCoverage", "independentSubcheckPlanCoverage")})
    token_source = {"hand_authored": "scripted_estimates", "go_loopback": "loopback_reported",
                    "provider": "provider_reported"}[source]
    report = {"evidenceSource": source, "evidenceDescription": PROVENANCE[source], "protocol": protocol,
              "tokenSource": token_source,
              "quality": quality, "scenarios": scenarios, "fixtureFamilies": dict(families),
              "checks": checks, "releaseGatePassed": source == "provider" and all(checks.values())}
    if rule_plan:
        report["rulePlan"] = rule_plan
    return report


def capture_evidence(gold, baseline, candidate, revisions):
    """用途 把真实采集的评分证据与独立规则计划和稳定运行身份关联。
    参数 gold 为冻结标注，baseline、candidate 为各臂结果，revisions 为冻结材料版本。
    返回值 权威规则与计划缺口报告，以及各臂应当产生的已评分业务摘要。
    """
    arms = {"baseline": baseline, "candidate": candidate}
    report = official_rule_report(gold, arms)
    report.update(planned_subcheck_report(gold))
    scored = tuple({row["id"]: scored_snapshot_identity(row, revisions[row["id"]])
                    for row in arm["cases"]} for arm in arms.values())
    return report, scored
