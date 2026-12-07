"""将一次备案领取的客户端名额事件与实际模型计量关联。"""

import argparse
import json
from pathlib import Path

from filing_audit_replay import integer, nonempty


def normalize_admissions(admissions, traces, *, start, end):
    """用途 核对同一案件的共享名额、等待和真实模型调用。
    参数 admissions、traces 为导出的调度事件与调用轨迹，start、end 为统一观察区间。
    返回值 客户端共享名额占用、全部请求的累计等待和未发包事件编号。
    """
    integer(start, "start")
    integer(end, "end", start)
    index = {}
    total_wait = 0
    for event in admissions:
        identifier = nonempty(event.get("id"), "admission.id")
        if identifier in index:
            raise ValueError("重复的共享名额事件")
        queued = integer(event.get("queuedUnixMs"), "queuedUnixMs", start)
        queue_end = integer(event.get("queueEndedUnixMs"), "queueEndedUnixMs", queued)
        if queue_end > end:
            raise ValueError("共享名额等待超出观察区间")
        slot = admission_slot(event, queue_end, end)
        index[identifier] = slot
        total_wait += queue_end - queued

    shared_slots, used = {}, set()
    for trace in traces:
        identifier = nonempty(trace.get("globalAdmissionId"), "globalAdmissionId")
        if identifier not in index:
            raise ValueError("模型调用无对应的共享名额事件")
        slot = index[identifier]
        call = nonempty(trace.get("callId"), "callId")
        if call in shared_slots or identifier in used:
            raise ValueError("共享名额或物理模型调用重复关联")
        started = integer(trace.get("startedUnixMs"), "startedUnixMs", start)
        responded = integer(trace.get("responseEndedUnixMs"), "responseEndedUnixMs", started)
        if slot is None or started < slot[0] or responded > slot[1]:
            raise ValueError("HTTP 调用时间超出共享名额占用区间")
        shared_slots[call] = {"startMs": slot[0] - start, "endMs": slot[1] - start}
        used.add(identifier)
    return {"observedGlobalWaitMs": total_wait, "sharedSlotsByCall": shared_slots,
            "withoutAttempt": sorted(index.keys() - used)}


def admission_slot(event, queue_end, end):
    """用途 校验客户端确实取得和归还了共享名额。
    参数 event 为单条调度回执，queue_end、end 为队列结束和观察截止时间。
    返回值 实际占用的起止毫秒，未取得名额时为空。
    """
    acquired, released = event.get("acquiredUnixMs"), event.get("releasedUnixMs")
    if acquired is None and released is None and event.get("outcome") == "cancelled_before_request":
        return None
    if integer(acquired, "acquiredUnixMs", queue_end) != queue_end:
        raise ValueError("名额取得时间必须与队列结束时间一致")
    if integer(released, "releasedUnixMs", acquired) > end:
        raise ValueError("共享名额释放超出观察区间")
    return acquired, released


def main():
    """用途 从离线采集文件输出单案共享名额归一结果。
    参数 无，命令行提供包含完整时间范围、admissions 和 traces 的 JSON。
    返回值 无，证据缺失或不一致时拒绝产出。
    """
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("capture", type=Path)
    payload = json.loads(parser.parse_args().capture.read_text(encoding="utf-8"))
    result = normalize_admissions(payload["admissions"], payload["traces"],
                                  start=payload["startUnixMs"], end=payload["endUnixMs"])
    print(json.dumps(result, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
