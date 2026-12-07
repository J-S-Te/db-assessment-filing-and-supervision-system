"""离线回放备案审核依赖图并计算 A/B 准入报告。"""

from collections import Counter, defaultdict
from graphlib import CycleError, TopologicalSorter
from heapq import heappop, heappush
from math import ceil
from random import Random
from statistics import median


TERMINALS = {"stable", "failed", "timeout", "incomplete", "cancelled"}
MODEL_REASONS = {"initial", "missing_context", "disambiguation", "repair", "continue",
                 "retry", "independent_review", "repeated_completed"}
TOKEN_FIELDS = ("knownInput", "knownOutput", "unknownInputAttempts", "unknownOutputAttempts")
DURATION_FIELDS = ("wallMs", "jobWaitMs", "globalWaitMs", "firstQueueMs", "resumeQueueMs",
                   "httpWorkMs", "httpUnionMs", "dependencyCriticalMs")
FAILURES = {"timeout", "truncated", "missing_response", "invalid_citation", "429", "5xx",
            "connection", "interrupted", "invalid_response", "stale", "other"}


def nonempty(value, name):
    """用途 检查回放身份与版本标识。
    参数 value 为待检查值，name 为报告中显示的字段。
    返回值 有效字符串，空值或类型错误时抛出 ValueError。
    """
    if not isinstance(value, str) or not value.strip():
        raise ValueError(f"{name} 必须是非空字符串")
    return value


def integer(value, name, minimum=0):
    """用途 验证回放输入的计量、时钟和容量字段。
    参数 value 为值，name 为字段，minimum 为含等号的下界。
    返回值 有效整数，布尔值和越界值抛出 ValueError。
    """
    if type(value) is not int or value < minimum:
        raise ValueError(f"{name} 必须是至少为 {minimum} 的整数")
    return value


def validate_model(node):
    """用途 校验单个实发请求的逻辑任务、用量、失败和名额结算。
    参数 node 为包含单次 HTTP 调用的图节点。
    返回值 无，无效或自相矛盾的记录抛出 ValueError。
    """
    nonempty(node.get("taskId"), "taskId")
    nonempty(node.get("workIdentity", node["taskId"]), "workIdentity")
    integer(node.get("attempt"), "attempt", 1)
    hold = integer(node.get("holdMs"), "holdMs")
    http = integer(node.get("httpMs"), "httpMs")
    if not http <= hold <= node["durationMs"]:
        raise ValueError("HTTP 结束、名额结算和审核验证耗时顺序无效")
    if node.get("citationOutcome") not in (None, "verified", "invalid"):
        raise ValueError("引用校验结果必须为 verified、invalid 或 null")
    first = node.get("firstContentMs")
    if first is not None and integer(first, "firstContentMs") > http:
        raise ValueError("客户端收到首段内容不能晚于响应结束")
    for token in ("inputTokens", "outputTokens"):
        if token not in node:
            raise ValueError(f"{token} 缺失，未知用量应明确使用 null")
        if node[token] is not None:
            integer(node[token], token)
    if node.get("reason") not in MODEL_REASONS or node.get("status") not in FAILURES | {"ok"}:
        raise ValueError("模型请求的原因或结果状态无效")
    checks = node.get("subchecks")
    if not isinstance(checks, list) or not checks:
        raise ValueError("模型请求必须声明原子子项身份")
    if len({nonempty(check, "subchecks") for check in checks}) != len(checks):
        raise ValueError("同一次请求不能包含重复的原子子项身份")


def node_index(job):
    """用途 索引单案物理尝试与本地步骤并验证依赖图。
    参数 job 为一份带业务终点的任务采集。
    返回值 节点映射和拓扑顺序，有缺失或环时抛出 ValueError。
    """
    nodes = {}
    raw_nodes = job.get("nodes")
    if not isinstance(raw_nodes, list) or not raw_nodes:
        raise ValueError("每案至少需要一个显式终点节点")
    for node in raw_nodes:
        if not isinstance(node, dict):
            raise ValueError("节点必须为 JSON 对象")
        identifier = nonempty(node.get("id"), "node.id")
        if identifier in nodes:
            raise ValueError(f"重复节点 {identifier}")
        nonempty(node.get("stage"), "node.stage")
        integer(node.get("durationMs"), "durationMs")
        integer(node.get("delayMs", 0), "delayMs")
        if node.get("kind") not in {"model", "local"}:
            raise ValueError(f"节点 {identifier} 的 kind 必须为 model 或 local")
        if node["kind"] == "model":
            validate_model(node)
        nodes[identifier] = node
    graph = {}
    for identifier, node in nodes.items():
        dependencies = node.get("dependsOn")
        if (not isinstance(dependencies, list) or
                any(not isinstance(parent, str) or parent not in nodes for parent in dependencies)):
            raise ValueError(f"节点 {identifier} 含未采集的依赖")
        if len(dependencies) != len(set(dependencies)):
            raise ValueError(f"节点 {identifier} 重复声明依赖")
        graph[identifier] = dependencies
    try:
        order = list(TopologicalSorter(graph).static_order())
    except CycleError as error:
        raise ValueError(f"依赖成环：{job['id']}") from error
    validate_paths(job, nodes, order)
    return nodes, order


def validate_paths(job, nodes, order):
    """用途 检查稳定终点和重试链闭合。
    参数 job 为案件，nodes 为已校验节点，order 为拓扑顺序。
    返回值 无，缺失尝试、错序或终点漏采时抛出 ValueError。
    """
    endpoint = job.get("endpointId")
    if endpoint not in nodes or nodes[endpoint]["kind"] != "local":
        raise ValueError("业务终点必须是明确的本地节点")
    ancestors, attempts = {}, defaultdict(dict)
    for identifier in order:
        node = nodes[identifier]
        parents = node["dependsOn"]
        ancestors[identifier] = set(parents).union(*(ancestors[parent] for parent in parents))
        if node["kind"] == "model":
            task = attempts[node["taskId"]]
            if node["attempt"] in task:
                raise ValueError(f"任务 {node['taskId']} 的尝试序号重复")
            task[node["attempt"]] = identifier
    if len(ancestors[endpoint]) != len(nodes) - 1:
        raise ValueError("业务终点须覆盖全部已采集步骤及已结算尝试")
    for task, sequence in attempts.items():
        for attempt in range(1, len(sequence) + 1):
            if attempt not in sequence:
                raise ValueError(f"逻辑任务 {task} 的尝试采集不连续")
            if attempt > 1 and sequence[attempt - 1] not in ancestors[sequence[attempt]]:
                raise ValueError(f"逻辑任务 {task} 的重试未等待上次尝试结算")


class Timeline:
    """使用共享全局名额与每案两个名额回放单一时钟轨迹。"""

    def __init__(self, capacity, jobs, slowdowns, policy):
        """用途 准备事件队列、共享名额和案件初始状态。
        参数 capacity 为全局 HTTP 并发容量，jobs 为案件，slowdowns 为共享变慢时窗，
        policy 为全局名额派发顺序。
        返回值 无，案件或节点校验失败时抛出 ValueError。
        """
        self.capacity = integer(capacity, "capacity", 1)
        self.slowdowns = slowdown_windows(slowdowns)
        if policy not in {"fifo_eligible", "prefer_idle_job"}:
            raise ValueError("未知全局派发顺序")
        self.policy = policy
        self.events = []
        self.ready = []
        self.active = self.peak_active = 0
        self.job_active = Counter()
        self.saturated_at = {}
        self.saturated = defaultdict(list)
        self.jobs, self.nodes, self.orders = {}, {}, {}
        self.children = defaultdict(list)
        self.pending = {}
        self.times, self.timed_nodes = {}, {}
        for job in jobs:
            self.add_job(job)

    def add_job(self, job):
        """用途 把一个案件的依赖与到达时钟挂到调度器。
        参数 job 为待回放案件。
        返回值 无，重复编号或无效案件抛出 ValueError。
        """
        if not isinstance(job, dict):
            raise ValueError("案件必须为 JSON 对象")
        identifier = nonempty(job.get("id"), "job.id")
        nonempty(job.get("caseId"), "job.caseId")
        arrival = integer(job.get("arrivalMs"), "arrivalMs")
        if identifier in self.jobs or job.get("terminal") not in TERMINALS:
            raise ValueError(f"重复案件或无效终态：{identifier}")
        if "resultIdentity" in job:
            nonempty(job["resultIdentity"], "resultIdentity")
        self.jobs[identifier] = job
        nodes, order = node_index(job)
        self.orders[identifier] = order
        for node_id, node in nodes.items():
            key = identifier, node_id
            self.nodes[key] = node
            dependencies = node["dependsOn"]
            self.pending[key] = len(dependencies)
            for predecessor in dependencies:
                self.children[identifier, predecessor].append(key)
            if not dependencies:
                self.push(arrival + node.get("delayMs", 0), 2, key)

    def push(self, at, event, key):
        """用途 把一个节点的释放、结束或就绪事件加入时钟。
        参数 at 为事件毫秒数，event 为同一时刻的处理顺序，key 为案件和节点。
        返回值 无。
        """
        heappush(self.events, (at, event, key))

    def start(self, at, eligible, key):
        """用途 启动一个已就绪节点并安排名额释放和节点完成。
        参数 at、eligible 为开始与就绪时间，key 为案件和节点键。
        返回值 无。
        """
        node = self.nodes[key]
        if node["kind"] == "model":
            factor = next((scale for start, end, scale in self.slowdowns if start <= at < end), 1)
            if factor != 1:
                extra = node["httpMs"] * (factor - 1)
                node = dict(node, durationMs=node["durationMs"] + extra, httpMs=node["httpMs"] + extra,
                            holdMs=node["holdMs"] + extra)
        self.timed_nodes[key] = node
        self.times[key] = (eligible, at, at + node["durationMs"])
        self.push(at + node["durationMs"], 1, key)
        if node["kind"] == "model":
            job_id, _ = key
            self.job_active[job_id] += 1
            self.active += 1
            self.peak_active = max(self.peak_active, self.active)
            if self.job_active[job_id] == 2:
                self.saturated_at[job_id] = at
            self.push(at + node["holdMs"], 0, key)

    def dispatch(self, at):
        """用途 按就绪顺序派发具备单案与全局名额的请求。
        参数 at 为当前全局毫秒时间。
        返回值 无。
        """
        while self.ready and self.active < self.capacity:
            item = self.next_ready()
            if item is None:
                return
            eligible, key = item
            self.start(at, eligible, key)

    def next_ready(self):
        """用途 遵循注册准入策略，找到具备单案名额的下一项请求。
        参数 无。
        返回值 就绪时间和请求键，所有请求因单案名额受阻时为 None。
        """
        deferred, selected = [], None
        while self.ready:
            item = heappop(self.ready)
            active = self.job_active[item[1][0]]
            if active == 0 or (active == 1 and self.policy == "fifo_eligible"):
                if selected is not None:
                    deferred.append(selected)
                selected = item
                break
            if active == 1 and selected is None:
                selected = item
            else:
                deferred.append(item)
        for record in deferred:
            heappush(self.ready, record)
        return selected

    def apply(self, at, event, key):
        """用途 处理一个事件并在所有前驱完成后激活后继节点。
        参数 at、event、key 分别为时钟、事件顺序和节点键。
        返回值 无。
        """
        job_id, _ = key
        if event == 0:
            if self.job_active[job_id] == 2:
                self.saturated[job_id].append((self.saturated_at.pop(job_id), at))
            self.active -= 1
            self.job_active[job_id] -= 1
        elif event == 1:
            for child in self.children[key]:
                self.pending[child] -= 1
                if self.pending[child] == 0:
                    self.push(at + self.nodes[child].get("delayMs", 0), 2, child)
        elif self.nodes[key]["kind"] == "local":
            self.start(at, at, key)
        else:
            heappush(self.ready, (at, key))

    def play(self):
        """用途 依次处理同一时刻的可观测事件和请求派发。
        参数 无。
        返回值 逐案回放报告。
        """
        while self.events:
            now = self.events[0][0]
            while self.events and self.events[0][0] == now:
                self.apply(*heappop(self.events))
            self.dispatch(now)
        return {job_id: job_metrics(self, job_id) for job_id in self.jobs}


def slowdown_windows(intervals):
    """用途 校验两臂共用的虚拟服务变慢时钟。
    参数 intervals 为不重合的起始、结束毫秒和正整数倍率列表。
    返回值 按开始时间排序的窗口。
    """
    windows, last = [], 0
    for start, end, factor in sorted(intervals):
        if integer(start, "slowdown start") < last or integer(end, "slowdown end") <= start:
            raise ValueError("共享变慢时间段必须为递增、互不重叠的非空区间")
        windows.append((start, end, integer(factor, "slowdown multiplier", 1)))
        last = end
    return windows


def interval_union(intervals):
    """用途 计算 HTTP 区间的去重叠时长。
    参数 intervals 为同一时钟上的毫秒起止时间。
    返回值 这些区间覆盖的总毫秒数。
    """
    end, coverage = 0, 0
    for start, until in sorted(intervals):
        coverage += max(0, until - max(start, end))
        end = max(end, until)
    return coverage


def critical_paths(timeline, job_id, order):
    """用途 将纯依赖关键路径与受名额等待影响的调度关键链分开。
    参数 timeline 为完成的回放，job_id 为案件，order 为拓扑顺序。
    返回值 纯依赖时间、实际关键链、节点时钟以及各阶段贡献。
    """
    lengths, previous = {}, {}
    for identifier in order:
        node = timeline.timed_nodes[job_id, identifier]
        dependencies = node["dependsOn"]
        lengths[identifier] = (node["durationMs"] + node.get("delayMs", 0)
                               + max((lengths[parent] for parent in dependencies), default=0))
        previous[identifier] = max(
            dependencies, key=lambda parent: (timeline.times[job_id, parent][2], parent),
            default=None)
    endpoint = timeline.jobs[job_id]["endpointId"]
    path, steps, stages = [], [], Counter()
    identifier = endpoint
    while identifier is not None:
        path.append(identifier)
        node = timeline.timed_nodes[job_id, identifier]
        ready, start, finish = timeline.times[job_id, identifier]
        step = {"id": identifier, "stage": node["stage"], "readyMs": ready,
                "startedMs": start, "completedMs": finish, "dependency": previous[identifier]}
        if node["kind"] == "model":
            first = node.get("firstContentMs")
            step.update(taskId=node["taskId"], reason=node["reason"], status=node["status"],
                        firstContentMs=None if first is None else start + first,
                        httpEndMs=start + node["httpMs"], slotReleasedMs=start + node["holdMs"])
        steps.append(step)
        stages[node["stage"]] += finish - ready + node.get("delayMs", 0)
        identifier = previous[identifier]
    return lengths[endpoint], list(reversed(path)), list(reversed(steps)), dict(stages)


def record_attempt(metrics, node, intervals, times, saturated):
    """用途 汇总所有实发请求，包括超时、重试和未知 Token。
    参数 metrics 为案件结果，node 为请求，intervals 为按阶段缓存的区间，
    times 为就绪、开始及完成时间，saturated 为同案两个名额占满的区间。
    返回值 无。
    """
    ready, start, _ = times
    job_wait = sum(max(0, min(start, end) - max(ready, begin)) for begin, end in saturated)
    interval = start, start + node["httpMs"]
    intervals[node["stage"]].append(interval)
    metrics["httpWorkMs"] += node["httpMs"]
    metrics["jobWaitMs"] += job_wait
    metrics["globalWaitMs"] += start - ready - job_wait
    metrics["queueByReason"][node["reason"]] += start - ready
    metrics["attempts"] += 1
    for direction, title in (("input", "Input"), ("output", "Output")):
        tokens = node[direction + "Tokens"]
        if tokens is None:
            metrics["tokens"][f"unknown{title}Attempts"] += 1
        else:
            metrics["tokens"][f"known{title}"] += tokens
    status = node["status"]
    if status != "ok":
        metrics["failures"][status] += 1
    metrics["attemptReasons"][node["reason"]] += 1
    metrics["subcheckWork"] += len(node["subchecks"])
    if node["reason"] == "repeated_completed":
        metrics["avoidableSubcheckWork"] += len(node["subchecks"])


def job_metrics(timeline, job_id):
    """用途 汇总单案及各阶段的业务终点、等待、用量和关键路径。
    参数 timeline 为完成的调度记录，job_id 为案件运行标识。
    返回值 可进入配对 A/B 评估的案件统计。
    """
    job, order = timeline.jobs[job_id], timeline.orders[job_id]
    endpoint_time = timeline.times[job_id, job["endpointId"]][2]
    metrics = {key: 0 for key in DURATION_FIELDS}
    metrics.update(caseId=job["caseId"], terminal=job["terminal"],
                   wallMs=endpoint_time - job["arrivalMs"], attempts=0, subcheckWork=0,
                   avoidableSubcheckWork=0, tokens=dict.fromkeys(TOKEN_FIELDS, 0),
                   resultIdentity=job.get("resultIdentity"),
                   failures=Counter(), attemptReasons=Counter(), queueByReason=Counter())
    intervals, stage_times, work_windows = defaultdict(list), defaultdict(list), defaultdict(list)
    citations, first_queue = defaultdict(dict), None
    for identifier in order:
        node = timeline.timed_nodes[job_id, identifier]
        times = timeline.times[job_id, identifier]
        stage_times[node["stage"]].append(times)
        if node["kind"] == "model":
            record_attempt(metrics, node, intervals, times, timeline.saturated[job_id])
            work = node.get("workIdentity", node["taskId"])
            work_windows[work].append((times[1], times[1] + node["holdMs"]))
            citations[node["taskId"]][node["attempt"]] = node.get("citationOutcome")
            if first_queue is None or times[1] < first_queue[1]:
                first_queue = times
    if first_queue is not None:
        metrics["firstQueueMs"] = first_queue[1] - first_queue[0]
    metrics["resumeQueueMs"] = metrics["queueByReason"]["continue"]
    metrics["httpUnionMs"] = interval_union(value for group in intervals.values() for value in group)
    dependency, path, steps, stage_critical = critical_paths(timeline, job_id, order)
    metrics.update(dependencyCriticalMs=dependency, criticalPath=path, criticalSteps=steps,
                   concurrentDuplicateDispatches=concurrent_duplicates(work_windows),
                   peakJobSlots=peak_overlap(row for rows in work_windows.values() for row in rows),
                   peakSharedSlots=timeline.peak_active, sharedCapacity=timeline.capacity,
                   citationFirst=Counter(attempts[1] or "unreported" for attempts in citations.values()),
                   citationFinal=Counter(attempts[max(attempts)] or "unreported"
                                         for attempts in citations.values()))
    metrics["stages"] = {
        stage: {"wallMs": max(end for _, _, end in times) - min(ready for ready, _, _ in times),
                "httpUnionMs": interval_union(intervals[stage]),
                "criticalMs": stage_critical.get(stage, 0)}
        for stage, times in stage_times.items()
    }
    return metrics


def peak_overlap(intervals):
    """用途 依据名额起止事件核算观测并发峰值。
    参数 intervals 为半开规则的名额占用时间段。
    返回值 同时占位的峰值，零宽度事件不建立并发区间。
    """
    events = sorted(point for start, end in intervals if end > start
                    for point in ((start, 1), (end, -1)))
    active, peak = 0, 0
    for _, delta in events:
        active += delta
        peak = max(peak, active)
    return peak


def concurrent_duplicates(work_windows):
    """用途 统计精确职责仍有在途请求时的第二次及后续派发。
    参数 work_windows 为职责身份和每次尝试的开始到名额结算区间。
    返回值 连续结算不重叠，重叠派发的请求次数。
    """
    duplicates = 0
    for intervals in work_windows.values():
        settled = 0
        for start, end in sorted(intervals):
            if end > start:
                duplicates += start < settled
                settled = max(settled, end)
    return duplicates


def replay_jobs(jobs, capacity, slowdowns=(), *, policy="fifo_eligible"):
    """用途 在单案双并发与共享全局名额下重放一组案件。
    参数 jobs 为同场景同种子的案件，capacity 为全局容量，slowdowns 为共享变慢时窗，
    policy 为注册准入策略。
    返回值 按案件运行编号索引的回放结果，非法图抛出 ValueError。
    """
    return Timeline(capacity, jobs, slowdowns, policy).play()


def quantiles(values):
    """用途 计算完整样本的 P50 与最近秩 P95。
    参数 values 为有限毫秒数或配对差值。
    返回值 P50/P95 字典，空样本的两值为 None。
    """
    if not values:
        return {"p50": None, "p95": None}
    ordered = sorted(values)
    return {"p50": median(ordered), "p95": ordered[ceil(0.95 * len(ordered)) - 1]}


def summarize(jobs):
    """用途 汇总同臂完整终态和资源账单。
    参数 jobs 为全部终止案件，包含失败和达到观察截止时间的案件。
    返回值 未完成数、阶段指标、用量以及 P50/P95。
    """
    terminals = Counter(job["terminal"] for job in jobs)
    fields = ("attempts", "subcheckWork", "avoidableSubcheckWork",
              "concurrentDuplicateDispatches")
    result = {key: sum(job[key] for job in jobs) for key in fields}
    result.update({key: quantiles([job[key] for job in jobs]) for key in DURATION_FIELDS})
    result["totalsMs"] = {key: sum(job[key] for job in jobs)
                          for key in ("httpWorkMs", "httpUnionMs", "jobWaitMs", "globalWaitMs")}
    for key in ("failures", "attemptReasons", "queueByReason", "citationFirst", "citationFinal"):
        counts = Counter()
        for job in jobs:
            counts.update(job[key])
        result[key] = dict(counts)
    result["citationRates"] = {key: citation_rate(result[key])
                               for key in ("citationFirst", "citationFinal")}
    result["tokens"] = {key: sum(job["tokens"][key] for job in jobs) for key in TOKEN_FIELDS}
    result["peakJobSlots"] = max(job["peakJobSlots"] for job in jobs)
    result["peakSharedSlots"] = max(job["peakSharedSlots"] for job in jobs)
    result["capacityExceeded"] = any(job["peakJobSlots"] > 2 or
                                     job["peakSharedSlots"] > job["sharedCapacity"] for job in jobs)
    result["unfinished"] = len(jobs) - terminals["stable"]
    result["terminals"] = dict(terminals)
    stages = sorted({stage for job in jobs for stage in job["stages"]})
    result["stages"] = {stage: {
        name: quantiles([job["stages"].get(stage, {}).get(name, 0) for job in jobs])
        for name in ("wallMs", "httpUnionMs", "criticalMs")} for stage in stages}
    return result


def citation_rate(counts):
    """用途 汇报实采引用检查的成功率，未上报单列。
    参数 counts 为已验证、无效和未上报的计数。
    返回值 已采集结果中的成功率，无有效分母时为 None。
    """
    verified = counts.get("verified", 0)
    known = verified + counts.get("invalid", 0)
    return verified / known if known else None


def relative(baseline, candidate):
    """用途 计算相对变化并明确零基线的边界。
    参数 baseline 与 candidate 为同口径 A、B 数值。
    返回值 变化比例，无法计算有限变化时为 None。
    """
    if baseline:
        return (candidate - baseline) / baseline
    return 0.0 if candidate == 0 else None


def paired_p95(baseline, candidate, field, bootstrap, seed):
    """用途 按基础合成案件聚类重采样成对的 P95。
    参数 baseline、candidate 为运行结果，field 为时长指标，bootstrap、seed 为注册抽样数和种子。
    返回值 P95 点估计、单侧 95% 上界和聚类数，零基线回退记为无穷。
    """
    clusters = defaultdict(list)
    for key, row in sorted(baseline.items()):
        clusters[row["caseId"]].append((row[field], candidate[key][field]))
    population = list(clusters.values())
    rng = Random(seed)
    changes = []
    for _ in range(bootstrap):
        pairs = [pair for group in rng.choices(population, k=len(population)) for pair in group]
        a, b = zip(*pairs)
        change = relative(quantiles(a)["p95"], quantiles(b)["p95"])
        changes.append(float("inf") if change is None else change)
    a, b = ([job[field] for job in arm.values()] for arm in (baseline, candidate))
    upper = quantiles(changes)["p95"]
    return {"relativeChange": relative(quantiles(a)["p95"], quantiles(b)["p95"]),
            "upperOneSided95": upper if upper != float("inf") else None,
            "clusters": len(population), "bootstrapSamples": bootstrap}


def target_cohort(baseline, candidate, targets):
    """用途 从注册目标中筛选两臂有等效业务结果和模型调用证据的同一批运行。
    参数 baseline、candidate 为成对的逐案结果，targets 为冻结的基础案件编号。
    返回值 可用于目标 P50 的运行编号及逐案排除原因，所有运行仍可用于总体 P95。
    """
    eligible, excluded = [], {}
    for key, before in baseline.items():
        if before["caseId"] not in targets:
            continue
        after = candidate[key]
        reasons = []
        if before["terminal"] != "stable" or after["terminal"] != "stable":
            reasons.append("terminal_not_stable")
        if before["resultIdentity"] != after["resultIdentity"]:
            reasons.append("different_output")
        if before.get("scoredSnapshotMatches") is False or after.get("scoredSnapshotMatches") is False:
            reasons.append("unbound_stable_result")
        if not before["attempts"] or not after["attempts"]:
            reasons.append("no_model_attempt")
        if reasons:
            excluded[key] = reasons
        else:
            eligible.append(key)
    return eligible, excluded


def target_medians(jobs):
    """用途 为事先筛选的等效目标运行计算整案和跨材料 P50。
    参数 jobs 为同一臂中通过配对核对的案件运行结果。
    返回值 可进行等效性能比较的运行数及对应 P50，空组的耗时为 None。
    """
    cross = [job["stages"].get("grade", {}).get("wallMs", 0) for job in jobs]
    return {"jobs": len(jobs), "wallP50": quantiles([job["wallMs"] for job in jobs])["p50"],
            "crossMaterialP50": quantiles(cross)["p50"]}


def performance_report(baseline, candidate, targets, *, bootstrap, seed):
    """用途 以同组输出终态、全部尝试及冻结目标的性能门槛比较两臂。
    参数 baseline、candidate 为 A/B 逐案结果，targets 为目标案件集合，bootstrap、seed 为重采样配置。
    返回值 场景指标、匹配异常及逐项门槛。
    """
    if not baseline or baseline.keys() != candidate.keys():
        raise ValueError("两臂须保留相同的全量案件运行集合")
    integer(bootstrap, "bootstrapSamples", 1)
    a, b = summarize(list(baseline.values())), summarize(list(candidate.values()))
    different = [key for key in baseline if baseline[key]["terminal"] != candidate[key]["terminal"]]
    different_outputs = [key for key in baseline
                         if baseline[key]["resultIdentity"] != candidate[key]["resultIdentity"]]
    unbound = [key for key in baseline if baseline[key].get("scoredSnapshotMatches") is False or
               candidate[key].get("scoredSnapshotMatches") is False]
    censored = any(arm["terminals"].get("incomplete", 0) for arm in (a, b))
    regressions = [key for key in baseline if Counter(candidate[key]["failures"]) -
                   Counter(baseline[key]["failures"])]
    unaffected = [key for key, row in baseline.items() if row["caseId"] not in targets and
                  candidate[key]["attempts"] > row["attempts"]]
    eligible, excluded = target_cohort(baseline, candidate, targets)
    a_target, b_target = (target_medians([arm[key] for key in eligible])
                          for arm in (baseline, candidate))
    scheduled_targets = len(eligible) + len(excluded)
    changes = {field: paired_p95(baseline, candidate, field, bootstrap, seed)
               for field in ("wallMs", "globalWaitMs")}
    target_change = {key: relative(a_target[key], b_target[key]) if a_target["jobs"] else None
                     for key in ("wallP50", "crossMaterialP50")}
    unknown = any(arm["tokens"][field] for arm in (a, b) for field in TOKEN_FIELDS[2:])
    known = [sum(arm["tokens"][field] for field in TOKEN_FIELDS[:2]) for arm in (a, b)]
    checks = {
        "sameTerminal": not different, "sameOutput": not different_outputs,
        "noObservationCutoffs": not censored, "noNewAttemptFailures": not regressions,
        "noConcurrentDuplicateWork": b["concurrentDuplicateDispatches"] == 0,
        "concurrencyWithinCapacity": not (a["capacityExceeded"] or b["capacityExceeded"]),
        "unaffectedNoNewRequests": not unaffected,
        "noRepeatedCompletedWork": b["attemptReasons"].get("repeated_completed", 0) == 0,
        "wallP50AtLeast2Percent": target_change["wallP50"] is not None
        and target_change["wallP50"] <= -0.02,
        "crossMaterialP50AtLeast10Percent": target_change["crossMaterialP50"] is not None
        and target_change["crossMaterialP50"] <= -0.10,
        "knownTotalTokensDoNotIncrease": None if unknown else known[1] <= known[0],
    }
    if any("scoredSnapshotMatches" in row for row in baseline.values()):
        checked = any(row["terminal"] == "stable" for arm in (baseline, candidate)
                      for row in arm.values())
        checks["stableResultsMatchScoredSnapshots"] = not unbound if checked else None
    for field, change in changes.items():
        upper = change["upperOneSided95"]
        checks[field + "P95Within1Percent"] = upper is not None and upper <= 0.01
    return {"jobsPerArm": len(baseline), "baseline": a, "candidate": b,
            "targetJobs": scheduled_targets, "targetCoverage": scheduled_targets / len(baseline),
            "target": {"baseline": a_target, "candidate": b_target, "relativeChange": target_change,
                       "excludedRuns": excluded},
            "p95": changes, "differentTerminalJobs": different,
            "differentOutputJobs": different_outputs, "unboundStableOutputJobs": unbound,
            "newFailureJobs": regressions,
            "unaffectedExtraRequestJobs": unaffected, "checks": checks}
