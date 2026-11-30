<script lang="ts">
  import { onMount } from "svelte";
  import {
    getClusterPerformance,
    type ClusterNodePerfSeries,
    type ClusterPerfSample,
  } from "../stores/api";
  import { persistentStore } from "../stores/persistent";
  import PerformanceChart from "../components/PerformanceChart.svelte";
  import SegmentedControl from "../components/SegmentedControl.svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import { RefreshCw, Server, Cpu, Thermometer, Zap, Activity } from "@lucide/svelte";

  const NODE_COLORS: Record<string, string> = {
    "node-alpha": "#3b82f6",
    "node-beta": "#f59e0b",
    "node-gamma": "#8b5cf6",
    "gpu-worker-gpu0": "#10b981",
    "gpu-worker-gpu1": "#059669",
    "gpu-worker-gpu2": "#6366f1",
    "gpu-worker-gpu3": "#ec4899",
  };

  const NODE_PILL_STYLE: Record<string, string> = {
    "node-alpha": "border-blue-500/45 bg-blue-500/15 text-blue-700 dark:text-blue-300",
    "node-beta": "border-amber-500/45 bg-amber-500/15 text-amber-700 dark:text-amber-300",
    "node-gamma": "border-violet-500/45 bg-violet-500/15 text-violet-700 dark:text-violet-300",
    "gpu-worker-gpu0": "border-emerald-500/45 bg-emerald-500/15 text-emerald-700 dark:text-emerald-300",
    "gpu-worker-gpu1": "border-emerald-500/45 bg-emerald-500/15 text-emerald-700 dark:text-emerald-300",
    "gpu-worker-gpu2": "border-indigo-500/45 bg-indigo-500/15 text-indigo-700 dark:text-indigo-300",
    "gpu-worker-gpu3": "border-pink-500/45 bg-pink-500/15 text-pink-700 dark:text-pink-300",
  };

  const WINDOWS = [
    { label: "5 分钟", ms: 5 * 60 * 1000 },
    { label: "15 分钟", ms: 15 * 60 * 1000 },
    { label: "1 小时", ms: 60 * 60 * 1000 },
  ] as const;

  const INTERVALS = [
    { label: "关闭", ms: 0 },
    { label: "10s", ms: 10000 },
    { label: "15s", ms: 15000 },
    { label: "30s", ms: 30000 },
  ] as const;

  let selectedWindow = persistentStore("perf-window-v2", 1); // default 15 min
  let selectedInterval = persistentStore("perf-refresh-interval-v2", 2); // default 15s
  let selectedNodeId = persistentStore<string>("perf-selected-node", "all");

  let nodes = $state<ClusterNodePerfSeries[]>([]);
  let collectedAt = $state("");
  let loading = $state(true);
  let refreshing = $state(false);
  let error = $state("");

  let pollTimer: ReturnType<typeof setInterval> | null = null;
  let visible = $state(true);
  let mounted = $state(false);

  function cutoffTime(): number {
    return Date.now() - WINDOWS[$selectedWindow].ms;
  }

  function formatTimeLabel(ts: string): string {
    try {
      return new Date(ts).toLocaleTimeString("zh-CN", {
        hour12: false,
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
      });
    } catch {
      return ts;
    }
  }

  async function loadAll(forceRefresh = false): Promise<void> {
    if (forceRefresh) refreshing = true;
    try {
      const resp = await getClusterPerformance({ refresh: forceRefresh });
      nodes = resp.nodes ?? [];
      collectedAt = resp.collected_at ?? "";
      error = "";
    } catch (cause) {
      error = cause instanceof Error ? cause.message : "无法加载集群性能数据";
    } finally {
      loading = false;
      refreshing = false;
    }
  }

  function startPolling() {
    stopPolling();
    const idx = Math.min($selectedInterval, INTERVALS.length - 1);
    const ms = INTERVALS[idx]?.ms ?? 0;
    if (ms <= 0) return;
    pollTimer = setInterval(() => {
      if (visible) void loadAll(false);
    }, ms);
  }

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  function handleVisibility() {
    visible = !document.hidden;
    if (visible && mounted) {
      void loadAll(false).then(() => startPolling());
    } else {
      stopPolling();
    }
  }

  function handleIntervalChange(i: number) {
    $selectedInterval = i;
    if (visible && mounted) startPolling();
  }

  onMount(() => {
    mounted = true;
    document.addEventListener("visibilitychange", handleVisibility);
    void loadAll(false).then(() => startPolling());
    return () => {
      mounted = false;
      stopPolling();
      document.removeEventListener("visibilitychange", handleVisibility);
    };
  });

  function filterWindow(samples: ClusterPerfSample[]): ClusterPerfSample[] {
    const cutoff = cutoffTime();
    return samples.filter((s) => new Date(s.timestamp).getTime() >= cutoff);
  }

  function latestSample(node: ClusterNodePerfSeries): ClusterPerfSample | null {
    return node.samples.length > 0 ? node.samples[node.samples.length - 1] : null;
  }

  let clusterNodes = $derived(nodes.filter((n) => n.pool !== "C"));
  let gpuWorkerNodes = $derived(nodes.filter((n) => n.pool === "C"));

  let isOverviewMode = $derived($selectedNodeId === "all" || $selectedNodeId === "gpu-all");
  let overviewNodes = $derived($selectedNodeId === "gpu-all" ? gpuWorkerNodes : clusterNodes);

  let activeNode = $derived(
    isOverviewMode ? null : (nodes.find((n) => n.id === $selectedNodeId) ?? null)
  );
  let activeIsVram = $derived(activeNode?.mem_kind === "vram");

  // --- Overview (cluster nodes or multi-GPU worker comparison) ---
  let overviewLabels = $derived.by(() => {
    let longest: ClusterPerfSample[] = [];
    for (const n of overviewNodes) {
      const f = filterWindow(n.samples);
      if (f.length > longest.length) longest = f;
    }
    return longest.map((s) => formatTimeLabel(s.timestamp));
  });

  function buildOverviewDatasets(extractor: (s: ClusterPerfSample) => number) {
    const len = overviewLabels.length;
    if (len === 0) return [];
    return overviewNodes.map((n) => {
      const f = filterWindow(n.samples);
      const data = f.map(extractor);
      while (data.length < len) data.unshift(0);
      return {
        label: n.pool === "D" ? n.name : `${n.name} (池${n.pool})`,
        data: data.slice(-len),
        borderColor: NODE_COLORS[n.id] ?? "#64748b",
      };
    });
  }

  let overviewMemPctDatasets = $derived(buildOverviewDatasets((s) => Number(s.mem_used_pct.toFixed(1))));
  let overviewGpuUtilDatasets = $derived(buildOverviewDatasets((s) => s.gpu_util_pct ?? 0));
  let overviewGpuTempDatasets = $derived(buildOverviewDatasets((s) => s.gpu_temp_c ?? 0));
  let overviewGpuPowerDatasets = $derived(buildOverviewDatasets((s) => s.gpu_power_w ?? 0));

  // --- Single Unit detail view ---
  let activeSamples = $derived(activeNode ? filterWindow(activeNode.samples) : []);
  let activeLabels = $derived(activeSamples.map((s) => formatTimeLabel(s.timestamp)));
  let activeLatest = $derived(activeNode ? latestSample(activeNode) : null);

  let singleMemDatasets = $derived.by(() => {
    if (activeSamples.length === 0) return [];
    return [
      {
        label: activeIsVram ? "已用显存 (GiB)" : "已用统一内存 (GiB)",
        data: activeSamples.map((s) => Number(s.mem_used_gb.toFixed(1))),
        borderColor: "#3b82f6",
      },
      {
        label: activeIsVram ? "可用显存 (GiB)" : "可用统一内存 (GiB)",
        data: activeSamples.map((s) => Number(s.mem_avail_gb.toFixed(1))),
        borderColor: "#10b981",
      },
    ];
  });

  let singleGpuUtilDatasets = $derived.by(() => {
    if (activeSamples.length === 0) return [];
    return [
      {
        label: "GPU 利用率 (%)",
        data: activeSamples.map((s) => s.gpu_util_pct ?? 0),
        borderColor: "#8b5cf6",
      },
      {
        label: activeIsVram ? "显存占用 (%)" : "统一内存占用 (%)",
        data: activeSamples.map((s) => Number(s.mem_used_pct.toFixed(1))),
        borderColor: "#3b82f6",
      },
    ];
  });

  let singleThermalDatasets = $derived.by(() => {
    if (activeSamples.length === 0) return [];
    return [
      {
        label: "GPU 温度 (°C)",
        data: activeSamples.map((s) => s.gpu_temp_c ?? 0),
        borderColor: "#ef4444",
      },
      {
        label: "GPU 功耗 (W)",
        data: activeSamples.map((s) => s.gpu_power_w ?? 0),
        borderColor: "#f59e0b",
      },
    ];
  });

  let singleLoadNetDatasets = $derived.by(() => {
    if (activeSamples.length === 0) return [];
    return [
      {
        label: "1 分钟负载",
        data: activeSamples.map((s) => s.load_1m),
        borderColor: "#10b981",
      },
      {
        label: "5 分钟负载",
        data: activeSamples.map((s) => s.load_5m),
        borderColor: "#f59e0b",
      },
      {
        label: "15 分钟负载",
        data: activeSamples.map((s) => s.load_15m),
        borderColor: "#ef4444",
      },
    ];
  });

  let singleNetDatasets = $derived.by(() => {
    if (activeSamples.length === 0) return [];
    return [
      {
        label: "接收 RX (MB/s)",
        data: activeSamples.map((s) => Number(s.net_rx_mbps.toFixed(2))),
        borderColor: "#06b6d4",
      },
      {
        label: "发送 TX (MB/s)",
        data: activeSamples.map((s) => Number(s.net_tx_mbps.toFixed(2))),
        borderColor: "#ec4899",
      },
    ];
  });
</script>

<div class="space-y-4 p-1 sm:p-2">
  <!-- Header & Global Controls -->
  <div class="flex flex-wrap items-center justify-between gap-3">
    <div>
      <h3 class="text-lg font-semibold">性能分析（集群与多卡 GPU 监测）</h3>
      <p class="text-xs text-muted-foreground sm:text-sm">
        每 15 秒并发采集各计算节点与多卡 GPU 时序指标（保留 1 小时历史）；支持分组总览对比及任意单节点 / 单卡深入查看。
      </p>
    </div>

    <div class="flex flex-wrap items-center gap-2 sm:gap-3">
      <div class="flex items-center gap-1.5">
        <span class="text-muted-foreground text-xs">窗口</span>
        <SegmentedControl
          items={WINDOWS}
          selected={$selectedWindow}
          onSelect={(i: number) => ($selectedWindow = i)}
        />
      </div>
      <div class="flex items-center gap-1.5">
        <span class="text-muted-foreground text-xs">刷新</span>
        <SegmentedControl
          items={INTERVALS}
          selected={Math.min($selectedInterval, INTERVALS.length - 1)}
          onSelect={handleIntervalChange}
        />
      </div>
      <Button variant="outline" size="sm" onclick={() => void loadAll(true)} disabled={refreshing}>
        <RefreshCw class={`size-3.5 ${refreshing ? "animate-spin" : ""}`} />
        采样
      </Button>
    </div>
  </div>

  <!-- Per-Unit Selector Strip -->
  <div class="flex items-center gap-1.5 overflow-x-auto pb-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
    <button
      type="button"
      onclick={() => selectedNodeId.set("all")}
      class={`inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-medium transition-colors ${
        $selectedNodeId === "all"
          ? "border-primary bg-primary text-primary-foreground"
          : "border-border bg-card text-muted-foreground hover:text-foreground"
      }`}
    >
      <Server class="size-3.5" />
      <span>计算节点对比</span>
    </button>

    {#if gpuWorkerNodes.length > 0}
      <button
        type="button"
        onclick={() => selectedNodeId.set("gpu-all")}
        class={`inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-medium transition-colors ${
          $selectedNodeId === "gpu-all"
            ? "border-emerald-600 bg-emerald-600 text-white"
            : "border-border bg-card text-muted-foreground hover:text-foreground"
        }`}
      >
        <Cpu class="size-3.5" />
        <span>多卡 GPU 对比</span>
      </button>
    {/if}

    {#each nodes as node (node.id)}
      {@const latest = latestSample(node)}
      {@const isSelected = $selectedNodeId === node.id}
      <button
        type="button"
        onclick={() => selectedNodeId.set(node.id)}
        class={`inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-md border px-3 py-1.5 text-xs font-medium transition-colors ${
          isSelected
            ? "border-primary bg-primary text-primary-foreground"
            : "border-border bg-card text-foreground hover:bg-muted/60"
        }`}
      >
        <span
          class="size-2 shrink-0 rounded-full"
          style:background-color={latest?.online === false ? "#ef4444" : (NODE_COLORS[node.id] ?? "#64748b")}
        ></span>
        <span class="font-mono">{node.name}</span>
        <span class={`text-[0.6875rem] ${isSelected ? "opacity-85" : "text-muted-foreground"}`}>
          池{node.pool}
        </span>
        {#if latest && latest.online}
          <span class={`font-mono text-[0.6875rem] tabular-nums ${isSelected ? "opacity-90" : "text-muted-foreground"}`}>
            {latest.mem_used_pct.toFixed(0)}%
          </span>
        {/if}
      </button>
    {/each}
  </div>

  {#if loading && nodes.length === 0}
    <div class="rounded-lg border p-6 text-sm text-muted-foreground">正在加载集群性能时序数据…</div>
  {:else if error && nodes.length === 0}
    <div class="rounded-lg border border-destructive/50 p-6 text-sm text-destructive">{error}</div>
  {:else if isOverviewMode}
    <!-- OVERVIEW MODE -->
    {@const isGpuOverview = $selectedNodeId === "gpu-all"}
    <div class={isGpuOverview ? "grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4" : "grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3"}>
      {#each overviewNodes as node (node.id)}
        {@const latest = latestSample(node)}
        <button
          type="button"
          onclick={() => selectedNodeId.set(node.id)}
          class="hover:border-primary/60 cursor-pointer rounded-lg border bg-card p-3 text-left transition-colors"
        >
          <div class="flex items-center justify-between gap-1">
            <div class="flex items-center gap-1.5">
              <span
                class="size-2.5 shrink-0 rounded-full"
                style:background-color={latest?.online === false ? "#ef4444" : (NODE_COLORS[node.id] ?? "#64748b")}
              ></span>
              <span class="font-mono text-xs font-semibold">{node.name}</span>
            </div>
            <span class={`rounded border px-1 py-0 text-[0.625rem] font-medium ${NODE_PILL_STYLE[node.id] ?? ""}`}>
              池{node.pool}
            </span>
          </div>
          <div class="text-muted-foreground mt-0.5 truncate font-mono text-[0.6875rem]">{node.ip} · {node.role}</div>

          {#if latest && latest.online}
            <div class="mt-2.5 grid grid-cols-2 gap-x-2 gap-y-1 text-xs tabular-nums">
              <div>
                <span class="text-muted-foreground text-[0.6875rem]">{isGpuOverview ? "显存" : "内存"}</span>
                <div class="font-mono font-semibold">{latest.mem_used_gb.toFixed(1)}/{latest.mem_total_gb.toFixed(0)}G</div>
              </div>
              <div>
                <span class="text-muted-foreground text-[0.6875rem]">GPU</span>
                <div class="font-mono font-semibold">{latest.gpu_util_pct !== undefined ? `${latest.gpu_util_pct.toFixed(0)}%` : "—"}</div>
              </div>
              <div>
                <span class="text-muted-foreground text-[0.6875rem]">温度</span>
                <div class="font-mono">{latest.gpu_temp_c !== undefined ? `${latest.gpu_temp_c.toFixed(0)}°C` : "—"}</div>
              </div>
              <div>
                <span class="text-muted-foreground text-[0.6875rem]">功耗</span>
                <div class="font-mono">{latest.gpu_power_w !== undefined ? `${latest.gpu_power_w.toFixed(1)}W` : "—"}</div>
              </div>
            </div>
          {:else}
            <div class="mt-2.5 text-xs text-destructive">节点离线或等待采样</div>
          {/if}
        </button>
      {/each}
    </div>

    <!-- 4 Clean Comparison Charts -->
    <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <PerformanceChart
        title={isGpuOverview ? "gpu-worker 8 卡独立显存占用对比 (%)" : "5 节点统一内存占用对比 (%)"}
        labels={overviewLabels}
        datasets={overviewMemPctDatasets}
        yMin={0}
        yMax={100}
        yLabel="%"
      />
      <PerformanceChart
        title={isGpuOverview ? "gpu-worker 8 卡 GPU 利用率对比 (%)" : "5 节点 GPU 利用率对比 (%)"}
        labels={overviewLabels}
        datasets={overviewGpuUtilDatasets}
        yMin={0}
        yMax={100}
        yLabel="%"
      />
      <PerformanceChart
        title={isGpuOverview ? "gpu-worker 8 卡 GPU 温度对比 (°C)" : "5 节点 GPU 温度对比 (°C)"}
        labels={overviewLabels}
        datasets={overviewGpuTempDatasets}
        yMin={20}
        yLabel="°C"
      />
      <PerformanceChart
        title={isGpuOverview ? "gpu-worker 8 卡 GPU 功耗对比 (W)" : "5 节点 GPU 功耗对比 (W)"}
        labels={overviewLabels}
        datasets={overviewGpuPowerDatasets}
        yMin={0}
        yLabel="W"
      />
    </div>
  {:else if activeNode}
    <!-- SINGLE NODE DETAIL MODE -->
    <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-card/50 px-3.5 py-2.5">
      <div class="flex flex-wrap items-center gap-2">
        <span
          class="size-2.5 shrink-0 rounded-full"
          style:background-color={activeLatest?.online === false ? "#ef4444" : (NODE_COLORS[activeNode.id] ?? "#64748b")}
        ></span>
        <span class="font-mono text-sm font-semibold">{activeNode.name}</span>
        <span class={`rounded border px-1.5 py-0.5 text-xs font-medium ${NODE_PILL_STYLE[activeNode.id] ?? ""}`}>
          {activeNode.pool_label}
        </span>
        <span class="font-mono text-xs text-muted-foreground">{activeNode.ip} · {activeNode.role}</span>
      </div>
      <span class="text-xs text-muted-foreground tabular-nums">
        最近采样：{collectedAt ? formatTimeLabel(collectedAt) : "—"} · 样本数：{activeSamples.length}
      </span>
    </div>

    {#if activeLatest && activeLatest.online}
      <div class="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
        <div class="rounded-lg border bg-card p-3">
          <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
            <Cpu class="size-3.5" /> {activeIsVram ? "独立显存占用" : "统一内存占用"}
          </div>
          <div class="mt-1 font-mono text-lg font-semibold tabular-nums">
            {activeLatest.mem_used_gb.toFixed(1)} / {activeLatest.mem_total_gb.toFixed(0)} GiB
          </div>
          <div class="text-muted-foreground text-xs tabular-nums">
            可用 {activeLatest.mem_avail_gb.toFixed(1)} GiB ({activeLatest.mem_used_pct.toFixed(1)}%)
          </div>
        </div>

        <div class="rounded-lg border bg-card p-3">
          <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
            <Activity class="size-3.5" /> GPU 利用率
          </div>
          <div class="mt-1 font-mono text-lg font-semibold tabular-nums">
            {activeLatest.gpu_util_pct !== undefined ? `${activeLatest.gpu_util_pct.toFixed(0)}%` : "—"}
          </div>
          <div class="text-muted-foreground text-xs">{activeIsVram ? "NVIDIA GPU" : "Compute Node"}</div>
        </div>

        <div class="rounded-lg border bg-card p-3">
          <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
            <Thermometer class="size-3.5" /> 温度 / 功耗
          </div>
          <div class="mt-1 font-mono text-lg font-semibold tabular-nums">
            {activeLatest.gpu_temp_c !== undefined ? `${activeLatest.gpu_temp_c.toFixed(0)}°C` : "—"}
            <span class="text-muted-foreground text-sm font-normal">
              · {activeLatest.gpu_power_w !== undefined ? `${activeLatest.gpu_power_w.toFixed(1)}W` : "—"}
            </span>
          </div>
          <div class="text-muted-foreground text-xs">实时传感器</div>
        </div>

        <div class="rounded-lg border bg-card p-3">
          <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
            <Zap class="size-3.5" /> 系统负载 & 网络
          </div>
          <div class="mt-1 font-mono text-lg font-semibold tabular-nums">
            {activeLatest.load_1m.toFixed(2)}
          </div>
          <div class="text-muted-foreground text-xs tabular-nums">
            RX {activeLatest.net_rx_mbps.toFixed(1)} / TX {activeLatest.net_tx_mbps.toFixed(1)} MB/s
          </div>
        </div>
      </div>
    {/if}

    <div class="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <PerformanceChart
        title={`${activeNode.name} · ${activeIsVram ? "独立显存趋势 (GiB)" : "统一内存趋势 (GiB)"}`}
        labels={activeLabels}
        datasets={singleMemDatasets}
        yMin={0}
        yMax={activeLatest ? Math.ceil(activeLatest.mem_total_gb) : (activeIsVram ? 80 : 128)}
        yLabel="GiB"
      />
      <PerformanceChart
        title={`${activeNode.name} · ${activeIsVram ? "GPU 与显存占比 (%)" : "GPU 与内存占比 (%)"}`}
        labels={activeLabels}
        datasets={singleGpuUtilDatasets}
        yMin={0}
        yMax={100}
        yLabel="%"
      />
      <PerformanceChart
        title={`${activeNode.name} · GPU 温度 (°C) 与功耗 (W)`}
        labels={activeLabels}
        datasets={singleThermalDatasets}
        yMin={0}
      />
      <PerformanceChart
        title={`${activeNode.name} · 系统负载 (1m / 5m / 15m)`}
        labels={activeLabels}
        datasets={singleLoadNetDatasets}
        yMin={0}
      />
      <div class="lg:col-span-2">
        <PerformanceChart
          title={`${activeNode.name} · 物理网卡吞吐 (MB/s)`}
          labels={activeLabels}
          datasets={singleNetDatasets}
          yMin={0}
          yLabel="MB/s"
        />
      </div>
    </div>
  {/if}
</div>
