"""使用脱敏标注评价备案审核质量，或比较三种已采集的审核方案。"""

import argparse
import json
from collections import Counter
from math import ceil
from pathlib import Path, PureWindowsPath
from statistics import median


KEY_FIELDS = ("ruleId", "subject", "field", "attachmentId", "location")
SUBCHECK_FIELDS = ("caseId", "ruleId", "key", "scopeKey")
SUBCHECK_STATUSES = ("checked", "issue_found", "not_applicable",
                     "insufficient_evidence", "execution_failed")

REPLAY_VERSIONS = ("datasetVersion", "ruleVersion", "modelVersion")
REPLAY_VARIANTS = {"original": "原流程", "routing": "分流", "routingWithFallback": "分流加兜底"}
REPLAY_METRICS = ("manualReviewItems", "modelRequests", "visualRequests", "totalTokens", "wallClockMs")


def case_index(data):
    """用途 按样本编号索引一份标注或结果并拒绝重复编号。
    参数 data 为带 cases 列表的输入对象。
    返回值 样本编号到样本记录的映射，格式不符时抛出 ValueError。
    """
    cases = {}
    for case in data["cases"]:
        identifier = case["id"]
        if not isinstance(identifier, str) or not identifier.strip() or identifier in cases:
            raise ValueError("样本编号必须非空且唯一")
        cases[identifier] = case
    return cases


def defect_key(record):
    """用途 用业务字段和规范化原件位置标识独立缺陷。
    参数 record 为脱敏后的标注或逐条结果，ZIP 成员使用 memberPath。
    返回值 缺陷唯一键，必填定位信息不完整时抛出 ValueError。
    """
    values = tuple(record.get(name) for name in KEY_FIELDS)
    if any(not isinstance(value, str) or not value.strip() for value in values):
        raise ValueError("每条缺陷需要规则、对象、字段、附件和原件位置")
    member = record.get("memberPath", "")
    if not isinstance(member, str):
        raise ValueError("归档成员路径必须是字符串")
    return (*values, member)


def collect_issue_pages(pages):
    """用途 校验同一材料版本的完整问题分页并展开问题。
    参数 pages 为按请求 offset 排列并保留原响应字段的页列表。
    返回值 材料版本、快照可用性和全部问题。分页或标识不完整时抛出 ValueError。
    """
    if not isinstance(pages, list) or not pages:
        raise ValueError("issuePages 必须包含从 offset=0 开始的完整分页")
    revision, available = pages[0]["materialRevision"], pages[0]["available"]
    if type(revision) is not int or revision < 0 or type(available) is not bool:
        raise ValueError("问题页的材料版本或可用性无效")
    offset, issues = 0, {}
    for index, page in enumerate(pages):
        if type(page["offset"]) is not int or page["offset"] != offset:
            raise ValueError("问题分页的 offset 不连续")
        page_revision = page["materialRevision"]
        if (type(page_revision) is not int or page_revision != revision
                or page["available"] is not available):
            raise ValueError("问题分页的材料版本或可用性不一致")
        items = page["items"]
        if not isinstance(items, list):
            raise ValueError("问题页的 items 必须是列表")
        for item in items:
            key = item["issueId"]
            if not isinstance(key, str) or not key.strip() or key in issues:
                raise ValueError("问题分页包含无效或重复的问题编号")
            issues[key] = item
        offset += len(items)
        expected = offset if index + 1 < len(pages) else None
        next_offset = page.get("nextOffset")
        if next_offset != expected or expected is not None and (
            type(next_offset) is not int or not items
        ):
            raise ValueError("未按 nextOffset 收集完整的问题分页")
    return revision, available, issues


def evidence_anchor(evidence):
    """用途 从一条证据提取评分使用的附件、原件位置及 ZIP 成员路径。
    参数 evidence 为接口返回后已脱敏的证据字段。
    返回值 评分原件的三元组。直接上传附件的成员路径为空。
    """
    parent, separator, member = evidence.get("fileName", "").partition(" / ")
    member_path = member if separator and parent.lower().endswith(".zip") else ""
    return evidence.get("attachmentId", ""), evidence.get("location", ""), member_path


def valid_member_path(value):
    """用途 验证单独复核的归档成员路径位于归档内。
    参数 value 为评测采集人员提供的 ZIP 成员相对路径。
    返回值 路径可用时为真。排除盘符、反斜杠和回退路径。
    """
    return (isinstance(value, str) and "\\" not in value and "\x00" not in value
            and not PureWindowsPath(value).drive
            and all(part.strip() and part not in (".", "..") for part in value.split("/")))


def manual_zip_positions(issue):
    """用途 找到已确认的人工补录中只有外层文件名的归档引用。
    参数 issue 为完整问题及该问题的最新人工复核意见。
    返回值 可补充成员但不能变更附件或位置的原始证据集合。
    """
    if issue["source"] != "human" or issue.get("review", {}).get("decision") != "confirmed":
        return set()
    return {evidence_anchor(ref) for ref in issue.get("evidence", [])
            if ref.get("fileName", "").lower().endswith(".zip") and " / " not in ref["fileName"]}


def issue_candidate(issue, anchor):
    """用途 按已引用的唯一或指定证据将确认问题转换成评测记录。
    参数 issue 为一条原始问题，anchor 为可选的主证据或复核后的归档成员定位。
    返回值 可精确匹配的记录，定位或结构字段不完整时返回 None。
    """
    positions = {evidence_anchor(ref) for ref in issue.get("evidence", [])}
    positions = {point for point in positions if point[0] and point[1]}
    outer_zip = manual_zip_positions(issue) & positions
    if anchor is not None:
        point = anchor["attachmentId"], anchor["location"], anchor.get("memberPath", "")
        exact = point in positions
        reviewed_member = (anchor.get("memberPathVerified") is True and valid_member_path(point[2])
                           and (point[0], point[1], "") in outer_zip)
        if not exact and not reviewed_member:
            raise ValueError("指定的主证据不属于当前问题的原件引文")
    elif len(positions) == 1:
        point = next(iter(positions))
    else:
        return None
    if point in outer_zip:
        return None
    record = {field: issue.get(field) for field in KEY_FIELDS[:3]}
    record.update(zip((*KEY_FIELDS[3:], "memberPath"), point))
    if any(not isinstance(record[field], str) or not record[field].strip() for field in KEY_FIELDS):
        return None
    return dict(record, status="confirmed")


def issue_reviews(issues, anchors):
    """用途 在同一评测快照中拆出自动认定、人工确认与未闭合事项。
    参数 issues 为接口问题索引，anchors 为可选的逐条主证据定位。
    返回值 自动与人工评分记录、对应无法匹配数、未闭合事项和覆盖缺口数。
    """
    automated, final = [], []
    automated_unscorable = final_unscorable = undecided = coverage_gaps = 0
    for issue_id, issue in issues.items():
        status, decision = issue["status"], issue.get("review", {}).get("decision")
        coverage = issue["kind"] == "coverage"
        valid_decisions = ("checked", None) if coverage else ("confirmed", "dismissed", None)
        if status not in ("confirmed", "pending") or decision not in valid_decisions:
            raise ValueError("问题状态或人工意见不符合接口约定")
        undecided += decision is None
        coverage_gaps += coverage
        machine = issue["source"] != "human"
        if machine and (coverage or status == "pending"):
            automated.append({"status": "pending"})
        automatic_defect = machine and status == "confirmed" and not coverage
        if not automatic_defect and decision != "confirmed":
            continue
        record = issue_candidate(issue, anchors.get(issue_id))
        if automatic_defect:
            if record is None:
                automated_unscorable += 1
            else:
                automated.append(record)
        if decision == "confirmed":
            if record is None:
                final_unscorable += 1
            else:
                final.append(record)
    return automated, final, automated_unscorable, final_unscorable, undecided, coverage_gaps


def normalize_api_case(case):
    """用途 将脱敏问题分页转换为独立的自动和最终复核结果。
    参数 case 为携带完整 issuePages 和可选整案复核确认的样本结果。
    返回值 各阶段评分输入及流水线采集诊断。快照不可用时保留缺失状态。
    """
    if "automated" in case or "final" in case:
        raise ValueError("同一样本须使用 issuePages 或既有评分结果之一")
    revision, available, issues = collect_issue_pages(case["issuePages"])
    complete = case.get("reviewComplete", False)
    if type(complete) is not bool:
        raise ValueError("reviewComplete 必须明确为布尔值")
    anchors = case.get("issueAnchors", {})
    if not isinstance(anchors, dict) or anchors.keys() - issues.keys():
        raise ValueError("issueAnchors 须以快照中的问题编号索引")
    diagnostics = {"materialRevision": revision, "available": available, "reviewComplete": False}
    if not available:
        return {}, diagnostics
    automated, final, auto_unknown, final_unknown, undecided, gaps = issue_reviews(issues, anchors)
    result = {"automated": automated, "automatedUnscorable": auto_unknown}
    diagnostics.update(coverageGaps=gaps, openReviewItems=undecided,
                       reviewComplete=complete and undecided == 0)
    if diagnostics["reviewComplete"]:
        result.update(final=final, finalUnscorable=final_unknown)
    return result, diagnostics


def stage_counts(labels, results, stage):
    """用途 按一个审核阶段统计独立缺陷并保留误报及漏判定位。
    参数 labels、results 为已索引的标注和结果，stage 为自动或最终阶段。
    返回值 缺陷级匹配明细、比例及样本覆盖情况。
    """
    matched, missed, false_positives, missing_cases = [], [], [], []
    clean_cases, false_positive_cases, duplicates, pending, unscorable = 0, 0, 0, 0, 0
    for case_id, gold in labels.items():
        result = results.get(case_id, {})
        if stage not in result:
            missing_cases.append(case_id)
        unscorable += result.get(stage + "Unscorable", 0)
        candidates = Counter()
        for record in result.get(stage, []):
            status = record["status"]
            if status == "confirmed":
                candidates[defect_key(record)] += 1
            elif status == "pending":
                pending += 1
            elif status != "dismissed":
                raise ValueError("结果状态必须是 confirmed、pending 或 dismissed")
        duplicates += sum(count - 1 for count in candidates.values())
        reported = set(candidates)
        matched.extend(case_details(case_id, gold & reported))
        missed.extend(case_details(case_id, gold - reported))
        false_positives.extend(case_details(case_id, reported - gold))
        if not gold:
            clean_cases += 1
            false_positive_cases += bool(reported)
    return {
        "matched": len(matched), "missed": len(missed), "falsePositives": len(false_positives),
        "recall": ratio(len(matched), len(matched) + len(missed)),
        "precision": None if unscorable else ratio(len(matched), len(matched) + len(false_positives)),
        "cleanCaseFalsePositiveRate": None if unscorable else ratio(false_positive_cases, clean_cases),
        "duplicates": duplicates, "pending": pending, "unscorable": unscorable,
        "scoringComplete": not missing_cases and not unscorable, "missingCases": sorted(missing_cases),
        "missedDetails": missed, "falsePositiveDetails": false_positives,
        "byRule": counts_by_rule(matched, missed, false_positives),
    }


def ratio(numerator, denominator):
    """用途 计算可观测比例，样本为空时保持未知。
    参数 numerator 和 denominator 分别为计数和样本规模。
    返回值 比例或 None。
    """
    return numerator / denominator if denominator else None


def case_details(case_id, keys):
    """用途 将缺陷键转成可追溯的明细。
    参数 case_id 为样本编号，keys 为独立缺陷键集合。
    返回值 按缺陷键排序的明细列表。
    """
    return [{"caseId": case_id, **dict(zip((*KEY_FIELDS, "memberPath"), key))}
            for key in sorted(keys)]


def counts_by_rule(matched, missed, false_positives):
    """用途 汇总各规则的命中、漏判和误报。
    参数 matched、missed、false_positives 为三类逐条明细。
    返回值 按审核规则编号组织的计数。
    """
    groups = {"matched": matched, "missed": missed, "falsePositives": false_positives}
    counts = {name: Counter(item["ruleId"] for item in items) for name, items in groups.items()}
    rules = set().union(*counts.values())
    return {rule: {name: tally[rule] for name, tally in counts.items()} for rule in sorted(rules)}


def counts_by_stratum(groups, labels, results, final_started):
    """用途 汇报同一评测集不同业务场景的命中和遗漏。
    参数 groups、labels、results 分别为场景样本、标注和评分输入，final_started 表示已有最终复核。
    返回值 各场景样本数和自动、最终复核阶段的简要指标。
    """
    summary = {}
    keys = ("matched", "missed", "falsePositives", "recall", "precision",
            "pending", "unscorable", "scoringComplete", "missingCases")
    for name, ids in sorted(groups.items()):
        selected = {case_id: labels[case_id] for case_id in sorted(ids)}
        auto = stage_counts(selected, results, "automated")
        final = stage_counts(selected, results, "final") if final_started else None
        summary[name] = {
            "cases": len(selected), "automated": {key: auto[key] for key in keys},
            "endToEnd": {key: final[key] for key in keys} if final is not None else None,
        }
    return summary


def subcheck_records(cases, *, observed):
    """用途 按样本、规则、子项和范围索引覆盖记录。
    参数 cases 为待评分样本，observed 表示从批次覆盖回执读取。
    返回值 子项身份到原始记录列表的映射，允许保留观测重复以便报告。
    """
    records = {}
    for case_id, case in cases.items():
        collection = case.get("coverage") if observed else case
        if collection is None:
            continue
        if not isinstance(collection, dict):
            raise ValueError("子项覆盖回执必须是对象")
        rows = collection.get("subchecks", [])
        if not isinstance(rows, list):
            raise ValueError("子项记录必须放在 subchecks 列表中")
        for row in rows:
            if not isinstance(row, dict):
                raise ValueError("子项记录必须是对象")
            if observed and row.get("scopeKey") in (None, ""):
                continue
            identity = (case_id, *(row.get(name) for name in SUBCHECK_FIELDS[1:]))
            if any(not isinstance(value, str) or not value.strip() for value in identity):
                raise ValueError("子项必须有明确规则、子项键和范围键")
            if observed and row.get("status") not in SUBCHECK_STATUSES:
                raise ValueError("观测子项状态不符合审核接口约定")
            if not observed and identity in records:
                raise ValueError("标注集中同一子项范围必须只出现一次")
            records.setdefault(identity, []).append(row)
    return records


def subcheck_details(keys):
    """用途 将子项身份变为报表中可定位的明细。
    参数 keys 为样本、规则、子项和范围的身份键集合。
    返回值 按身份排序的明细，不包含原文引用。
    """
    return [dict(zip(SUBCHECK_FIELDS, key)) for key in sorted(keys)]


def precise_evidence_anchor(ref):
    """用途 确定用于精确评分的脱敏原件位置及 Word 表格坐标。
    参数 ref 为黄金证据或已观测证据，保留归档成员及分册范围。
    返回值 精确位置键，原件位置缺失或类型不符时抛出 ValueError。
    """
    if not isinstance(ref, dict) or not isinstance(ref.get("fileName", ""), str):
        raise ValueError("证据必须是带有效文件名的对象")
    attachment, location, archive_member = evidence_anchor(ref)
    member = ref.get("memberPath", archive_member)
    scope, region = ref.get("scopeId", ""), ref.get("visualRegionId", "")
    if any(not isinstance(value, str) or not value.strip() for value in (attachment, location)):
        raise ValueError("精确证据缺少附件或原件位置")
    member_conflicts = archive_member and member != archive_member
    if (member != "" and not valid_member_path(member)) or member_conflicts:
        raise ValueError("精确证据的归档成员路径无效或与文件名不一致")
    if not isinstance(scope, str) or not isinstance(region, str):
        raise ValueError("证据材料范围和图像区域必须是字符串")

    word = ref.get("wordAnchor")
    if word is None:
        return attachment, location, member, scope, region, ()
    if not isinstance(word, dict):
        raise ValueError("Word 精确证据坐标必须是对象")
    coordinates = tuple(word.get(name, 0) for name in ("paragraph", "table", "row", "column"))
    if any(type(value) is not int or value < 0 for value in coordinates) or not coordinates[0]:
        raise ValueError("Word 精确证据缺少有效段落或表格坐标")
    cell = coordinates[1:]
    if any(cell) and not all(cell):
        raise ValueError("Word 单元格须同时标记表、行和列")
    return attachment, location, member, scope, region, coordinates


def precise_evidence_set(rows):
    """用途 将同一子项的全部证据合并为原件位置集合。
    参数 rows 为该子项未经提取或筛选的证据列表。
    返回值 原件位置集合，输入无效时抛出 ValueError。
    """
    if not isinstance(rows, list):
        raise ValueError("子项证据必须是列表")
    return {precise_evidence_anchor(row) for row in rows}


def subcheck_evidence_scores(expected, observed, recorded):
    """用途 衡量已标注的子项是否返回完整且精确的原件位置集合。
    参数 expected、observed 为标注及观测记录索引，recorded 为有唯一有效回执的身份集合。
    返回值 原件精确匹配数、分母、比例和诊断，未标注证据时返回 None。
    """
    matched, mismatched, missing = set(), set(), set()
    for key, (label,) in expected.items():
        if "evidence" not in label:
            continue
        gold = precise_evidence_set(label["evidence"])
        if not gold:
            raise ValueError("黄金证据若提供就必须包含可核对的原件位置")
        if key not in recorded:
            missing.add(key)
            continue
        try:
            actual = precise_evidence_set(observed[key][0].get("evidence", []))
        except ValueError:
            actual = set()
        (matched if gold == actual else mismatched).add(key)
    total = len(matched) + len(mismatched) + len(missing)
    if not total:
        return None
    return {"expected": total, "matched": len(matched), "rate": ratio(len(matched), total),
            "mismatched": subcheck_details(mismatched),
            "missingSubchecks": subcheck_details(missing)}


def subcheck_metrics(gold_cases, results):
    """用途 汇总可选的子项覆盖回执与原件精确匹配，保留历史报告协议。
    参数 gold_cases、results 分别为已索引的标注和未转换的观测样本。
    返回值 需追加到原报告的指标对象。
    """
    selected = {key: case for key, case in gold_cases.items() if "subchecks" in case}
    if not selected:
        return {}
    expected = subcheck_records(selected, observed=False)
    actual = subcheck_records({key: results.get(key, {}) for key in selected}, observed=True)
    duplicates = {key for key, entries in actual.items() if len(entries) > 1}
    recorded = (expected.keys() & actual.keys()) - duplicates
    counts = Counter(actual[key][0]["status"] for key in recorded)
    verified = counts["checked"] + counts["issue_found"]
    coverage = {"expected": len(expected), "recorded": len(recorded), "verified": verified,
                "recordedRate": ratio(len(recorded), len(expected)),
                "verifiedRate": ratio(verified, len(expected)),
                "byStatus": {status: counts[status] for status in SUBCHECK_STATUSES},
                "missing": subcheck_details(expected.keys() - actual.keys()),
                "duplicates": subcheck_details(duplicates),
                "unexpected": subcheck_details(actual.keys() - expected.keys())}
    evidence = subcheck_evidence_scores(expected, actual, recorded)
    report = {"subcheckCoverage": coverage}
    if evidence is not None:
        report["evidenceExactMatch"] = evidence
    return report


def evaluate(gold, observed):
    """用途 对同一份标注分别计算自动预审与最终复核的业绩。
    参数 gold 为标注集，observed 为逐样本结果，可带脱敏的版本元数据。
    返回值 两阶段评测结果及可选子项指标，无最终记录时端到端结果为 None。
    """
    labels, groups = {}, {}
    gold_cases = case_index(gold)
    for case_id, case in gold_cases.items():
        keys = [defect_key(record) for record in case["defects"]]
        if len(set(keys)) != len(keys):
            raise ValueError("标注集中同一缺陷必须只出现一次")
        labels[case_id] = set(keys)
        strata = case.get("strata", [])
        if not isinstance(strata, list) or any(not isinstance(name, str) or not name.strip() for name in strata):
            raise ValueError("样本 strata 必须是非空名称列表")
        for name in strata:
            groups.setdefault(name, set()).add(case_id)
    results = case_index(observed)
    if results.keys() - labels.keys():
        raise ValueError("结果集含未标注样本")
    subchecks = subcheck_metrics(gold_cases, results)
    issue_inputs = {}
    for case_id, case in results.items():
        if "issuePages" in case:
            results[case_id], issue_inputs[case_id] = normalize_api_case(case)
    final = None
    if any("final" in case for case in results.values()):
        final = stage_counts(labels, results, "final")
    report = {"cases": len(labels), "goldDefects": sum(map(len, labels.values())),
              "automated": stage_counts(labels, results, "automated"), "endToEnd": final,
              "metadata": observed.get("metadata", {})}
    if groups:
        report["byStratum"] = counts_by_stratum(groups, labels, results, final is not None)
    if issue_inputs:
        report["issuePageInputs"] = issue_inputs
    report.update(subchecks)
    return report


def replay_versions(data):
    """用途 提取可比较回放所需的冻结版本。
    参数 data 为标注集或一个方案的结果集。
    返回值 标注集、规则和模型的版本标识，缺少版本时抛出 ValueError。
    """
    if not isinstance(data, dict):
        raise ValueError("三方案比较的输入必须是 JSON 对象")
    metadata = data.get("metadata")
    if not isinstance(metadata, dict):
        raise ValueError("三方案比较必须提供 metadata 版本信息")
    versions = {name: metadata.get(name) for name in REPLAY_VERSIONS}
    for name, version in versions.items():
        if not isinstance(version, str) or not version.strip():
            raise ValueError(f"三方案比较缺少有效的 {name}")
    return versions


def replay_cases(data, revisions):
    """用途 验证结果集与冻结标注具有相同的完整样本集合。
    参数 data 为该方案结果集，revisions 为冻结样本编号与材料版本的映射。
    返回值 按编号索引的结果样本，缺少或额外包含样本时抛出 ValueError。
    """
    cases = case_index(data)
    if cases.keys() != revisions.keys():
        missing = sorted(revisions.keys() - cases.keys())
        extra = sorted(cases.keys() - revisions.keys())
        raise ValueError(f"样本集合与标注不一致，缺少 {missing}，额外包含 {extra}")
    for identifier, case in cases.items():
        for stage in ("automated", "final"):
            if stage in case and not isinstance(case[stage], list):
                raise ValueError(f"样本 {identifier} 的 {stage} 必须是列表")
    return cases


def check_replay_revisions(cases, revisions, page_inputs):
    """用途 校验每个回放结果及其问题分页使用冻结的材料版本。
    参数 cases 为回放结果，revisions 为冻结材料版本，page_inputs 为分页评分的诊断。
    返回值 无，版本缺失或不一致时抛出 ValueError。
    """
    for identifier, case in cases.items():
        page_revision = page_inputs.get(identifier, {}).get("materialRevision")
        revision = case.get("materialRevision", page_revision)
        if type(revision) is not int or revision != revisions[identifier]:
            raise ValueError(f"样本 {identifier} 的材料版本与标注不一致")
        if page_revision is not None and page_revision != revision:
            raise ValueError(f"样本 {identifier} 的材料版本与问题页不一致")


def replay_case_metrics(case):
    """用途 读取某案实际人工待核量、模型用量和整案耗时。
    参数 case 为回放结果，metrics 可缺失或提供逐项实测值。
    返回值 各项非负整数或 None，输入无效或计数矛盾时抛出 ValueError。
    """
    measured = case.get("metrics")
    if measured is None:
        measured = {}
    if not isinstance(measured, dict) or measured.keys() - set(REPLAY_METRICS):
        raise ValueError(f"样本 {case['id']} 的 metrics 包含无效字段")
    values = {name: measured.get(name) for name in REPLAY_METRICS}
    for name, value in values.items():
        if value is not None and (type(value) is not int or value < 0):
            raise ValueError(f"样本 {case['id']} 的 {name} 必须是非负整数或 null")
    total, visual = values["modelRequests"], values["visualRequests"]
    if total is not None and visual is not None and visual > total:
        raise ValueError(f"样本 {case['id']} 的视觉请求超过模型请求总量")
    return values


def replay_operations(cases):
    """用途 在完整且同口径的样本上汇总人工待核、请求、用量和整案耗时。
    参数 cases 为按编号索引的回放结果。
    返回值 按样本记录的实测值和汇总指标，整组缺数时保留相应指标未知。
    """
    per_case = {identifier: replay_case_metrics(case) for identifier, case in sorted(cases.items())}
    summary = {}
    for name in REPLAY_METRICS:
        missing = [identifier for identifier, values in per_case.items() if values[name] is None]
        values = [metrics[name] for metrics in per_case.values() if metrics[name] is not None]
        metric = {"missingCases": missing}
        if name == "wallClockMs":
            durations = sorted(values)
            metric["p50"] = None if missing else median(durations)
            metric["p95"] = None if missing else durations[ceil(0.95 * len(durations)) - 1]
        else:
            metric["total"] = None if missing else sum(values)
        summary[name] = metric
    return {"byCase": per_case, "metrics": summary}


def compare_replays(gold, original, routing, routing_with_fallback):
    """用途 在同一冻结标注及运行版本范围下比较三个离线回放结果。
    参数 gold 为标注集，其余参数分别为原流程、分流及分流加兜底的结果集。
    返回值 各方案的现有质量评分和实测指标，样本或版本不可比时抛出 ValueError。
    """
    versions = replay_versions(gold)
    revisions = {identifier: case.get("materialRevision")
                 for identifier, case in case_index(gold).items()}
    if not revisions:
        raise ValueError("三方案比较至少需要一个标注样本")
    for identifier, revision in revisions.items():
        if type(revision) is not int or revision < 0:
            raise ValueError(f"标注样本 {identifier} 缺少有效的材料版本")

    variants = {}
    observed_sets = (original, routing, routing_with_fallback)
    for (key, label), observed in zip(REPLAY_VARIANTS.items(), observed_sets):
        try:
            if replay_versions(observed) != versions:
                raise ValueError("标注集、规则或模型版本与冻结标注不一致")
            cases = replay_cases(observed, revisions)
            quality = evaluate(gold, observed)
            check_replay_revisions(cases, revisions, quality.get("issuePageInputs", {}))
            variants[key] = {"label": label, "quality": quality, "operations": replay_operations(cases)}
        except ValueError as error:
            raise ValueError(f"{label}：{error}") from error
    return {"comparisonVersions": versions, "sampleRevisions": revisions, "variants": variants}


def main():
    """用途 从本地 JSON 文件读取脱敏评测材料并输出 JSON 报告。
    参数 无，文件路径由命令行指定。
    返回值 无，输入不合法时以非零状态退出。
    """
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("gold", nargs="?", type=Path)
    parser.add_argument("observed", nargs="?", type=Path, help="单方案结果或比较的基线结果")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--compare", nargs=2, type=Path, metavar=("ROUTING", "ROUTING_WITH_FALLBACK"),
                      help="另提供分流及分流加兜底结果，计算三方案比较")
    mode.add_argument("--ab", type=Path, metavar="CANDIDATE",
                      help="提供候选方案的离线采集，比较同一金标和基线")
    mode.add_argument("--synthetic-ab", action="store_true", help="运行内置虚拟时钟负载")
    arguments = parser.parse_args()
    try:
        report = evaluation_report(arguments)
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.error(str(error))
    print(json.dumps(report, ensure_ascii=False, indent=2, sort_keys=True))


def evaluation_report(arguments):
    """用途 根据命令行模式选择既有评估或 A/B 评估。
    参数 arguments 为已解析且模式互斥的命令行参数。
    返回值 输出 JSON 报告，缺少必需输入时抛出 ValueError。
    """
    if arguments.synthetic_ab:
        if arguments.gold is not None or arguments.observed is not None:
            raise ValueError("内置合成验收自行生成冻结样本，不能同时提供文件")
        from filing_audit_ab import compare_audit_ab
        from filing_audit_synthetic import synthetic_inputs

        return compare_audit_ab(*synthetic_inputs())
    if arguments.gold is None or arguments.observed is None:
        raise ValueError("必须同时提供冻结标注和观测结果")
    extra = arguments.compare or ((arguments.ab,) if arguments.ab else ())
    paths = (arguments.gold, arguments.observed, *extra)
    gold, *observed = (json.loads(path.read_text(encoding="utf-8")) for path in paths)
    if arguments.compare:
        return compare_replays(gold, *observed)
    if arguments.ab:
        from filing_audit_ab import compare_audit_ab

        return compare_audit_ab(gold, *observed)
    return evaluate(gold, *observed)


if __name__ == "__main__":
    main()
