"""测试真实客户端共享名额事件与调用计量的离线归一。"""

import unittest

from filing_audit_schedule import normalize_admissions


class AdmissionCaptureTest(unittest.TestCase):

    def test_counts_cancelled_waits_and_joins_only_physical_calls(self):
        """用途 保留取消前排队和预算阻止发包的时间。
        参数 self 为合成调度输入的测试桩。
        返回值 无。
        """
        rows = [
            {"id": "sent", "stage": "deepseek", "queuedUnixMs": 1002, "queueEndedUnixMs": 1008,
             "acquiredUnixMs": 1008, "releasedUnixMs": 1033, "outcome": "released"},
            {"id": "cancelled", "stage": "deepseek_compare", "queuedUnixMs": 1010,
             "queueEndedUnixMs": 1025, "outcome": "cancelled_before_request"},
            {"id": "budget", "stage": "deepseek_summary", "queuedUnixMs": 1030, "queueEndedUnixMs": 1034,
             "acquiredUnixMs": 1034, "releasedUnixMs": 1035, "outcome": "released"},
        ]
        clock = normalize_admissions(rows, [
            {"callId": "call", "globalAdmissionId": "sent", "startedUnixMs": 1010,
             "responseEndedUnixMs": 1030}
        ], start=1000, end=1040)
        self.assertEqual(clock["observedGlobalWaitMs"], 25)
        self.assertEqual(clock["sharedSlotsByCall"]["call"], {"startMs": 8, "endMs": 33})
        self.assertEqual(clock["withoutAttempt"], ["budget", "cancelled"])

    def test_rejects_unlinked_attempt_or_slot_released_before_http(self):
        """用途 拒绝缺少事件关联或使 HTTP 超出实际名额的采集记录。
        参数 self 为构造无效调度采集的测试桩。
        返回值 无。
        """
        admission = {"id": "admission", "queuedUnixMs": 1, "queueEndedUnixMs": 2,
                     "acquiredUnixMs": 2, "releasedUnixMs": 4, "outcome": "released"}
        trace = {"callId": "call", "globalAdmissionId": "admission",
                 "startedUnixMs": 3, "responseEndedUnixMs": 5}
        with self.assertRaisesRegex(ValueError, "超出共享名额"):
            normalize_admissions([admission], [trace], start=0, end=10)
        with self.assertRaisesRegex(ValueError, "无对应的共享名额"):
            normalize_admissions([], [trace], start=0, end=10)
        with self.assertRaisesRegex(ValueError, "重复"):
            normalize_admissions([admission, admission], [], start=0, end=10)
