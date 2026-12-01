import unittest

from filing_audit_eval import evaluate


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
