"""核对离线质量采集的权威规则、独立计划与实际评分结果。"""

import argparse
from collections import Counter, defaultdict
from hashlib import sha256
import json
from pathlib import Path

from filing_audit_eval import (SUBCHECK_STATUSES, case_index, defect_key, normalize_api_case,
                               precise_evidence_set, subcheck_records)
from filing_audit_replay import integer, nonempty


MATCH_FIELDS = ("status", "subject", "applicability", "businessStatus",
                "technicalStatus", "pair", "pendingReason")
CATALOG = Path(__file__).with_name("filing_audit_rule_catalog.json")


def stable_json(value):
    """用途 将同一评分语义编码为可复算的 JSON 字节。
    参数 value 为排除易变采集元数据后的 JSON 可序列化对象。
    返回值 UTF-8 编码的确定性 JSON。
    """
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode()


def rule_states(case, *, label=False):
    """用途 从正式规则的独立标签或实际覆盖回执提取唯一执行状态。
    参数 case 为案件数据，label 表示读取黄金标注而非覆盖回执。
    返回值 规则标识到状态的映射，重复或无效回执不能作为评测依据。
    """
    rows = (case if label else case.get("coverage") or {}).get("ruleExecutions", [])
    if not isinstance(rows, list):
        raise ValueError("ruleExecutions 必须是正式规则逐条状态列表")
    result = {}
    for row in rows:
        rule = nonempty(row.get("ruleId"), "ruleId")
        status = row.get("status")
        if status not in SUBCHECK_STATUSES or rule in result:
            raise ValueError(f"规则状态不受支持或重复：{rule}")
        result[rule] = status
    return result


def scored_snapshot_identity(case, revision):
    """用途 对本次实际评分所用的自动缺陷、规则、子项和原件定位计算身份。
    参数 case 为脱敏业务结果，revision 为经评估器核实的材料版本。
    返回值 带协议前缀的 SHA-256，不含人工处置、引用原文和运行时钟。
    """
    normalized = normalize_api_case(case)[0] if "issuePages" in case else case
    rows = normalized.get("automated", [])
    defects = sorted(defect_key(row) for row in rows if row.get("status") == "confirmed")
    outcomes = Counter(row["status"] for row in rows)
    coverage = case.get("coverage") or {}
    subchecks = []
    for subcheck in coverage.get("subchecks", []):
        values = {name: subcheck.get(name) for name in ("ruleId", "key", "scopeKey", *MATCH_FIELDS)}
        values["evidence"] = sorted(precise_evidence_set(subcheck.get("evidence", [])))
        subchecks.append(values)
    gap_fields = ("attachmentId", "scopeId", "location", "reason", "visualRecheck")
    gaps = [{field: row.get(field) for field in gap_fields} for row in coverage.get("gaps", [])]
    payload = {"id": case["id"], "materialRevision": revision,
               "coverageStatus": coverage.get("status"), "coverageGaps": sorted(gaps, key=stable_json),
               "automatedAvailable": "automated" in normalized,
               "unscorable": normalized.get("automatedUnscorable", 0),
               "defects": defects, "automaticOutcomes": dict(outcomes),
               "rules": rule_states(case), "subchecks": sorted(subchecks, key=stable_json)}
    return "audit-score-v1:" + sha256(stable_json(payload)).hexdigest()


def official_rule_report(gold, observed_sets):
    """用途 以从 Go 权威目录生成的规则全集检查两臂逐案状态。
    参数 gold 为冻结标注，observed_sets 为基线和候选各自的业务观测。
    返回值 有效规则全集及缺漏、状态差异，调用方不能通过缩小登记逃掉正式规则。
    """
    catalogue = set(json.loads(CATALOG.read_text(encoding="utf-8"))["ruleIds"])
    labels = case_index(gold)
    missing_gold, unexpected_gold, arm_differences = {}, {}, {}
    for identifier, case in labels.items():
        expected = rule_states(case, label=True)
        if catalogue - expected.keys():
            missing_gold[identifier] = sorted(catalogue - expected.keys())
        if expected.keys() - catalogue:
            unexpected_gold[identifier] = sorted(expected.keys() - catalogue)
    for arm, source in observed_sets.items():
        actual = case_index(source)
        differences = {}
        for identifier, case in labels.items():
            states = rule_states(actual[identifier])
            expected = rule_states(case, label=True)
            wrong = sorted(rule for rule in catalogue & states.keys() & expected.keys()
                           if states[rule] != expected[rule])
            missing, unexpected = sorted(catalogue - states.keys()), sorted(states.keys() - catalogue)
            if wrong or missing or unexpected:
                differences[identifier] = {"missing": missing, "unexpected": unexpected, "different": wrong}
        arm_differences[arm] = differences
    return {"officialRuleIds": sorted(catalogue), "missingGoldRules": missing_gold,
            "unexpectedGoldRules": unexpected_gold, "observedRuleDifferences": arm_differences,
            "officialRuleCoverage": not missing_gold and not unexpected_gold
            and not any(arm_differences.values())}


def planned_subcheck_report(gold):
    """用途 用独立 Go 计划核对金标是否覆盖每案应审原子子项。
    参数 gold 为冻结标注，coveragePlan 来自该批材料的独立规划。
    返回值 缺失计划、版本不匹配和金标范围缺漏的可定位报告。
    """
    plan = gold.get("coveragePlan")
    if plan is None:
        return {"independentSubcheckPlanCoverage": False, "coveragePlanMissing": True,
                "missingPlannedSubchecks": []}
    if plan.get("source") != "go_audit_planner" or plan.get("ruleVersion") != gold["metadata"]["ruleVersion"]:
        raise ValueError("独立子项计划必须使用冻结 Go 规则版本")
    cases, plans = case_index(gold), case_index(plan)
    if cases.keys() != plans.keys():
        raise ValueError("独立子项计划必须覆盖同一组冻结案件")
    actual = defaultdict(lambda: defaultdict(set))
    for case_id, rule, key, scope in subcheck_records(cases, observed=False):
        actual[case_id][rule, key].add(scope)
    missing, total = [], 0
    for identifier, row in plans.items():
        if integer(row.get("materialRevision"), "materialRevision") != cases[identifier]["materialRevision"]:
            raise ValueError(f"独立子项计划的材料版本不一致：{identifier}")
        planned = row.get("subchecks")
        if not isinstance(planned, list):
            raise ValueError("独立子项计划的 subchecks 必须是列表")
        total += len(planned)
        missing.extend(missing_planned_subchecks(identifier, planned, actual[identifier]))
    return {"independentSubcheckPlanCoverage": total > 0 and not missing, "coveragePlanMissing": False,
            "plannedSubchecks": total, "missingPlannedSubchecks": missing}


def missing_planned_subchecks(identifier, planned, actual):
    """用途 比对同案计划范围，独立登记的无范围项按各自数目保留。
    参数 identifier 为案件编号，planned 为 Go 计划，actual 为金标的子项到范围集合。
    返回值 缺失子项及范围。候选范围必须有不同的金标身份，不能借用已明确的范围。
    """
    scoped, unscoped = defaultdict(set), Counter()
    for row in planned:
        pair = nonempty(row.get("ruleId"), "ruleId"), nonempty(row.get("key"), "key")
        scope = row.get("scopeKey", "")
        if scope != "":
            nonempty(scope, "scopeKey")
            if scope in scoped[pair]:
                raise ValueError(f"独立子项计划重复登记具体范围：{identifier}/{pair}")
            scoped[pair].add(scope)
        else:
            unscoped[pair] += 1
    missing = []
    for rule, key in sorted(scoped.keys() | unscoped.keys()):
        pair = (rule, key)
        observed = actual.get(pair, set())
        annotation = {"caseId": identifier, "ruleId": rule, "key": key}
        missing.extend(dict(annotation, scopeKey=scope) for scope in sorted(scoped[pair] - observed))
        shortage = unscoped[pair] - len(observed - scoped[pair])
        if shortage > 0:
            missing.append(dict(annotation, scopeKey="", missingCount=shortage))
    return missing


def main():
    """用途 对每次真实落库的归一快照计算稳定结果摘要，供离线运行引用。
    参数 无。命令行接收包含 cases 的本地 JSON 文件。
    返回值 无。向标准输出写入基础样本到结果摘要的映射。
    """
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("snapshot", type=Path)
    args = parser.parse_args()
    try:
        source = json.loads(args.snapshot.read_text(encoding="utf-8"))
        identities = {
            key: scored_snapshot_identity(row, integer(row.get("materialRevision"), "materialRevision"))
            for key, row in case_index(source).items()
        }
    except (OSError, TypeError, ValueError, KeyError) as error:
        parser.error(str(error))
    print(json.dumps(identities, ensure_ascii=False, indent=2, sort_keys=True))


if __name__ == "__main__":
    main()
