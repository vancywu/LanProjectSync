# 工作计划：多链路调度升级与 Fluent 界面迁移

本计划把 [SCHEDULING.md](SCHEDULING.md) 与 [UI-FLUENT.md](UI-FLUENT.md) 的结论落成可执行排期。假设 1 名开发者投入，单人顺序执行约 6 周；若能两人并行（后端调度 / 前端界面），约 4 周。估时单位为“人日”，含自测，不含等待真机环境的时间。

## 0. 目标

| 目标 | 可验证结果 |
|---|---|
| 多链路调度更可靠 | 非对称双上行场景有效吞吐提升 ≥20%，对称/单链路回退 ≤5%；失败注入 3 秒内恢复推进 |
| 调度可解释 | 同步页能显示每条路径的速率、样本年龄、份额与当前选择原因 |
| 界面符合 Fluent 2 | 亮/暗两套视觉过清单；无功能/无障碍回归；CSS 增量 ≤15 KB |
| 不破坏既有承诺 | 现有协议、续传、快照、批量包、增量传输语义不变；`verify.ps1 -Full` 全绿 |

## 1. 里程碑总览

| 周 | 里程碑 | 主要交付 | 依赖 | 退出条件 |
|---|---|---|---|---|
| W1 | M0 基线 | 现状压测数据、模拟器骨架、设计令牌草案 | 无 | 有“改造前”对照数字；模拟器能跑通现行 ECF |
| W1–W2 | S1 计量层 | `multipath_meter.go`、TTFB/背压过滤、窗口速率 | M0 | 单测覆盖；速率误差 <5% |
| W2–W3 | S2 ECF v2 | 死区、有界探索、共享瓶颈先验、失效归因、参数表 | S1 | 模拟器 4 项断言通过；旧测试不回归 |
| W3 | S3 跨任务记忆 | `pathQuality` 存储、TTL、绑定代次 | S2 | 第二次同步命中冷启动样本 |
| W3 | S4 Windows 绑定 | 逐路径 `IP_UNICAST_IF`（best-effort） | 无（可并行） | 双网卡同网段出口符合预期 |
| W3–W4 | S5 遥测与界面 | `scheduling` 状态块、同步页路径卡 | S2 | UI 数字与内部一致 |
| W4–W6 | F1 Fluent 阶段 A/B | 令牌层、10 个原语、外壳 8 个组件 | M0 | 亮/暗对比度抽检通过 |
| W5–W6 | F2 Fluent 阶段 C | 5 个页面 + 5 个工作区组件外观 | F1 | 截图清单通过，E2E 全绿 |
| W6 | V1 验证与收尾 | 真机矩阵报告、文档、变更说明 | S2–F2 | 第 5 节门槛全部达成 |

## 2. 任务分解

### M0 基线（1 人日）

1. 用当前构建在两台机器上跑一次 4 GiB 多文件同步，记录吞吐/耗时/CPU（单链路基线）。
2. 在 `multipath_acquire.go` 旁加临时调试输出或写一次性测试，抓取“每路实际字节”作为改造前参考。
3. 在 `multipath_sim_test.go` 建模拟器骨架：假时钟、链路模型、四种策略入口（轮询/ECF v1 先用桩）。
4. 收集 3 张现有界面截图（同步页、文件页、历史页）作为改版前对照。

### S1 计量层（2–3 人日）

- 新增 `internal/engine/multipath_meter.go`：`meteredTransport` 包装 `http.RoundTripper`，按 binding 记录 `sentAt/firstByteAt/bodyBytes`；`rateWindow` 每 500 ms 结算一次。
- 过滤规则：`Δbytes==0`、`TTFB > 0.5×窗口`、调用方标记背压（批量包解压/落盘阶段）→ 丢弃窗口。
- `transferPath` 增加 `rateEWMA / lastSampleAt / samples / suspect`；保留旧字段以便回退。
- 测试：合成传输（固定速率、首字节延迟、突发）验证估计误差；背压窗口不进入 EWMA。
- 验收：`go test ./internal/engine -run TestPathMeter` 通过；`-race` 无告警。

### S2 ECF v2（4–5 人日）

- 打分改为 `(inFlightBytes + requestBytes)/rate_eff + rtt`，`rate_eff` 含时效衰减与 `group_share` 先验。
- 死区 10%；强制换路条件（失败/冷却/饿死）；原因计数。
- 有界探索：每路径 1 个在途探索、全局 1 条探索路径、排队 <2 不探索。
- 失效归因：`link` / `peer` 分类；对比证据 ≥2 次进冷却阶梯。
- 常量集中到 `multipath_tuning.go`（含 ECF v1 回退开关）。
- 测试：打分表驱动、死区不抖动（同分序列稳定）、探索上界、共享瓶颈折半、失败归因不误伤。
- 验收：模拟器四项断言；现有 `TestTransferPathScheduler*` / `TestUnmeasuredWirelessPathGetsExploration` 全绿（必要时同步更新期望）。

### S3 跨任务记忆（2 人日）

- `Service` 增加 `pathQuality`（`map[binding]quality`、TTL 10 min、上限 256、`retain`）。
- `DiscoverTransferPaths` 继承；`Close` 写回；网卡重建清理旧绑定。
- 测试：继承、过期、重绑定代次、容量上限淘汰。

### S4 Windows 绑定（1–2 人日）

- `newClient` 或新增 `BindInterface(index)`：在 `Dialer.Control` 里设置 `IP_UNICAST_IF`（IPv4 网络字节序）/ `IPV6_UNICAST_IF`（主机字节序）。
- 失败语义：仅记录 `multipath.bind_fallback` 警告，不阻断连接（与 HypoMux 的“失败即拨号失败”不同，我们优先可用性）。
- 测试：`network_bind_test.go` 增加“设置了索引但 setsockopt 失败仍能连接”的用例；真机验证双网卡同网段。

### S5 遥测与界面（2–3 人日）

- engine：`Progress` 或独立 `Status.Scheduling` 字段（仅 transfer 阶段、路径 ≥2 时填充）。
- app/control：透出到 Wails 绑定与浏览器模式 JSON。
- 前端：`SyncPage.vue` 增加“多链路”卡片（每路速率条、样本年龄、状态徽章），沿用现有 TransferRow 样式。
- 测试：Go 侧序列化快照；前端 `useTransferQueue.spec.ts` 增加遥测解析用例。

### F1 Fluent 阶段 A/B（4–6 人日）

- `src/theme/fluent/tokens.css`：亮/暗语义令牌（值可取自 `@fluentui/tokens@1.0.0-alpha.24`，或 vendor 令牌表规避 alpha）。
- 重写 `components/ui/` 10 个原语的外观；统一焦点环；拆动效规则。
- 外壳 8 个文件按 §4.2 清单调版式（只改样式与少量结构，不改逻辑）。
- 验收：对比度脚本通过；`npm run build`、vitest、截图对比通过。

### F2 Fluent 阶段 C（4–5 人日）

- 5 个页面 + 5 个工作区组件外观；优先 `SyncPage` 与 `HistoryPage`（信息密度最高，最能暴露问题）。
- `FilesPage` 只动工具栏/面包屑/列表外观，不触碰虚拟化与选择逻辑（`useExplorerSelection` / `lib/explorer`）。
- 验收：E2E 全绿；键盘可达性清单通过；无组件逻辑改动导致的回归。

### V1 验证与收尾（3–5 人日）

- 模拟器对照表（轮询 / v1 / v2 / 最佳单链路）。
- 真机矩阵（第 5 节）；失败注入；连续两次同步验证跨任务记忆。
- 文档：更新 `TRANSFER.md` 多路径小节、`PERFORMANCE.md` 数据、`CHANGELOG.md`。
- 收尾：确认 kill switch 默认值；删除临时调试代码。

## 3. 依赖与并行

```text
调度：M0 → S1 → S2 → S3 → V1
                └→ S5 → V1
      S4（独立，可并行）→ V1
界面：M0 → F1 → F2 → V1
```

- 单人：M0→S1→S2→S3→S4→S5→F1→F2→V1（约 28–36 人日，6 周含缓冲）。
- 双人：A 负责 S1–S5（后端），B 负责 F1–F2（前端，F2 的同步页路径卡等 S5 的字段）；S4 由 A 穿插。

## 4. 变更管理与回滚

| 变更 | 开关 | 回滚 |
|---|---|---|
| 调度算法 | 环境变量 `LPS_MULTIPATH_SCHEDULER=ecf1` | 改环境变量即回退到 v1 评分与失效处理，计量与遥测保留 |
| 跨任务记忆 | 环境变量 `LPS_MULTIPATH_QUALITY=off` | 关闭后等价 S2 行为（采样继续，只是不跨任务复用） |
| `IP_UNICAST_IF` | 环境变量 `LPS_MULTIPATH_BIND=off` | 失败本身不阻断，开关仅用于排查 |
| 界面令牌 | 删除 `main.ts` 里的两行 import | 令牌文件独立，无运行时开关 |

发布策略：先出“实验版”给双网卡用户（遥测可见），收集 1–2 周数据后再决定默认值；界面迁移不涉及协议，可与调度版本解耦发布。

## 5. 验收门槛（Definition of Done）

状态说明：**[完成] / [部分] / [跳过]**；跳过项均为用户明确要求（不做真机验证、不发布）。

**调度**

- [x] **[完成]** 模拟器：100/20 非对称交付 858.2 MiB（最佳单链路 715.3 MiB，1.20×）、对称利用率 100% 且两路 105/105、主导路径切换 0.07 次/秒、探索租约并发 ≤1。原“≥1.15× 轮询”口径已按 SCHEDULING.md 5.1 节修正为“最佳单链路”。
- [ ] **[跳过]** 真机：双上行 ≥20% 提升、单链路回退 ≤5%、拔线 3 s 恢复、冷启动样本命中。
- [ ] **[部分]** 遥测误差 ≤15%：字段已落地；误差需要真机网卡计数器核对，随真机验证补。
- [x] **[部分]** 质量：新增 8 个测试文件覆盖打分/死区/探索/归因/TTL/绑定/遥测/模拟；`go vet ./...` 与 `go test ./...`（完整套件）全绿。`-race` **无法执行**（本机没有 C 编译器，cgo 不可用），已用 `-count=10` 重复跑与并发绑定用例替代。

**界面**

- [x] **[完成]** 亮/暗对比度：正文 15.5:1 / 16.5:1，次要文字 6.2:1 / 11.3:1；`scripts/contrast.mjs` 22 组全过；焦点环统一 2 px。
- [ ] **[部分]** 截图清单：已用临时 Playwright 脚本截取总览/同步/文件/历史/设置/深色同步 6 张并逐张检查（会话目录 `ui-review/`）；终端工作区与逐像素基线仍需用户手工确认。
- [x] **[完成]** 构建 + 13 个 vitest 文件（134 用例）+ Playwright E2E（7 项）全绿；无新增运行时依赖；CSS 增量约 2.7 KB gzip（预算 15 KB）。
- [ ] **[部分]** 键盘：已统一 `:focus-visible` 焦点环；Tab 顺序与焦点陷阱未逐项走查。

## 6. 风险登记

| 风险 | 概率 | 影响 | 缓解 |
|---|---|---|---|
| 真机吞吐退化（HypoMux 同类前车之鉴） | 中 | 高 | kill switch + 遥测 + 先实验后默认；不接受“仅模拟通过” |
| 双网卡环境不具备 | 中 | 高 | 提前确认硬件；无环境时只发布实验版、不宣称收益 |
| 令牌迁移破坏暗色对比度 | 中 | 中 | 阶段 A 先做对比度脚本，再改页面 |
| `FilesPage` 外观改动引入交互回归 | 中 | 中 | 只改样式层；E2E 覆盖多选/拖拽/右键 |
| 计量层影响吞吐 | 低 | 中 | 原子计数 + 窗口结算；基准测试对比调度开销 |

## 7. 仍需确认的问题（已按默认选择执行）

1. **Fluent 目标**：已选路线 A（Fluent 2 令牌 + 现有 Vue 组件），未引入 React。
2. **默认值**：ECF v2 默认开启，保留 `LPS_MULTIPATH_SCHEDULER=ecf1` 回退。
3. **验证硬件**：本轮不做真机验证；有双上行环境时再补跑 5.2 矩阵。
4. **人力**：单人顺序执行，实际按 S1→S5→F1→F2→V1 推进。
5. **发布节奏**：不发布、不提交，等用户手工测试后再决定。

## 8. 执行记录（2026-10-29）

- 后端新增/修改：`multipath_meter.go`、`multipath_acquire.go`、`multipath_quality.go`、`multipath_telemetry.go`、`multipath_switches.go`、`socket_windows.go`、`socket_other.go`、`client.go`、`multipath.go`、`multipath_probe.go`、`client_transfer.go`、`model.go`；新增 8 个测试文件。
- 前端：`theme/fluent/{tokens,components}.css`、`main.ts`、`App.vue`、`api.ts`、`style.css`、`scripts/contrast.mjs`。
- 验证：`go vet ./...`、`go test ./...`（完整套件）、`npm run build`、vitest（13 文件 134 用例）、Playwright E2E（7 项）、`node scripts/contrast.mjs` 全部通过；多路径测试 `-count=10` 无抖动。
- 界面走查：临时 Playwright 脚本截取总览、同步、文件、历史、设置与深色同步页，逐张检查版式、对比度与多链路徽标，未发现遮挡或错位。
- 未做：真机矩阵、逐像素截图基线、键盘逐项走查、`-race`（缺 C 编译器）、发布与提交。