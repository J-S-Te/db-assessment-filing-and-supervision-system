"""验证备案审核 A/B 回放的调度、请求账单和准入门槛。"""

import copy
import json
import tempfile
import sys
import subprocess
import unittest
from importlib import import_module
from pathlib import Path


def model(node_id, duration, *, dependencies=(), status="ok", incoming=9, outgoing=3):
    """用途 创建给定时长的独立模型请求。
    参数 node_id、duration、dependencies 为节点、毫秒数和依赖，status、incoming、outgoing 为结果与用量。
    返回值 待回放的 HTTP 节点。
    """
    return {"id": node_id, "taskId": node_id, "attempt": 1, "dependsOn": list(dependencies),
            "stage": "grade", "kind": "model", "durationMs": duration, "holdMs": duration,
            "httpMs": duration, "reason": "initial", "status": status,
            "inputTokens": incoming, "outputTokens": outgoing, "subchecks": [node_id]}


def job(job_id, *nodes, terminal="stable"):
    """用途 用显式稳定终点包围测试节点。
    参数 job_id 为案件运行编号，nodes 为节点，terminal 为业务终态。
    返回值 无公共时钟假设的完整待回放案件。
    """
    endpoint = {"id": "end", "stage": "persist", "kind": "local", "durationMs": 2,
                "dependsOn": [node["id"] for node in nodes]}
    return {"id": job_id, "caseId": job_id, "arrivalMs": 0, "terminal": terminal,
            "endpointId": endpoint["id"], "nodes": [*nodes, endpoint]}


class AuditReplayTest(unittest.TestCase):
    def test_two_job_slots_and_shared_queue_do_not_sum_parallel_service(self):
        """用途 防止累加并行 HTTP 时长或在同一案件超发模型请求。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        jobs = [job("A", model("one", 10), model("two", 20), model("zed", 4)),
                job("B", model("external", 8))]
        result = spec.replay_jobs(jobs, 2)
        self.assertEqual(result["A"]["wallMs"], 22)
        self.assertEqual(result["A"]["httpWorkMs"], 34)
        self.assertEqual(result["A"]["httpUnionMs"], 20)
        self.assertEqual(result["A"]["jobWaitMs"], 10)
        self.assertEqual(result["A"]["criticalPath"], ["two", "end"])
        self.assertEqual(result["B"]["globalWaitMs"], 14)
        self.assertEqual(result["B"]["wallMs"], 24)

    def test_idle_jobs_go_first_when_admission_prefers_them(self):
        """用途 验证生产式公平准入可以优先给当前无在途请求的案件。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        jobs = [job("A", model("first", 10), model("second", 20)), job("B", model("first", 8))]
        result = spec.replay_jobs(jobs, 2, policy="prefer_idle_job")
        self.assertEqual(result["B"]["globalWaitMs"], 0)
        self.assertEqual(result["A"]["globalWaitMs"], 8)

    def test_failed_attempt_keeps_spent_tokens_and_late_slot_settlement(self):
        """用途 防止丢弃错误回包用量或把超时瞬间当成可重用名额。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        timed_out = model("one", 15, status="timeout", incoming=9, outgoing=None)
        timed_out["httpMs"] = 4
        timed_out["holdMs"] = 13
        retry = dict(model("retry", 4, dependencies=("one",)), taskId="one",
                     attempt=2, reason="retry")
        result = spec.replay_jobs([job("A", timed_out, retry), job("B", model("bat", 1))], 1)
        self.assertEqual(result["A"]["wallMs"], 21)
        self.assertEqual(result["B"]["globalWaitMs"], 13)
        self.assertEqual(result["A"]["attempts"], 2)
        self.assertEqual(result["A"]["tokens"], {"knownInput": 18, "knownOutput": 3,
                                                 "unknownInputAttempts": 0, "unknownOutputAttempts": 1})
        self.assertEqual(result["A"]["failures"], {"timeout": 1})

    def test_dag_rejects_cycles_unknown_dependencies_and_unobserved_attempts(self):
        """用途 拒绝会伪造关键路径或掩盖漏采尝试的输入。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        valid = job("A", model("one", 10), model("two", 20, dependencies=("one",)))
        for change in ({"dependsOn": ["missing"]}, {"dependsOn": ["two"]}, {"attempt": 2}):
            invalid = copy.deepcopy(valid)
            invalid["nodes"][0].update(change)
            with self.subTest(change=change), self.assertRaises(ValueError):
                spec.replay_jobs([invalid], 2)

    def test_regressed_job_is_in_p95_and_fails_output_comparability(self):
        """用途 防止剔除未完成案件后宣称优化通过。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        baseline = spec.replay_jobs([job("A", model("one", 10)), job("B", model("one", 10))], 2)
        candidate = spec.replay_jobs([job("A", model("one", 8)),
                                      job("B", model("one", 100), terminal="timeout")], 2)
        report = spec.performance_report(baseline, candidate, {"A"}, bootstrap=20, seed=23)
        self.assertEqual(report["candidate"]["wallMs"]["p95"], 102)
        self.assertEqual(report["candidate"]["unfinished"], 1)
        self.assertEqual(report["differentTerminalJobs"], ["B"])
        self.assertFalse(report["checks"]["sameTerminal"])

    def test_shared_slowdown_uses_actual_dispatch_time(self):
        """用途 防止把供应商共同时窗放在调用序号或案件到达时钟上。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        result = spec.replay_jobs([job("A", model("early", 10)),
                                   job("B", model("late", 8))], 1, [(10, 20, 2)])
        self.assertEqual(result["A"]["httpWorkMs"], 10)
        self.assertEqual(result["B"]["httpWorkMs"], 16)
        self.assertEqual(result["B"]["wallMs"], 28)

    def test_same_terminal_with_modified_output_is_not_equivalent(self):
        """用途 防止仅凭都已落库就认定两个运行具有同等业务输出。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        before = dict(job("A", model("one", 9)), resultIdentity="gold")
        after = dict(job("A", model("one", 9)), resultIdentity="lost-evidence")
        baseline, candidate = (spec.replay_jobs([arm], 2) for arm in (before, after))
        report = spec.performance_report(baseline, candidate, {"A"}, bootstrap=20, seed=23)
        self.assertEqual(report["differentOutputJobs"], ["A"])
        self.assertFalse(report["checks"]["sameOutput"])

    def test_duplicate_work_identity_fails_even_with_distinct_task_ids(self):
        """用途 捕获同一精确工作经不同任务编号同时派发。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        first = dict(model("first", 5), workIdentity="same")
        second = dict(model("second", 5), workIdentity="same")
        baseline = spec.replay_jobs([job("A", first)], 2)
        candidate = spec.replay_jobs([job("A", first, second)], 2)
        self.assertEqual(candidate["A"]["concurrentDuplicateDispatches"], 1)
        report = spec.performance_report(baseline, candidate, {"A"}, bootstrap=20, seed=23)
        self.assertFalse(report["checks"]["noConcurrentDuplicateWork"])

    def test_offline_observations_use_captured_clock_even_when_replay_differs(self):
        """用途 验证离线采集的观测耗时与虚拟时钟严格区分。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_scenario

        attempt = dict(model("cross", 10), observedSlotStartMs=50, observedSlotEndMs=115)
        planned = dict(job("A", attempt), materialRevision=1, resultIdentity="matched",
                       observedWallMs=200, observedGlobalWaitMs=48, observedCrossMaterialMs=100)
        baseline = {"runs": [{"seed": 10, "jobs": [planned]}]}
        candidate = {"runs": [{"seed": 10, "jobs": [dict(planned, observedWallMs=209)]}]}
        protocol = {"source": "provider", "capacity": 2, "targetCases": ["A"],
                    "bootstrapSamples": 10, "bootstrapSeed": 5}
        report = compare_scenario(baseline, candidate, protocol, {"A": 1})
        self.assertEqual(report["baseline"]["wallMs"]["p95"], 12)
        measured = report["observedClockComparison"]
        self.assertEqual(measured["candidate"]["wallMs"]["p95"], 209)
        self.assertNotIn("httpUnionMs", measured["candidate"])
        self.assertNotIn("dependencyCriticalMs", measured["candidate"])
        self.assertFalse(measured["checks"]["wallMsP95Within1Percent"])

    def test_real_slot_overlap_is_checked_despite_legal_virtual_schedule(self):
        """用途 捕获离线实测超过两并发、虚拟调度却自行纠正的情况。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_scenario

        calls = [dict(model(name, 10), observedSlotStartMs=50, observedSlotEndMs=100)
                 for name in ("first", "second", "third")]
        planned = dict(job("A", *calls), materialRevision=1, resultIdentity="matched",
                       observedWallMs=200, observedGlobalWaitMs=0, observedCrossMaterialMs=100)
        protocol = {"source": "provider", "capacity": 3, "targetCases": ["A"],
                    "bootstrapSamples": 10, "bootstrapSeed": 5}
        scene = {"runs": [{"seed": 10, "jobs": [planned]}]}
        report = compare_scenario(scene, scene, protocol, {"A": 1})
        self.assertTrue(report["checks"]["concurrencyWithinCapacity"])
        observed = report["observedClockComparison"]
        self.assertEqual(observed["baseline"]["peakJobSlots"], 3)
        self.assertFalse(observed["checks"]["concurrencyWithinCapacity"])

    def test_equal_incomplete_arms_cannot_pass_a_cutoff(self):
        """用途 防止两臂都未结束时以相同观察截止时间证明等效提速。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        rows = spec.replay_jobs([job("A", model("late", 9), terminal="incomplete")], 2)
        report = spec.performance_report(rows, rows, {"A"}, bootstrap=10, seed=23)
        self.assertEqual(report["candidate"]["wallMs"]["p95"], 11)
        self.assertFalse(report["checks"]["noObservationCutoffs"])

    def test_matched_timeouts_do_not_prove_target_speedup(self):
        """用途 阻止两个方案均超时时以更早结束达到目标性能门槛。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_scenario

        request = dict(model("cross", 10, status="timeout"),
                       observedSlotStartMs=0, observedSlotEndMs=15)
        planned = dict(job("A", request, terminal="timeout"), materialRevision=1,
                       observedWallMs=100, observedGlobalWaitMs=0, observedCrossMaterialMs=100)
        slower = {"runs": [{"seed": 10, "jobs": [planned]}]}
        faster = {"runs": [{"seed": 10, "jobs": [
            dict(planned, observedWallMs=40, observedCrossMaterialMs=40)]}]}
        protocol = {"source": "provider", "capacity": 2, "targetCases": ["A"],
                    "bootstrapSamples": 10, "bootstrapSeed": 5}
        measured = compare_scenario(slower, faster, protocol, {"A": 1})["observedClockComparison"]
        self.assertEqual(measured["baseline"]["wallMs"]["p95"], 100)
        self.assertEqual(measured["candidate"]["wallMs"]["p95"], 40)
        self.assertFalse(measured["checks"]["wallP50AtLeast2Percent"])
        self.assertFalse(measured["checks"]["crossMaterialP50AtLeast10Percent"])
        self.assertEqual(measured["target"]["excludedRuns"], {"10:A": ["terminal_not_stable"]})

    def test_stable_capture_without_model_work_does_not_count_for_target(self):
        """用途 防止没有任何模型请求的稳定快照被计为目标提速证据。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_scenario

        planned = dict(job("A"), materialRevision=1, resultIdentity="matched",
                       observedWallMs=100, observedGlobalWaitMs=0, observedCrossMaterialMs=100)
        slower = {"runs": [{"seed": 10, "jobs": [planned]}]}
        faster = {"runs": [{"seed": 10, "jobs": [
            dict(planned, observedWallMs=40, observedCrossMaterialMs=40)]}]}
        protocol = {"source": "provider", "capacity": 2, "targetCases": ["A"],
                    "bootstrapSamples": 10, "bootstrapSeed": 5}
        measured = compare_scenario(slower, faster, protocol, {"A": 1})["observedClockComparison"]
        self.assertEqual(measured["candidate"]["wallMs"]["p95"], 40)
        self.assertFalse(measured["checks"]["wallP50AtLeast2Percent"])
        self.assertFalse(measured["checks"]["crossMaterialP50AtLeast10Percent"])
        self.assertEqual(measured["target"]["excludedRuns"], {"10:A": ["no_model_attempt"]})

    def test_target_p50_uses_equivalent_results_while_p95_includes_timeouts(self):
        """用途 验证目标中成功配对提供提速，而超时运行仍进入总体 P95。
        参数 无。
        返回值 无。
        """
        spec = import_module("filing_audit_replay")
        baseline = spec.replay_jobs([job("A", model("cross", 20)),
                                     job("B", model("cross", 100), terminal="timeout")], 2)
        candidate = spec.replay_jobs([job("A", model("cross", 10)),
                                      job("B", model("cross", 80), terminal="timeout")], 2)
        report = spec.performance_report(baseline, candidate, {"A", "B"}, bootstrap=10, seed=73)
        self.assertEqual(report["candidate"]["wallMs"]["p95"], 82)
        self.assertEqual(report["targetJobs"], 2)
        self.assertEqual(report["target"]["candidate"]["jobs"], 1)
        self.assertEqual(report["target"]["candidate"]["wallP50"], 12)
        self.assertTrue(report["checks"]["wallP50AtLeast2Percent"])

    def test_observed_slot_cannot_be_shorter_than_its_http_attempt(self):
        """用途 防止缩短观测名额区间掩盖同案并发或重复派发。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_scenario

        request = dict(model("cross", 10), observedSlotStartMs=20, observedSlotEndMs=21)
        planned = dict(job("A", request), materialRevision=1, resultIdentity="matched",
                       observedWallMs=100, observedGlobalWaitMs=0, observedCrossMaterialMs=100)
        scene = {"runs": [{"seed": 10, "jobs": [planned]}]}
        protocol = {"source": "provider", "capacity": 2, "targetCases": ["A"],
                    "bootstrapSamples": 10, "bootstrapSeed": 5}
        with self.assertRaises(ValueError):
            compare_scenario(scene, scene, protocol, {"A": 1})

    def test_real_quality_scope_cannot_register_only_one_go_rule(self):
        """用途 阻止真实验收用同时缩小金标和登记清单的方式隐藏正式规则。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_audit_ab

        gold, before, after = sample_real_ab()
        case = gold["cases"][0]
        only_rule = {"ruleId": "classification_date", "status": "checked"}
        case["ruleExecutions"] = [only_rule]
        for arm in (before, after):
            arm["cases"][0]["coverage"]["ruleExecutions"] = [only_rule]
        report = compare_audit_ab(gold, before, after)
        self.assertFalse(report["checks"]["officialRuleCoverage"])
        self.assertIn("filing_certificate", report["rulePlan"]["missingGoldRules"][case["id"]])

    def test_shared_stable_identity_has_to_match_the_scored_snapshot(self):
        """用途 阻止两臂用同一无关摘要或复制另一场运行的摘要通过目标门槛。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_audit_ab

        gold, before, after = sample_real_ab()
        report = compare_audit_ab(gold, before, after)
        measured = report["scenarios"]["low"]["observedClockComparison"]
        self.assertEqual(measured["candidate"]["wallMs"]["p95"], 80)
        self.assertFalse(measured["checks"]["stableResultsMatchScoredSnapshots"])
        self.assertEqual(measured["unboundStableOutputJobs"], ["10:job-1"])
        self.assertEqual(measured["target"]["excludedRuns"],
                         {"10:job-1": ["unbound_stable_result"]})

    def test_captured_snapshot_proves_target_with_full_official_states(self):
        """用途 验证真实形状的完整正式规则和稳定摘要可完成单场景质量证据对接。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_audit_ab
        from filing_audit_capture import scored_snapshot_identity

        gold, before, after = sample_real_ab()
        rules = ["object_number", "system_information", "unit_information", "classification_date",
                 "seals", "responsible_person", "protection_level", "assets", "business_description",
                 "carried_data", "responsible_entity", "filing_certificate"]
        states = [{"ruleId": rule, "status": "checked"} for rule in rules]
        gold["cases"][0]["ruleExecutions"] = states
        for arm in (before, after):
            case = arm["cases"][0]
            case["coverage"]["ruleExecutions"] = states
            run = arm["scenarios"][0]["runs"][0]["jobs"][0]
            run["resultIdentity"] = scored_snapshot_identity(case, 1)

        report = compare_audit_ab(gold, before, after)
        measured = report["scenarios"]["low"]["observedClockComparison"]
        self.assertTrue(report["checks"]["officialRuleCoverage"])
        self.assertTrue(report["checks"]["independentSubcheckPlanCoverage"])
        self.assertTrue(measured["checks"]["stableResultsMatchScoredSnapshots"])
        self.assertEqual(measured["target"]["candidate"]["jobs"], 1)
        self.assertTrue(measured["checks"]["wallP50AtLeast2Percent"])
        self.assertFalse(report["releaseGatePassed"])

    def test_golden_subchecks_must_cover_independent_planned_scope(self):
        """用途 捕获金标及观测一致漏掉独立计划的具体原件范围。
        参数 无。
        返回值 无。
        """
        from filing_audit_ab import compare_audit_ab

        gold, before, after = sample_real_ab()
        gold["coveragePlan"]["cases"][0]["subchecks"].append(
            {"ruleId": "classification_date", "key": "filing_form_dates", "scopeKey": "different-form"})
        report = compare_audit_ab(gold, before, after)
        self.assertFalse(report["checks"]["independentSubcheckPlanCoverage"])
        self.assertEqual(report["rulePlan"]["missingPlannedSubchecks"],
                         [{"caseId": "fixture-01-01", "key": "filing_form_dates",
                           "ruleId": "classification_date", "scopeKey": "different-form"}])

    def test_scored_snapshot_digest_binds_business_changes_and_normalizes_order(self):
        """用途 核对摘要包含正式状态、缺陷和原件坐标，并忽略采集行顺序与运行身份。
        参数 无。
        返回值 无。
        """
        from filing_audit_capture import scored_snapshot_identity

        _, before, _ = sample_real_ab()
        case = before["cases"][0]
        case["coverage"]["subchecks"][0]["actualRead"] = ["new-read-log"]
        original = scored_snapshot_identity(case, 1)
        reordered = copy.deepcopy(case)
        reordered["coverage"]["subchecks"][0]["evidence"].reverse()
        reordered["coverage"]["subchecks"][0]["actualRead"] = ["different-read-log"]
        reordered["resultIdentity"] = "different-capture"
        self.assertEqual(original, scored_snapshot_identity(reordered, 1))

        missing_range = copy.deepcopy(reordered)
        missing_range["coverage"]["gaps"] = [{"location": "另一处范围", "reason": "未读取"}]
        self.assertNotEqual(original, scored_snapshot_identity(missing_range, 1))

        reordered["coverage"]["subchecks"][0]["status"] = "insufficient_evidence"
        self.assertNotEqual(original, scored_snapshot_identity(reordered, 1))

    def test_cli_with_offline_inputs_scores_actual_rows_and_rejects_mismatched_arrival(self):
        """用途 验证命令行用输入中不同的观测结果和匹配后的到达。
        参数 无。
        返回值 无。
        """
        from filing_audit_synthetic import authored_observations, fixture_labels

        case = fixture_labels()[0]
        meta = dict(datasetVersion="demo", ruleVersion="r1", modelVersion="m1")
        protocol = dict(source="hand_authored", parserVersion="p1", budgetVersion="b1",
                        terminalEvent="stable", optimization="grade", caseConcurrency=2,
                        capacity=2, targetCases=[case["id"]], bootstrapSamples=10, bootstrapSeed=73)
        planned = dict(job("run", model("one", 10)), caseId=case["id"], materialRevision=1)
        entry = dict(cases=authored_observations([case]), protocol=protocol, metadata=meta,
                     captureSource="hand_authored",
                     scenarios=[dict(id="low", runs=[dict(seed=7, jobs=[planned])])])
        gold = dict(cases=[case], protocol=protocol, metadata=meta)
        baseline = dict(entry, optimizationEnabled=False)
        candidate = copy.deepcopy(dict(entry, optimizationEnabled=True))
        observed = candidate["cases"][0]["coverage"]["subchecks"][0]
        observed.update(status="insufficient_evidence", actualRead=[])
        with tempfile.TemporaryDirectory() as directory:
            paths = [Path(directory) / f"{role}.json" for role in ("gold", "baseline", "candidate")]
            for path, value in zip(paths, (gold, baseline, candidate)):
                path.write_text(json.dumps(value), encoding="utf-8")
            app = Path(__file__).with_name("filing_audit_eval.py")
            args = [sys.executable, str(app), str(paths[0]), str(paths[1]), "--ab", str(paths[2])]
            run = subprocess.run(args, text=True, capture_output=True, check=True)
            report = json.loads(run.stdout)
            self.assertTrue(report["quality"]["baseline"]["checks"]["allSubcheckStates"])
            self.assertFalse(report["quality"]["candidate"]["checks"]["allSubcheckStates"])
            self.assertFalse(report["quality"]["candidate"]["checks"]["allRequiredRead"])
            self.assertFalse(report["releaseGatePassed"])

            candidate["scenarios"][0]["runs"][0]["jobs"][0]["arrivalMs"] = 20
            paths[-1].write_text(json.dumps(candidate), encoding="utf-8")
            invalid = subprocess.run(args, text=True, capture_output=True)
            self.assertEqual(invalid.returncode, 2)
            self.assertIn("到达时钟不一致", invalid.stderr)


def sample_real_ab():
    """用途 构造最小的实测形状输入，保留真实格式和未知证据隔离。
    参数 无。
    返回值 单案金标、基线和候选，数据仅用来验证门槛拒绝路径。
    """
    from filing_audit_synthetic import authored_observations, fixture_labels

    case = fixture_labels()[0]
    label = case["subchecks"][0]
    label.update(ruleId="classification_date", key="filing_form_dates")
    meta = dict(datasetVersion="demo", ruleVersion="r1", modelVersion="m1")
    protocol = dict(source="provider", parserVersion="p1", budgetVersion="b1",
                    terminalEvent="stable", optimization="grade", caseConcurrency=2,
                    capacity=2, targetCases=[case["id"]], bootstrapSamples=10, bootstrapSeed=73,
                    requiredRuleSubchecks=[["classification_date", "filing_form_dates"]])
    request = dict(model("cross", 10), observedSlotStartMs=5, observedSlotEndMs=20)
    planned = dict(job("job-1", request), caseId=case["id"], materialRevision=1,
                   resultIdentity="an-unrelated-shared-identity",
                   observedWallMs=100, observedGlobalWaitMs=0, observedCrossMaterialMs=100)
    coverage_plan = {"source": "go_audit_planner", "ruleVersion": "r1",
                     "cases": [{"id": case["id"], "materialRevision": 1, "subchecks": [
                         {field: label[field] for field in ("ruleId", "key", "scopeKey")}]}]}
    baseline = dict(cases=authored_observations([case]), protocol=protocol, metadata=meta,
                    optimizationEnabled=False, captureSource="provider",
                    scenarios=[dict(id="low", runs=[dict(seed=10, jobs=[planned])])])
    candidate = copy.deepcopy(baseline)
    candidate.update(optimizationEnabled=True)
    candidate["scenarios"][0]["runs"][0]["jobs"][0].update(observedWallMs=80,
                                                          observedCrossMaterialMs=80)
    gold = dict(cases=[case], protocol=protocol, metadata=meta, coveragePlan=coverage_plan)
    return gold, baseline, candidate


if __name__ == "__main__":
    unittest.main()
