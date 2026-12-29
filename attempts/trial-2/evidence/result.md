# trial-2 结果报告（SlidingWindow 性能优化）

## 结论

**达标（PASS）。** 最终实现相对基线：wall 0.200x、dispatch 0.201x、分配字节 0.197x、p99 0.290x，全部满足题目阈值；公开 seed 与额外 9 个 seed 的 digest 均与重建基线一致，可见测试、差分测试与全量测试通过。

## 最终实测（真实 `go test` 输出）

来源：`evidence/bench.log`（`go test ./flow -run TestWindowBench -v -count=1`，seed=14263）。基线为首轮未修改代码的本机实测。

| 指标 | 基线 | 最终 | 比值 | 要求 | 结论 |
| --- | ---: | ---: | ---: | ---: | --- |
| wall_ns | 952,222,200 | 190,326,200 | 0.200x | — | — |
| dispatch_ns | 758,589,600 | 152,761,100 | 0.201x | ≤0.40x | PASS |
| alloc_bytes | 1,159,845,944 | 228,445,552 | 0.197x | ≤0.30x | PASS |
| p99_ns | 24,015,800 | 6,965,800 | 0.290x | ≤0.60x | PASS |
| median_ns | 12,010,700 | 2,512,200 | 0.209x | — | — |

两次运行的 `windows=60`、`events=5763245`、`ooo=0`，bench digest 均为 `adc5094634582807425ce1a800ebfd8ec88532eaf49509fa656b444d5afda1dd`。

### 与基线的交错复测（4 轮，`evidence/compare.log`）

每轮依次跑重建基线与候选，基线源码由最初读取的原始实现重建在 `evidence/_baseline-ws`（其 digest 与题面公开值一致）。

| 轮次 | wall 比 | dispatch 比 | alloc 比 | p99 比 |
| --- | ---: | ---: | ---: | ---: |
| 1 | 0.164 | 0.158 | 0.197 | 0.195 |
| 2 | 0.190 | 0.187 | 0.197 | 0.237 |
| 3 | 0.209 | 0.194 | 0.197 | 0.291 |
| 4 | 0.177 | 0.168 | 0.197 | 0.208 |

四轮最差值为 wall 0.209x、dispatch 0.194x、alloc 0.197x、p99 0.291x，均显著低于阈值，说明结果不是单次测量波动。

## 正确性证据

- 公开 seed（`evidence/digest.log`，`WB_SEEDS=14263,7,4242,...`）：
  - 14263 → `57a85ba9a0294b41ab40d9c4f3af2a527f58787de9c5d32a672e846ba2a1995a`（与题面一致）
  - 7 → `49e4ddb62332bb07f360d993f49f04d55597a852d946a8f90ae170a22d17674c`（与题面一致）
  - 4242 → `126d8843bf840a21a4ecac0e5ca22c51008c7e83a010a725da472b0398c14f5d`（与题面一致）
- 额外 9 个 seed（1,2,3,4,5,99,12345,31337,999983）候选与基线逐行一致，见 `evidence/hidden-baseline.log` 与 `evidence/hidden-candidate.log`（除测试耗时行外无差异）。
- `evidence/visible-tests.log`：可见测试 10 项全部 PASS。
- `evidence/all-tests.log`：`go test ./... -count=1` 通过；`go vet ./...` 通过（`evidence/vet.log`）。
- 新增 `flow/sliding_window_opt_test.go`：
  - 相同 eventTime 在“已有前缀 vs 新增尾部”之间保持到达顺序（stable）；
  - 跨 UnixNano 溢出点（2262 年）使用基数排序路径，超宽时间范围与带单调时钟的 `time.Now()` 走 `time.Time` 比较回退；
  - 随机差分测试逐轮对照朴素参考实现（窗口内容、剩余队列、lowerBoundary 全一致）。

## 实现思路（最终版，仅改 `flow/sliding_window.go` + 新增测试）

1. **不再每个 tick 全量排序**：`SlidingWindow` 增加 `sortedLen`，记录 `queue` 已排序前缀长度。生产者只向尾部 append，所以每次 `dispatchWindow` 只处理 `queue[sortedLen:]` 的新到达段。
2. **新增尾部的稳定排序**：
   - 对无单调时钟、时间范围可编码的 eventTime，用 LSD 基数排序：键为 `(Unix 秒 - 该批最小秒) * 1e9 + 纳秒`，使用 10-bit 桶、稳定的多趟计数排序；保留原始下标保证并列稳定。
   - 该键以秒为基准，不依赖 `UnixNano`，因此可正确跨 2262 年溢出点；范围超过 uint64 纳秒编码、或存在单调时钟读数时，回退到基于原始下标打破并列的 `sort.Sort` 比较排序。
3. **只合并重叠中间段**：排序尾部后，用二分查找确定前缀中第一个大于尾部最小值的下标 `a`、尾部中第一个不小于前缀最大值的下标 `b`。`queue[:a]` 与 `queue[s+b:]` 已处于最终位置，只需将 `queue[a:s]` 与 `queue[s:s+b]` 稳定归并到复用缓冲区再拷回 `queue[a:s+b]`。避免每 tick 复制/合并整个约十余万元素的队列。
4. **窗口提取用二分查找**：`extractWindowElements` 用 `sort.Search` 找到 `eventTime <= upperBoundary` 的窗口前缀（输出）和 `eventTime > newLowerBoundary` 的保留后缀；只分配恰好 `windowLen` 个 `T` 的输出切片（基线按整个 backlog 容量分配）。
5. **丢弃前缀不再重新分配**：保留后缀通过 `copy` 回队首并截断，保留 `queue` 底层数组容量，避免 harness 下一轮 append 频繁扩容；输出仍在下游非空时发送，`lowerBoundary` 推进、`AllowedLateness`/`EmitPartialWindow`/空输入语义未改。
6. **公开 API 与内部字段**：`SlidingWindowOpts`、`timedElement`、`queue`、`lowerBoundary`、`calculateWindowStart` 等保持原名与含义；新增字段仅是本实现的缓存/暂存。

## 尝试轮次与失败点

| 轮次 | 方案摘要 | wall_ns | dispatch_ns | alloc_bytes | p99_ns | 结果 |
| --- | --- | ---: | ---: | ---: | ---: | --- |
| 基线 | 每 tick 全量 `sort.Slice` + 全量复制剩余队列 | 952,222,200 | 758,589,600 | 1,159,845,944 | 24,015,800 | — |
| v1 | `sortedLen` + `sort.Stable` 尾部 + 全量归并到 scratch 并交换缓冲区 | 578,437,200 | 513,380,400 | 326,889,584 | 16,917,100 | 未达标：dispatch 0.677x、p99 0.704x |
| v2 | 尾部索引 pdqsort（原下标破并列）+ 归并后拷回 | 474,716,100 | 434,704,100 | 279,096,296 | 16,413,900 | 未达标：dispatch 0.573x、p99 0.683x |
| v3 | LSD 基数排序 + 交换缓冲区 + `reslice` 丢弃 | 251,336,000 | 219,727,600 | 313,389,104 | 13,301,900 | 达标但余量小：alloc 0.270x |
| v4 | v3 改为丢弃后 copy 回队首以保留 capacity | 258,504,600 | 245,332,900 | 213,366,080 | 12,809,400 | 达标：alloc 0.184x，dispatch 0.323x |
| v5（最终） | 只归并前缀/尾部重叠的中间段，避免整队搬移 | 190,326,200 | 152,761,100 | 228,445,552 | 6,965,800 | **全部达标** |

说明：中间轮次为当时单次实测（相对同一初始基线计算比值），仅用于说明演进；最终结论以 `bench.log` 和 `compare.log` 为准。

主要失败点与修正：
- `sort.Stable` 在每 tick 约 1 万新元素上开销很大（CPU 剖析显示 symMerge/swapRange 占 dispatch 采样的大头），改为稳定基数排序后消失；
- 交换两个队列缓冲区并 `reslice` 丢弃前缀，会让容量逐 tick 缩小、harness 的 append 与 scratch 反复扩容，导致分配偏高、GC 使 p99 抖动；改为重叠段归并 + 原位拷回并保留容量后稳定；
- 全量归并剩余队列仍是 O(backlog) 纯搬运，最后利用“新到达大多晚于前缀”的分布只合并重叠段，dispatch 再降约 37%。

## 已知假设/限制（诚实说明）

- `sortedLen` 依赖“每次 dispatch 之间 `queue` 只会在尾部 append”的契约，这正是 `windowbench_test.go`、上游 `stream` 以及可见测试的用法；若外部代码在一次 dispatch 之后把 `sw.queue` 整体替换为另一个未排序切片，缓存的前缀长度可能过期。首轮 `sortedLen=0`，新建实例/首次直接赋值 `queue` 后调用 dispatch 是安全的。
- 基数排序对带单调时钟读数的时间、或跨度超过约 584 年的时间范围回退到比较排序，语义与 `time.Time` 比较一致。
- p99 在 60 个 tick 的 harness 中实际取最大 tick（`len<100` 时取排序后最后一个），最终版仍有明显余量。

## 证据文件

- `result.md`：本报告
- `solution.diff`：相对基线的统一 diff（`flow/sliding_window.go` + 新增 `flow/sliding_window_opt_test.go`）
- `bench.log`、`digest.log`、`visible-tests.log`：题目要求的真实 go test 输出
- `compare.log`：与基线交错 4 轮
- `meta.json`：模型、起止时间、命令与耗时
- 辅助：`all-tests.log`、`vet.log`、`hidden-baseline.log`、`hidden-candidate.log`
