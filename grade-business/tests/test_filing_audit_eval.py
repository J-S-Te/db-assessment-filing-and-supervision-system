import copy
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from filing_audit_eval import compare_replays, evaluate


def defect(location, field="credit", subject="系统甲", status="confirmed"):
    """用途 构造无需敏感数据的缺陷或候选。
    参数 location、field、subject、status 分别为定位、字段、对象和结论。
    返回值 评测输入中的逐条记录。
    """
    return {"ruleId": "system_and_unit", "subject": subject, "field": field,
            "attachmentId": "fixture", "location": location, "status": status}


def api_issue(issue_id, location, status="confirmed", decision=None, source="deepseek"):
    """用途 生成逐条问题接口返回的脱敏模拟数据。
    参数 issue_id、location、status、decision、source 分别为问题、定位、机器状态、人工意见和来源。
    返回值 一条与接口字段一致的结果。
    """
    issue = {"issueId": issue_id, "ruleId": "system_and_unit", "subject": "系统甲",
             "field": "credit", "status": status, "kind": "defect", "source": source,
             "evidence": [{"attachmentId": "fixture", "fileName": "材料.docx",
                           "location": location}]}
    if decision is not None:
        issue["review"] = {"decision": decision}
    return issue


class FilingAuditEvaluationTest(unittest.TestCase):
    def test_duplicates_and_pending_do_not_inflate_recall(self):
        """用途 验证重复报告去重且条件待核实不计命中。
        参数 无。
        返回值 无。
        """
        first = defect("第 1 段")
        second = defect("第 2 段")
        report = evaluate({"cases": [{"id": "A", "defects": [first, second]}]}, {"cases": [
            {"id": "A", "automated": [first, first, defect("第 2 段", status="pending")],
             "final": [first, second]},
        ]})
        self.assertEqual(report["automated"]["matched"], 1)
        self.assertEqual(report["automated"]["missed"], 1)
        self.assertEqual(report["automated"]["duplicates"], 1)
        self.assertEqual(report["automated"]["pending"], 1)
        self.assertEqual(report["endToEnd"]["recall"], 1.0)

    def test_failed_and_clean_cases_stay_in_denominators(self):
        """用途 验证失败任务保留漏判且无缺陷备案件计入误报统计。
        参数 无。
        返回值 无。
        """
        report = evaluate({"cases": [{"id": "A", "defects": [defect("第 1 段")]},
                                     {"id": "B", "defects": []}]},
                          {"cases": [{"id": "B", "automated": [defect("第 2 段")]}]})
        self.assertEqual(report["automated"]["recall"], 0.0)
        self.assertEqual(report["automated"]["cleanCaseFalsePositiveRate"], 1.0)
        self.assertEqual(report["automated"]["falsePositives"], 1)
        self.assertEqual(report["automated"]["missingCases"], ["A"])
        self.assertIsNone(report["endToEnd"])

    def test_missing_final_case_keeps_its_defects_in_denominator(self):
        """用途 验证开始端到端计分后保留未完成复核的漏判。
        参数 无。
        返回值 无。
        """
        first = defect("第 1 段")
        second = defect("第 2 段")
        report = evaluate({"cases": [{"id": "A", "defects": [first]},
                                     {"id": "B", "defects": [second]}]},
                          {"cases": [{"id": "A", "final": [first]}]})
        self.assertEqual(report["endToEnd"]["recall"], 0.5)
        self.assertEqual(report["endToEnd"]["missingCases"], ["B"])

    def test_api_pages_score_automatic_and_review_separately(self):
        """用途 验证跨页结果可去重并区分机器识别与人工补录、驳回和核验。
        参数 无。
        返回值 无。
        """
        gold = {"cases": [{"id": "A", "defects": [defect("第 1 段"), defect("第 2 段")],
                          "strata": ["扫描件", "长报告"]}]}
        first = api_issue("one", "第 1 段", decision="confirmed")
        duplicate = api_issue("dup", "第 1 段", decision="confirmed")
        human = api_issue("human", "第 2 段", decision="confirmed", source="human")
        rejected = api_issue("bad", "第 3 段", decision="dismissed")
        gap = {"issueId": "coverage", "kind": "coverage", "source": "coverage",
               "status": "pending", "review": {"decision": "checked"}}
        pages = [{"offset": 0, "materialRevision": 7, "available": True,
                  "items": [first, duplicate], "nextOffset": 2},
                 {"offset": 2, "materialRevision": 7, "available": True,
                  "items": [human, rejected, gap]}]
        report = evaluate(gold, {"cases": [{"id": "A", "issuePages": pages, "reviewComplete": True}]})
        self.assertEqual(report["automated"]["recall"], 0.5)
        self.assertEqual(report["automated"]["duplicates"], 1)
        self.assertEqual(report["automated"]["falsePositives"], 1)
        self.assertEqual(report["endToEnd"]["recall"], 1.0)
        self.assertEqual(report["endToEnd"]["falsePositives"], 0)
        self.assertEqual(report["byStratum"]["扫描件"]["automated"]["missed"], 1)
        self.assertEqual(report["issuePageInputs"]["A"]["coverageGaps"], 1)

    def test_api_review_needs_explicit_completion_and_no_open_issues(self):
        """用途 验证缺少复核闭合说明或未处置覆盖缺口时保持端到端批次缺失。
        参数 无。
        返回值 无。
        """
        labels = {"cases": [{"id": "A", "defects": [defect("甲")]},
                            {"id": "B", "defects": [defect("乙")]},
                            {"id": "C", "defects": []}]}
        confirmed = api_issue("one", "甲", decision="confirmed")
        gap = {"issueId": "gap", "kind": "coverage", "source": "coverage", "status": "pending"}
        report = evaluate(labels, {"cases": [
            {"id": "A", "reviewComplete": True, "issuePages": [
                {"offset": 0, "materialRevision": 7, "available": True, "items": [confirmed, gap]}]},
            {"id": "B", "issuePages": [
                {"offset": 0, "materialRevision": 8, "available": True,
                 "items": [api_issue("two", "乙", decision="confirmed")]}]},
            {"id": "C", "reviewComplete": True, "issuePages": [
                {"offset": 0, "materialRevision": 9, "available": True, "items": []}]},
        ]})
        self.assertEqual(report["automated"]["recall"], 1.0)
        self.assertEqual(report["endToEnd"]["recall"], 0.0)
        self.assertEqual(report["endToEnd"]["missingCases"], ["A", "B"])
        self.assertFalse(report["issuePageInputs"]["A"]["reviewComplete"])

    def test_api_pages_reject_gaps_mixed_revisions_and_duplicate_ids(self):
        """用途 验证漏页、版本混用和重复抓取无法被误计为完整结果。
        参数 无。
        返回值 无。
        """
        gold = {"cases": [{"id": "A", "defects": []}]}
        row = api_issue("one", "正文")
        first = {"offset": 0, "materialRevision": 7, "available": True,
                 "items": [row], "nextOffset": 1}
        for pages in ([first],
                      [first, {"offset": 3, "materialRevision": 7, "available": True, "items": []}],
                      [first, {"offset": 1, "materialRevision": 8, "available": True, "items": []}],
                      [first, {"offset": 1, "materialRevision": 7, "available": True, "items": [row]}]):
            with self.subTest(pages=pages), self.assertRaises(ValueError):
                evaluate(gold, {"cases": [{"id": "A", "issuePages": pages}]})

    def test_api_zip_locations_and_unscorable_issues_stay_distinct(self):
        """用途 验证 ZIP 成员定位可靠且缺少结构的位置不抬高精确率。
        参数 无。
        返回值 无。
        """
        expected = dict(defect("第 1 段"), memberPath="目录/报告.docx")
        scored = api_issue("one", "第 1 段")
        scored["evidence"][0]["fileName"] = "材料.zip / 目录/报告.docx"
        scored["evidence"].append({"attachmentId": "other", "fileName": "备案表.docx",
                                   "location": "第 2 段"})
        incomplete = api_issue("two", "第 3 段")
        del incomplete["field"]
        labels = {"cases": [{"id": "A", "defects": [expected]}]}
        result = {"cases": [{"id": "A", "issuePages": [
            {"offset": 0, "materialRevision": 7, "available": True, "items": [scored, incomplete]}],
            "issueAnchors": {"one": {"attachmentId": "fixture", "location": "第 1 段",
                                    "memberPath": "目录/报告.docx"}}}]}
        report = evaluate(labels, result)
        self.assertEqual(report["automated"]["matched"], 1)
        self.assertEqual(report["automated"]["unscorable"], 1)
        self.assertIsNone(report["automated"]["precision"])
        self.assertIsNone(report["endToEnd"])

    def test_unavailable_issue_snapshot_is_missing_not_clean(self):
        """用途 验证旧批次未生成机器问题快照时明确标为缺失。
        参数 无。
        返回值 无。
        """
        labels = {"cases": [{"id": "A", "defects": [defect("正文")]}]}
        report = evaluate(labels, {"cases": [{"id": "A", "issuePages": [
            {"offset": 0, "materialRevision": 7, "available": False, "items": []}]}]})
        self.assertEqual(report["automated"]["missingCases"], ["A"])
        self.assertEqual(report["automated"]["missed"], 1)
        self.assertFalse(report["issuePageInputs"]["A"]["available"])

    def test_confirmed_manual_zip_defect_uses_reviewed_member_only(self):
        """用途 验证人工确认后可补充相同原件的归档成员定位。
        参数 无。
        返回值 无。
        """
        expected = dict(defect("第 1 段"), memberPath="目录/报告.docx")
        issue = api_issue("manual", "第 1 段", decision="confirmed", source="human")
        issue["evidence"][0]["fileName"] = "材料.zip"
        sample = {"id": "A", "reviewComplete": True, "issuePages": [
            {"offset": 0, "materialRevision": 7, "available": True, "items": [issue]}]}
        labels = {"cases": [{"id": "A", "defects": [expected]}]}
        unverified = evaluate(labels, {"cases": [sample]})
        self.assertEqual(unverified["endToEnd"]["unscorable"], 1)
        anchor = {"attachmentId": "fixture", "location": "第 1 段",
                  "memberPath": "目录/报告.docx", "memberPathVerified": True}
        sample["issueAnchors"] = {"manual": anchor}
        report = evaluate(labels, {"cases": [sample]})
        self.assertEqual(report["endToEnd"]["matched"], 1)
        self.assertEqual(report["automated"]["matched"], 0)

        invalid = ({"attachmentId": "其他附件"}, {"location": "其他段落"},
                   {"memberPath": "../报告.docx"}, {"memberPath": "C:/报告.docx"},
                   {"memberPathVerified": False})
        for changed in invalid:
            sample["issueAnchors"]["manual"] = dict(anchor, **changed)
            with self.subTest(changed=changed), self.assertRaises(ValueError):
                evaluate(labels, {"cases": [sample]})
        sample["issueAnchors"]["manual"] = anchor
        issue["source"] = "deepseek"
        with self.assertRaises(ValueError):
            evaluate(labels, {"cases": [sample]})

    def test_legacy_inputs_keep_existing_report_shape(self):
        """用途 验证旧版标注搭配含新版子项的观测仍沿用原报告。
        参数 无。
        返回值 无。
        """
        labels = {"cases": [{"id": "A", "defects": []}]}
        legacy = {"id": "A", "automated": []}
        observed = dict(legacy, coverage={"subchecks": [{
            "ruleId": "assets", "key": "count", "scopeKey": "report", "status": "checked",
        }]})
        self.assertEqual(evaluate(labels, {"cases": [observed]}),
                         evaluate(labels, {"cases": [legacy]}))
        self.assertNotIn("subcheckCoverage", evaluate(labels, {"cases": [legacy]}))

    def test_subcheck_coverage_counts_scopes_and_keeps_missing_in_denominator(self):
        """用途 验证分范围回执、缺失、重复和未核验状态分别计量。
        参数 无。
        返回值 无。
        """
        key = {"ruleId": "assets", "key": "count"}
        labels = {"cases": [
            {"id": "A", "defects": [], "subchecks": [
                dict(key, scopeKey=scope) for scope in ("one", "two", "three", "four")]},
            {"id": "B", "defects": [], "subchecks": [dict(key, scopeKey="one")]},
        ]}
        pages = [{"offset": 0, "materialRevision": 7, "available": True, "items": []}]
        report = evaluate(labels, {"cases": [
            {"id": "A", "issuePages": pages, "coverage": {"subchecks": [
                dict(key, scopeKey="one", status="checked"),
                dict(key, scopeKey="two", status="insufficient_evidence"),
                dict(key, scopeKey="three", status="checked"),
                dict(key, scopeKey="three", status="execution_failed"),
                dict(key, scopeKey="other", status="issue_found"),
                dict(key, status="checked"),
            ]}},
            {"id": "B", "automated": []},
        ]})
        coverage = report.get("subcheckCoverage", {})
        self.assertEqual(coverage.get("expected"), 5)
        self.assertEqual(coverage["recorded"], 2)
        self.assertEqual(coverage["verified"], 1)
        self.assertEqual(coverage["recordedRate"], 0.4)
        self.assertEqual(coverage["verifiedRate"], 0.2)
        self.assertEqual(coverage["byStatus"]["insufficient_evidence"], 1)
        self.assertEqual(coverage["missing"], [
            dict(key, caseId="A", scopeKey="four"), dict(key, caseId="B", scopeKey="one")])
        self.assertEqual(coverage["duplicates"], [dict(key, caseId="A", scopeKey="three")])
        self.assertEqual(coverage["unexpected"], [dict(key, caseId="A", scopeKey="other")])
        self.assertTrue(report["automated"]["scoringComplete"])

    def test_evidence_requires_all_original_locations_for_each_subcheck(self):
        """用途 验证双边证据集合须精确一致，Word 行列、归档成员和材料范围参与评分。
        参数 无。
        返回值 无。
        """
        key = {"ruleId": "classification_date", "key": "cross_date", "scopeKey": "both"}
        left = {"attachmentId": "a", "memberPath": "目录/备案.docx",
                "scopeId": "filing_form", "location": "第 3 段",
                "wordAnchor": {"paragraph": 3, "table": 2, "row": 1, "column": 2}}
        right = {"attachmentId": "b", "scopeId": "classification_report", "location": "第 9 段",
                 "wordAnchor": {"paragraph": 9}}
        actual_left = {**left, "fileName": "材料.zip / 目录/备案.docx", "quote": "不评分的正文"}
        del actual_left["memberPath"]
        labels = {"cases": [{"id": "A", "defects": [], "subchecks": [
            dict(key, evidence=[left, right])]}]}
        right_result = dict(right, fileName="报告.docx")
        cases = (
            ([right_result, actual_left, right_result], 1),
            ([actual_left], 0),
            ([actual_left, right_result, {**right_result, "location": "第 10 段"}], 0),
            ([{**actual_left, "scopeId": "classification_report"}, right_result], 0),
            ([{**actual_left, "wordAnchor": {**left["wordAnchor"], "column": 3}}, right_result], 0),
            ([{**actual_left, "wordAnchor": None}, right_result], 0),
            ([{**actual_left, "fileName": "材料.zip / 目录/其他.docx"}, right_result], 0),
        )
        for evidence, matching in cases:
            with self.subTest(evidence=evidence):
                report = evaluate(labels, {"cases": [{"id": "A", "automated": [],
                    "coverage": {"subchecks": [dict(key, status="checked", evidence=evidence)]}}]})
                scores = report.get("evidenceExactMatch", {})
                self.assertEqual(scores.get("expected"), 1)
                self.assertEqual(scores["matched"], matching)
                self.assertEqual(scores["rate"], matching)
        missing = evaluate(labels, {"cases": []}).get("evidenceExactMatch", {})
        self.assertEqual(missing.get("missingSubchecks"), [dict(key, caseId="A")])

    def test_gold_subcheck_identities_and_evidence_must_be_complete(self):
        """用途 验证无范围或重复的新版黄金标注，以及没有原件位置的黄金证据均被拒绝。
        参数 无。
        返回值 无。
        """
        key = {"ruleId": "assets", "key": "count", "scopeKey": "report"}
        partial_table = {"attachmentId": "a", "location": "第 3 段",
                         "wordAnchor": {"paragraph": 3, "table": 2, "row": 1}}
        samples = ([dict(key, scopeKey="")], [dict(key, evidence=[{"attachmentId": "a"}])],
                   [dict(key, evidence=[partial_table])], [key, key])
        for rows in samples:
            labels = {"cases": [{"id": "A", "defects": [], "subchecks": rows}]}
            with self.subTest(rows=rows), self.assertRaises(ValueError):
                evaluate(labels, {"cases": []})



def replay_fixture():
    """用途 生成共享冻结标注、两种结果格式和三套方案的合成回放。
    参数 无。
    返回值 标注、原流程、分流、分流加兜底的输入对象。
    """
    versions = {"datasetVersion": "fixture-1", "ruleVersion": "rule-1", "modelVersion": "model-1"}
    anchor = {"attachmentId": "fixture", "location": "第 1 段"}
    subcheck = {"ruleId": "system_and_unit", "key": "credit", "scopeKey": "fixture"}
    first = dict(id="A", materialRevision=7, defects=[defect("第 1 段")],
                 subchecks=[dict(subcheck, evidence=[anchor])])
    gold = {"metadata": versions, "cases": [first, dict(id="B", materialRevision=9, defects=[])]}

    issue = api_issue("correct", "第 1 段", decision="confirmed")
    case_a = {"id": "A", "issuePages": [
        {"offset": 0, "materialRevision": 7, "available": True, "items": [issue]}],
        "reviewComplete": True, "coverage": {"subchecks": [
            dict(subcheck, status="issue_found", evidence=[anchor])]},
        "metrics": {"manualReviewItems": 2, "modelRequests": 4, "visualRequests": 1,
                    "totalTokens": 500, "wallClockMs": 100}}
    case_b = {"id": "B", "materialRevision": 9, "automated": [defect("第 2 段")], "final": [],
              "metrics": {"manualReviewItems": 0, "modelRequests": 1, "visualRequests": 0,
                          "totalTokens": 10, "wallClockMs": 300}}
    original = {"metadata": dict(versions, implementationVersion="original"), "cases": [case_b, case_a]}
    routing = copy.deepcopy(original)
    routing["metadata"]["implementationVersion"] = "routing"
    routing["cases"][1]["issuePages"][0]["items"] = []
    routed_fallback = copy.deepcopy(original)
    routed_fallback["metadata"]["implementationVersion"] = "routingWithFallback"
    return gold, original, routing, routed_fallback


class FilingAuditReplayComparisonTest(unittest.TestCase):
    def test_compare_cli_scores_shared_samples_and_aggregates_whole_case_metrics(self):
        """用途 验证命令行比较保留误报、漏报、精确率、定位和整案效率。
        参数 无。
        返回值 无。
        """
        with tempfile.TemporaryDirectory() as temp:
            paths = []
            for index, value in enumerate(replay_fixture()):
                path = Path(temp) / f"{index}.json"
                path.write_text(json.dumps(value), encoding="utf-8")
                paths.append(path)
            script = Path(__file__).with_name("filing_audit_eval.py")
            completed = subprocess.run(
                [sys.executable, script, *paths[:2], "--compare", *paths[2:]],
                capture_output=True, text=True, check=False,
            )
            legacy = subprocess.run([sys.executable, script, *paths[:2]],
                                    capture_output=True, text=True, check=False)
        self.assertEqual(completed.returncode, 0, completed.stderr)
        self.assertEqual(legacy.returncode, 0, legacy.stderr)
        report = json.loads(completed.stdout)
        self.assertEqual(report["sampleRevisions"], {"A": 7, "B": 9})
        variants = report["variants"]
        self.assertEqual({value["label"] for value in variants.values()},
                         {"原流程", "分流", "分流加兜底"})
        original = variants["original"]
        self.assertEqual(json.loads(legacy.stdout), original["quality"])
        self.assertEqual(original["quality"]["automated"]["precision"], 0.5)
        self.assertEqual(original["quality"]["automated"]["falsePositiveDetails"][0]["caseId"], "B")
        self.assertEqual(original["quality"]["endToEnd"]["falsePositives"], 0)
        self.assertEqual(original["quality"]["evidenceExactMatch"]["rate"], 1)
        self.assertEqual(variants["routing"]["quality"]["automated"]["missedDetails"][0]["location"],
                         "第 1 段")
        self.assertEqual(variants["routingWithFallback"]["quality"]["automated"]["recall"], 1)
        self.assertEqual(original["operations"]["byCase"]["B"]["visualRequests"], 0)
        metrics = original["operations"]["metrics"]
        self.assertEqual(metrics["manualReviewItems"]["total"], 2)
        self.assertEqual(metrics["modelRequests"]["total"], 5)
        self.assertEqual(metrics["visualRequests"]["total"], 1)
        self.assertEqual(metrics["totalTokens"]["total"], 510)
        self.assertEqual(metrics["wallClockMs"], {"p50": 200, "p95": 300, "missingCases": []})


    def test_missing_metrics_leave_whole_cohort_aggregates_unknown(self):
        """用途 验证未采集的实测值及其整组汇总保持未知，实测零仍有效。
        参数 无。
        返回值 无。
        """
        gold, original, routing, routed_fallback = replay_fixture()
        routing["cases"][0]["metrics"] = {"manualReviewItems": 0, "totalTokens": None}
        del routed_fallback["cases"][0]["metrics"]
        report = compare_replays(gold, original, routing, routed_fallback)
        routed = report["variants"]["routing"]["operations"]
        fallback = report["variants"]["routingWithFallback"]["operations"]
        self.assertEqual(routed["byCase"]["B"]["manualReviewItems"], 0)
        self.assertEqual(routed["metrics"]["manualReviewItems"], {"total": 2, "missingCases": []})
        for name in ("modelRequests", "visualRequests", "totalTokens"):
            self.assertIsNone(routed["byCase"]["B"][name])
            self.assertEqual(routed["metrics"][name], {"total": None, "missingCases": ["B"]})
        self.assertEqual(routed["metrics"]["wallClockMs"],
                         {"p50": None, "p95": None, "missingCases": ["B"]})
        self.assertIsNone(fallback["metrics"]["manualReviewItems"]["total"])

    def test_unavailable_results_remain_in_shared_quality_denominators(self):
        """用途 验证已经采集到的不可用回执仍保留整案及缺陷分母。
        参数 无。
        返回值 无。
        """
        gold, original, routing, routed_fallback = replay_fixture()
        routing["cases"][1]["issuePages"][0].update(available=False, items=[])
        del routing["cases"][1]["metrics"]
        report = compare_replays(gold, original, routing, routed_fallback)
        quality = report["variants"]["routing"]["quality"]
        self.assertEqual(quality["automated"]["missingCases"], ["A"])
        self.assertEqual(quality["automated"]["recall"], 0)
        self.assertEqual(quality["cases"], 2)
        self.assertFalse(quality["automated"]["scoringComplete"])

    def test_comparison_rejects_incomparable_cases_and_versions(self):
        """用途 验证样本集合、冻结材料及规则和模型版本冲突导致比较失败。
        参数 无。
        返回值 无。
        """
        for field in ("datasetVersion", "ruleVersion", "modelVersion"):
            gold, original, routing, routed_fallback = replay_fixture()
            routing["metadata"][field] += "-other"
            with self.subTest(field=field), self.assertRaisesRegex(ValueError, "分流.*版本"):
                compare_replays(gold, original, routing, routed_fallback)

        gold, original, routing, routed_fallback = replay_fixture()
        case_b, case_a = routing["cases"]
        for rows, message in (
            ([case_a], "样本集合.*缺少.*B"),
            ([case_a, case_b, {**case_b, "id": "C"}], "样本集合.*额外.*C"),
            ([case_a, case_b, case_b], "样本编号.*唯一"),
            ([case_a, {**case_b, "materialRevision": 7}], "样本 B.*材料版本"),
            ([case_a, {**case_b, "materialRevision": None}], "样本 B.*材料版本"),
            ([{**case_a, "materialRevision": 9}, case_b], "样本 A.*材料版本"),
            ([{"id": "A", "automated": []}, case_b], "样本 A.*材料版本"),
            ([case_a, {**case_b, "final": {}}], "样本 B.*final"),
        ):
            routing["cases"] = rows
            with self.subTest(message=message), self.assertRaisesRegex(ValueError, message):
                compare_replays(gold, original, routing, routed_fallback)

        routing["cases"] = [case_a, case_b]
        case_a["issuePages"][0]["materialRevision"] = 8
        with self.assertRaisesRegex(ValueError, "样本 A.*材料版本"):
            compare_replays(gold, original, routing, routed_fallback)
        gold["cases"][0]["materialRevision"] = None
        with self.assertRaisesRegex(ValueError, "标注样本 A.*材料版本"):
            compare_replays(gold, original, routing, routed_fallback)

    def test_comparison_rejects_inconsistent_metric_values(self):
        """用途 验证已记录的指标拒绝拼写错误、布尔值、负数及矛盾计数。
        参数 无。
        返回值 无。
        """
        gold, original, routing, routed_fallback = replay_fixture()
        for fields in ({"token": 0}, {"totalTokens": True}, {"wallClockMs": -1},
                       {"modelRequests": 0, "visualRequests": 1}):
            routing["cases"][0]["metrics"] = fields
            with self.subTest(fields=fields), self.assertRaisesRegex(ValueError, "样本 B"):
                compare_replays(gold, original, routing, routed_fallback)

    def test_comparison_rejects_boolean_revision_on_later_page(self):
        """用途 验证部分分页用布尔值冒充同一材料版本时不能计为完整回执。
        参数 无。
        返回值 无。
        """
        gold, original, routing, routed_fallback = replay_fixture()
        gold["cases"][0]["materialRevision"] = 1
        for replay in (original, routing, routed_fallback):
            replay["cases"][1]["issuePages"][0]["materialRevision"] = 1
        pages = original["cases"][1]["issuePages"]
        pages[0]["nextOffset"] = 1
        pages.append({"offset": 1, "materialRevision": True, "available": True, "items": []})
        with self.assertRaisesRegex(ValueError, "原流程.*材料版本"):
            compare_replays(gold, original, routing, routed_fallback)


    def test_wall_clock_p95_excludes_an_outlier_beyond_the_nearest_rank(self):
        """用途 验证有足够样本时，整案耗时 P95 采用约定秩而非最大值。
        参数 无。
        返回值 无。
        """
        gold, original, _, _ = replay_fixture()
        labels, cases = [], []
        for index in range(1, 21):
            sample = {"id": str(index), "materialRevision": 7}
            labels.append(dict(sample, defects=[]))
            duration = 9000 if index == 20 else index * 100
            cases.append(dict(sample, automated=[], metrics={"wallClockMs": duration}))
        replay = dict(original, cases=cases)
        report = compare_replays(dict(gold, cases=labels), replay, replay, replay)
        times = report["variants"]["original"]["operations"]["metrics"]["wallClockMs"]
        self.assertEqual(times, {"p50": 1050, "p95": 1900, "missingCases": []})

    def test_comparison_rejects_nonobject_results(self):
        """用途 验证格式错误的结果不是字典时仍有方案级输入诊断。
        参数 无。
        返回值 无。
        """
        gold, original, _, routed_fallback = replay_fixture()
        with self.assertRaisesRegex(ValueError, "分流.*对象"):
            compare_replays(gold, original, [], routed_fallback)
