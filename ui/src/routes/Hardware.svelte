<script lang="ts">
  import { onMount } from "svelte";
  import { getHardware, getClusterStatus, type ClusterNodeStatus, type ClusterStatusResponse } from "../stores/api";
  import type { HardwareAccelerator, HardwareSnapshot } from "../lib/types";
  import { formatCapacity } from "../lib/format";
  import { copyText } from "../lib/clipboard";
  import { Check, Copy, RefreshCw, Server, Cpu, HardDrive, Activity, AlertTriangle } from "@lucide/svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Tabs, TabsContent, TabsList, TabsTrigger } from "$lib/components/ui/tabs/index.js";

  let hardware = $state<HardwareSnapshot | null>(null);
  let hwLoading = $state(true);
  let hwError = $state("");
  let copied = $state(false);

  let cluster = $state<ClusterStatusResponse | null>(null);
  let clusterLoading = $state(true);
  let clusterRefreshing = $state(false);
  let clusterError = $state("");
  let autoRefresh = $state(true);

  async function loadCluster(forceRefresh = false): Promise<void> {
    if (forceRefresh) clusterRefreshing = true;
    try {
      cluster = await getClusterStatus(forceRefresh);
      clusterError = "";
    } catch (cause) {
      clusterError = cause instanceof Error ? cause.message : "无法获取集群监控数据";
    } finally {
      clusterLoading = false;
      clusterRefreshing = false;
    }
  }

  onMount(() => {
    void (async () => {
      try {
        hardware = await getHardware();
      } catch (cause) {
        hwError = cause instanceof Error ? cause.message : "无法获取硬件信息";
      } finally {
        hwLoading = false;
      }
    })();

    void loadCluster(false);
    const timer = window.setInterval(() => {
      if (autoRefresh && document.visibilityState === "visible") {
        void loadCluster(false);
      }
    }, 8000);

    return () => window.clearInterval(timer);
  });

  function formatGiB(bytes: number): string {
    if (!bytes) return "0 GiB";
    return `${(bytes / 1024 ** 3).toFixed(1)} GiB`;
  }

  function formatTiBOrGiB(bytes: number): string {
    if (!bytes) return "0 GiB";
    const gib = bytes / 1024 ** 3;
    if (gib >= 1024) return `${(gib / 1024).toFixed(2)} TiB`;
    return `${gib.toFixed(0)} GiB`;
  }

  function memUsedPct(node: ClusterNodeStatus): number {
    if (!node.mem_total_bytes) return 0;
    const effectiveUsed = Math.max(0, node.mem_total_bytes - node.mem_avail_bytes);
    return Math.min(100, Math.round((effectiveUsed / node.mem_total_bytes) * 100));
  }

  function memBarClass(pct: number): string {
    if (pct >= 82) return "bg-destructive";
    if (pct >= 60) return "bg-amber-500";
    return "bg-emerald-500";
  }

  function nodeBadgeInfo(node: ClusterNodeStatus): { label: string; cls: string } {
    if (!node.online) {
      return { label: "离线", cls: "border-destructive/40 bg-destructive/10 text-destructive" };
    }
    const pct = memUsedPct(node);
    if (node.pool === "C") {
      if (node.id === "gpu-worker-gpu0") {
        return { label: "保留只读", cls: "border-amber-500/45 bg-amber-500/15 text-amber-700 dark:text-amber-300" };
      }
      if (pct >= 82) {
        return { label: "显存紧张", cls: "border-destructive/40 bg-destructive/10 text-destructive" };
      }
      if (node.heavy_procs.length > 0 || (node.gpu_util_pct ?? 0) >= 20) {
        return { label: "任务运行中", cls: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300" };
      }
      return { label: "空闲可用", cls: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300" };
    }
    const hasModel = node.containers.some((c) => c.kind === "model");
    const hasExternalHeavy = node.heavy_procs.length > 0 && !hasModel;
    if (pct >= 82) {
      return { label: "内存紧张", cls: "border-destructive/40 bg-destructive/10 text-destructive" };
    }
    if (hasModel) {
      return { label: "模型运行中", cls: "border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300" };
    }
    if (hasExternalHeavy || (node.gpu_util_pct ?? 0) >= 20) {
      return { label: "外部任务占用", cls: "border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300" };
    }
    return { label: "空闲可用", cls: "border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300" };
  }

  const poolAccent: Record<string, { border: string; pill: string; note: string }> = {
    A: {
      border: "border-l-sky-500",
      pill: "bg-sky-500/10 text-sky-700 border-sky-500/30 dark:text-sky-300",
      note: "主力推理资源池（与其他资源池显存独立）",
    },
    B: {
      border: "border-l-violet-500",
      pill: "bg-violet-500/10 text-violet-700 border-violet-500/30 dark:text-violet-300",
      note: "扩展计算资源池（支持文档解析与独立模型部署）",
    },
    C: {
      border: "border-l-emerald-500",
      pill: "bg-emerald-500/10 text-emerald-700 border-emerald-500/30 dark:text-emerald-300",
      note: "多卡 GPU 推理节点（按单卡独立监测显存与负载）",
    },
  };

  let groupedPools = $derived.by(() => {
    const nodes = cluster?.nodes ?? [];
    const order = ["A", "B", "C", "D"];
    const map = new Map<string, ClusterNodeStatus[]>();
    for (const n of nodes) {
      const list = map.get(n.pool) ?? [];
      list.push(n);
      map.set(n.pool, list);
    }
    return order
      .filter((k) => map.has(k))
      .map((pool) => {
        const list = map.get(pool)!;
        const first = list[0];
        const totalMem = list.reduce((s, x) => s + x.mem_total_bytes, 0);
        const availMem = list.reduce((s, x) => s + x.mem_avail_bytes, 0);
        return {
          pool,
          label: first.pool_label,
          link: first.pool_link,
          totalMem,
          availMem,
          nodes: list,
        };
      });
  });

  let clusterTotals = $derived.by(() => {
    const nodes = cluster?.nodes ?? [];
    const online = nodes.filter((n) => n.online).length;
    const totalMem = nodes.reduce((s, n) => s + n.mem_total_bytes, 0);
    const availMem = nodes.reduce((s, n) => s + n.mem_avail_bytes, 0);
    const modelCtns = nodes.reduce((s, n) => s + n.containers.filter((c) => c.kind === "model").length, 0);
    return { total: nodes.length, online, totalMem, availMem, usedMem: Math.max(0, totalMem - availMem), modelCtns };
  });

  function formatCollectedTime(iso?: string): string {
    if (!iso) return "—";
    try {
      return new Date(iso).toLocaleTimeString("zh-CN", { hour12: false });
    } catch {
      return iso;
    }
  }

  function shown(value: string | number | null | undefined): string {
    return value === null || value === undefined || value === "" ? "未检测到" : String(value);
  }

  function titleCase(value: string): string {
    return value.replaceAll("_", " ").replace(/\b\w/g, (letter) => letter.toUpperCase());
  }

  function osLabel(snapshot: HardwareSnapshot): string {
    return [snapshot.operating_system.name ?? titleCase(snapshot.operating_system.family), snapshot.operating_system.version]
      .filter(Boolean)
      .join(" ");
  }

  function systemLabel(snapshot: HardwareSnapshot): string {
    const device = [snapshot.system.vendor, snapshot.system.model].filter(Boolean).join(" ");
    if (!device) return "未检测到";
    return snapshot.system.family ? `${device} (${snapshot.system.family})` : device;
  }

  function acceleratorTitle(accelerator: HardwareAccelerator): string {
    return accelerator.model ?? `${titleCase(accelerator.kind)} ${accelerator.index + 1}`;
  }

  function environmentLabel(snapshot: HardwareSnapshot): string {
    return `${titleCase(snapshot.environment.kind)}${snapshot.environment.name ? ` (${snapshot.environment.name})` : ""}${snapshot.environment.version ? ` ${snapshot.environment.version}` : ""}`;
  }

  function driverLabel(accelerator: HardwareAccelerator): string {
    return accelerator.driver
      ? [accelerator.driver.name, accelerator.driver.version].filter(Boolean).join(" ") || "未检测到"
      : "未检测到";
  }

  function powerLabel(accelerator: HardwareAccelerator): string {
    if (accelerator.power_limit_watts !== null) return `${accelerator.power_limit_watts} W`;
    if (accelerator.nominal_power_watts !== null) return `${accelerator.nominal_power_watts} W（SoC 标称）`;
    return "未检测到";
  }

  function acceleratorSummary(accelerator: HardwareAccelerator): string[] {
    return [
      `加速器 ${accelerator.index + 1}：${acceleratorTitle(accelerator)}`,
      `  类型：${titleCase(accelerator.kind)}`,
      `  厂商：${shown(accelerator.vendor)}`,
      `  架构：${shown(accelerator.architecture)}`,
      `  内存：${accelerator.memory.capacity_bytes ? formatCapacity(accelerator.memory.capacity_bytes) : "未检测到"} (${titleCase(accelerator.memory.kind)})`,
      `  驱动：${driverLabel(accelerator)}`,
      `  功耗：${powerLabel(accelerator)}`,
    ];
  }

  function hardwareSummary(snapshot: HardwareSnapshot): string {
    const acceleratorLines = snapshot.accelerators.length === 0
      ? ["未检测到加速器，或当前进程无权访问加速器设备。"]
      : snapshot.accelerators.flatMap((accelerator, index) => [
          ...(index > 0 ? [""] : []),
          ...acceleratorSummary(accelerator),
        ]);

    return [
      "硬件信息摘要（主控节点 node-alpha）",
      "",
      "系统",
      `  操作系统：${osLabel(snapshot)}`,
      `  设备：${systemLabel(snapshot)}`,
      `  内核：${shown(snapshot.operating_system.kernel)}`,
      `  架构：${snapshot.architecture.name}`,
      `  运行环境：${environmentLabel(snapshot)}`,
      `  系统内存：${formatCapacity(snapshot.memory.capacity_bytes)}`,
      "",
      "CPU",
      `  型号：${shown(snapshot.cpu.model)}`,
      `  厂商：${shown(snapshot.cpu.vendor)}`,
      `  插槽数：${shown(snapshot.cpu.socket_count)}`,
      `  物理核心数：${shown(snapshot.cpu.physical_core_count)}`,
      `  逻辑线程数：${shown(snapshot.cpu.logical_thread_count)}`,
      "",
      `加速器（${snapshot.accelerators.length}）`,
      ...acceleratorLines,
    ].join("\n");
  }

  let summary = $derived(hardware ? hardwareSummary(hardware) : "");

  async function copySummary() {
    if (await copyText(summary)) {
      copied = true;
      window.setTimeout(() => (copied = false), 2000);
    }
  }
</script>

<div class="p-0 sm:p-2">
  <div class="mt-1 mb-3 flex flex-wrap items-center justify-between gap-3 sm:mt-2 sm:mb-4">
    <div>
      <h3 class="text-lg font-semibold">集群与硬件监控</h3>
      <p class="text-sm text-muted-foreground">
        实时查看集群各计算节点与多卡 GPU 的内存/显存、负载、磁盘余量与运行中任务（按资源池隔离展示）。
      </p>
    </div>
    <div class="flex items-center gap-2">
      <label class="text-muted-foreground flex cursor-pointer items-center gap-1.5 text-xs select-none">
        <input type="checkbox" bind:checked={autoRefresh} class="accent-primary rounded" />
        8 秒自动刷新
      </label>
      <Button variant="outline" size="sm" onclick={() => void loadCluster(true)} disabled={clusterRefreshing}>
        <RefreshCw class={`size-3.5 ${clusterRefreshing ? "animate-spin" : ""}`} />
        刷新
      </Button>
    </div>
  </div>

  <Tabs value="cluster">
    <TabsList variant="line" class="w-full justify-start overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
      <TabsTrigger value="cluster">集群算力监控</TabsTrigger>
      <TabsTrigger value="overview">主控节点详单</TabsTrigger>
      <TabsTrigger value="summary">纯文本摘要</TabsTrigger>
    </TabsList>

    <TabsContent value="cluster" class="mt-4 space-y-5">
      {#if clusterLoading && !cluster}
        <div class="rounded-lg border p-6 text-sm text-muted-foreground">正在并发采集集群各计算节点与 GPU 状态…</div>
      {:else if clusterError && !cluster}
        <div class="rounded-lg border border-destructive/50 p-6">
          <h4 class="font-semibold">无法采集集群状态</h4>
          <p class="mt-1 text-sm text-muted-foreground">{clusterError}</p>
        </div>
      {:else if cluster}
        <!-- Top Cluster Summary Strip -->
        <div class="grid grid-cols-2 gap-2.5 sm:gap-3 lg:grid-cols-4">
          <div class="rounded-lg border bg-card p-3 sm:p-3.5">
            <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
              <Server class="size-3.5 shrink-0" /> 在线算力单元
            </div>
            <div class="mt-1.5 flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span class="text-xl font-semibold tabular-nums sm:text-2xl">{clusterTotals.online} / {clusterTotals.total}</span>
              <span class="text-xs text-emerald-600 dark:text-emerald-400">{groupedPools.length} 个独立资源池</span>
            </div>
          </div>

          <div class="rounded-lg border bg-card p-3 sm:p-3.5">
            <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
              <Cpu class="size-3.5 shrink-0" /> 集群总内存 / 显存
            </div>
            <div class="mt-1.5 flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span class="text-xl font-semibold tabular-nums sm:text-2xl">{formatGiB(clusterTotals.availMem)}</span>
              <span class="text-muted-foreground text-xs">可用 / 共 {formatGiB(clusterTotals.totalMem)}</span>
            </div>
          </div>

          <div class="rounded-lg border bg-card p-3 sm:p-3.5">
            <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
              <Activity class="size-3.5 shrink-0" /> 运行中模型实例
            </div>
            <div class="mt-1.5 flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span class="text-xl font-semibold tabular-nums sm:text-2xl">{clusterTotals.modelCtns}</span>
              <span class="text-muted-foreground text-xs">个推理实例在线</span>
            </div>
          </div>

          <div class="rounded-lg border bg-card p-3 sm:p-3.5">
            <div class="text-muted-foreground flex items-center gap-1.5 text-xs">
              <HardDrive class="size-3.5 shrink-0" /> 最近采样时间
            </div>
            <div class="mt-1.5 flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span class="text-xl font-semibold tabular-nums sm:text-2xl">{formatCollectedTime(cluster.collected_at)}</span>
              {#if clusterError}
                <span class="text-xs text-destructive">上次刷新异常</span>
              {/if}
            </div>
          </div>
        </div>

        <!-- Resource Pool Sections -->
        {#each groupedPools as grp (grp.pool)}
          {@const accent = poolAccent[grp.pool] ?? poolAccent.A}
          <section class={`rounded-lg border border-l-4 ${accent.border} bg-card/40 p-4`}>
            <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2">
                <span class={`inline-flex items-center rounded border px-2 py-0.5 text-xs font-semibold ${accent.pill}`}>
                  池 {grp.pool}
                </span>
                <h4 class="text-sm font-semibold">{grp.label}</h4>
                <span class="rounded bg-muted px-1.5 py-0.5 font-mono text-[0.6875rem] text-muted-foreground">
                  {grp.link}
                </span>
              </div>
              <div class="text-muted-foreground text-xs tabular-nums">
                {grp.pool === "D" ? "池可用显存：" : "池可用内存："}<strong class="text-foreground">{formatGiB(grp.availMem)}</strong> / {formatGiB(grp.totalMem)}
              </div>
            </div>
            <p class="text-muted-foreground mb-3 text-xs">{accent.note}</p>

            <div class={grp.pool === "D" ? "grid gap-3 md:grid-cols-2 2xl:grid-cols-4" : "grid gap-3 lg:grid-cols-2"}>
              {#each grp.nodes as node (node.id)}
                {@const pct = memUsedPct(node)}
                {@const badge = nodeBadgeInfo(node)}
                {@const isVram = node.mem_kind === "vram"}
                <article class="rounded-lg border bg-background p-4 shadow-xs">
                  <!-- Card Header -->
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span
                        class={`size-2.5 shrink-0 rounded-full ${node.online ? "bg-emerald-500" : "bg-destructive"}`}
                        title={node.online ? `在线 (${node.latency_ms} ms)` : "离线"}
                      ></span>
                      <span class="font-mono text-sm font-semibold">{node.name}</span>
                      <span class="rounded bg-muted px-1.5 py-0.5 text-[0.6875rem] text-muted-foreground">{node.role}</span>
                    </div>
                    <div class="flex items-center gap-1.5">
                      <span class="font-mono text-xs text-muted-foreground">{node.ip}</span>
                      <span class={`inline-flex items-center rounded border px-1.5 py-0.5 text-[0.6875rem] font-medium ${badge.cls}`}>
                        {badge.label}
                      </span>
                    </div>
                  </div>

                  {#if !node.online}
                    <div class="mt-3 flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/5 p-2.5 text-xs text-destructive">
                      <AlertTriangle class="mt-0.5 size-3.5 shrink-0" />
                      <span>采集失败：{node.error || "连接超时"}</span>
                    </div>
                  {:else}
                    <!-- Unified Memory / VRAM Progress Bar -->
                    <div class="mt-3">
                      <div class="mb-1 flex flex-wrap items-baseline justify-between gap-x-2 gap-y-0.5 text-xs">
                        <span class="text-muted-foreground">{isVram ? "独立显存（VRAM）" : "统一内存（Unified Memory）"}</span>
                        <span class="tabular-nums">
                          <strong class="text-foreground">{formatGiB(Math.max(0, node.mem_total_bytes - node.mem_avail_bytes))}</strong>
                          <span class="text-muted-foreground"> / {formatGiB(node.mem_total_bytes)} · 可用 </span>
                          <strong class={pct >= 82 ? "text-destructive" : "text-emerald-600 dark:text-emerald-400"}>
                            {formatGiB(node.mem_avail_bytes)}
                          </strong>
                          <span class="text-muted-foreground"> ({pct}%)</span>
                        </span>
                      </div>
                      <div class="bg-muted h-2 w-full overflow-hidden rounded-full">
                        <div class={`h-full transition-all duration-300 ${memBarClass(pct)}`} style:width={`${pct}%`}></div>
                      </div>
                    </div>

                    <!-- GPU / Load / Disk Metrics -->
                    <div class="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
                      <div class="rounded border bg-muted/20 px-2.5 py-1.5">
                        <div class="text-muted-foreground text-[0.6875rem]">GPU 利用率</div>
                        <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums">
                          {node.gpu_util_pct !== undefined ? `${node.gpu_util_pct.toFixed(0)}%` : "—"}
                        </div>
                      </div>
                      <div class="rounded border bg-muted/20 px-2.5 py-1.5">
                        <div class="text-muted-foreground text-[0.6875rem]">GPU 温度 / 功耗</div>
                        <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums">
                          {node.gpu_temp_c !== undefined ? `${node.gpu_temp_c.toFixed(0)}°C` : "—"}
                          <span class="text-muted-foreground text-xs font-normal">
                            {node.gpu_power_w !== undefined ? ` / ${node.gpu_power_w.toFixed(0)}W` : ""}
                          </span>
                        </div>
                      </div>
                      <div class="rounded border bg-muted/20 px-2.5 py-1.5">
                        <div class="text-muted-foreground text-[0.6875rem]">{isVram ? "宿主机负载" : "系统负载 (1m)"}</div>
                        <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums">
                          {node.load_1m.toFixed(2)}
                        </div>
                      </div>
                      <div class="rounded border bg-muted/20 px-2.5 py-1.5">
                        <div class="text-muted-foreground text-[0.6875rem]">{isVram ? "/mnt/data 剩余" : "NVMe 剩余"}</div>
                        <div class="mt-0.5 font-mono text-sm font-semibold tabular-nums">
                          {formatTiBOrGiB(node.disk_avail_bytes)}
                        </div>
                      </div>
                    </div>

                    <!-- Containers & Heavy Host Processes -->
                    <div class="mt-3 space-y-1.5">
                      {#if !isVram}
                        {#if node.containers.length > 0}
                          <div class="flex flex-wrap items-center gap-1.5">
                            <span class="text-muted-foreground text-[0.6875rem]">容器：</span>
                            {#each node.containers as c (c.name)}
                              <span
                                class={`inline-flex items-center rounded border px-1.5 py-0.5 font-mono text-[0.6875rem] ${
                                  c.kind === "model"
                                    ? "border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300"
                                    : c.kind === "harness"
                                      ? "border-border bg-muted/60 text-muted-foreground"
                                      : "border-amber-500/35 bg-amber-500/10 text-amber-700 dark:text-amber-300"
                                }`}
                                title={c.status}
                              >
                                {c.name}
                              </span>
                            {/each}
                          </div>
                        {:else}
                          <div class="text-muted-foreground text-[0.6875rem]">容器：当前无运行中容器</div>
                        {/if}
                      {/if}

                      {#if node.heavy_procs.length > 0}
                        <div class={`rounded-md border px-2.5 py-1.5 ${isVram ? "border-border bg-muted/30" : "border-amber-500/30 bg-amber-500/5"}`}>
                          <div class={`text-[0.6875rem] font-medium ${isVram ? "text-muted-foreground" : "text-amber-700 dark:text-amber-300"}`}>
                            {isVram ? "当前显存进程：" : "高内存进程（> 1.5 GiB）："}
                          </div>
                          <ul class="mt-1 space-y-0.5 font-mono text-[0.6875rem] text-muted-foreground">
                            {#each node.heavy_procs.slice(0, 3) as proc (proc.pid)}
                              <li class="truncate" title={proc.command}>
                                <span class="text-foreground font-semibold">{formatGiB(proc.rss_bytes)}</span>
                                <span class="mx-1 opacity-60">·</span>
                                {proc.command}
                              </li>
                            {/each}
                          </ul>
                        </div>
                      {:else if isVram}
                        <div class="text-muted-foreground text-[0.6875rem]">显存进程：当前无计算任务（空闲 80 GiB）</div>
                      {/if}
                    </div>
                  {/if}
                </article>
              {/each}
            </div>
          </section>
        {/each}
      {/if}
    </TabsContent>

    <TabsContent value="overview" class="mt-4">
      {#if hwLoading}
        <div class="rounded-lg border p-6 text-sm text-muted-foreground">正在加载主控节点硬件信息…</div>
      {:else if hwError || !hardware}
        <div class="rounded-lg border border-destructive/50 p-6">
          <h4 class="font-semibold">无法获取硬件信息</h4>
          <p class="mt-1 text-sm text-muted-foreground">{hwError || "启动时未能采集到硬件信息快照。"}</p>
        </div>
      {:else}
        <div class="grid gap-4 lg:grid-cols-2">
          <section class="rounded-lg border p-4">
            <h4 class="mb-3 text-sm font-semibold text-muted-foreground">系统（主控 node-alpha）</h4>
            <dl class="grid grid-cols-1 gap-y-1 text-sm sm:grid-cols-[minmax(7rem,auto)_1fr] sm:gap-x-4 sm:gap-y-2 [&_dd]:min-w-0 [&_dd]:break-words">
              <dt class="text-muted-foreground text-xs sm:text-sm">操作系统</dt><dd class="mb-1.5 sm:mb-0">{osLabel(hardware)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">设备</dt><dd class="mb-1.5 sm:mb-0">{systemLabel(hardware)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">内核</dt><dd class="mb-1.5 sm:mb-0">{shown(hardware.operating_system.kernel)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">架构</dt><dd class="mb-1.5 sm:mb-0">{hardware.architecture.name}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">运行环境</dt><dd class="mb-1.5 sm:mb-0">{environmentLabel(hardware)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">系统内存</dt><dd>{formatCapacity(hardware.memory.capacity_bytes)}</dd>
            </dl>
          </section>

          <section class="rounded-lg border p-4">
            <h4 class="mb-3 text-sm font-semibold text-muted-foreground">CPU</h4>
            <dl class="grid grid-cols-1 gap-y-1 text-sm sm:grid-cols-[minmax(7rem,auto)_1fr] sm:gap-x-4 sm:gap-y-2 [&_dd]:min-w-0 [&_dd]:break-words">
              <dt class="text-muted-foreground text-xs sm:text-sm">型号</dt><dd class="mb-1.5 sm:mb-0">{shown(hardware.cpu.model)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">厂商</dt><dd class="mb-1.5 sm:mb-0">{shown(hardware.cpu.vendor)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">插槽数</dt><dd class="mb-1.5 sm:mb-0">{shown(hardware.cpu.socket_count)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">物理核心数</dt><dd class="mb-1.5 sm:mb-0">{shown(hardware.cpu.physical_core_count)}</dd>
              <dt class="text-muted-foreground text-xs sm:text-sm">逻辑线程数</dt><dd>{shown(hardware.cpu.logical_thread_count)}</dd>
            </dl>
          </section>
        </div>

        <section class="mt-4 rounded-lg border p-4">
          <div class="mb-3 flex items-baseline justify-between gap-4">
            <h4 class="text-sm font-semibold text-muted-foreground">加速器</h4>
            <span class="text-xs text-muted-foreground">已检测到 {hardware.accelerators.length} 个</span>
          </div>
          {#if hardware.accelerators.length === 0}
            <p class="text-sm text-muted-foreground">未检测到加速器，或当前进程无权访问加速器设备。</p>
          {:else}
            <div class="grid gap-3 lg:grid-cols-2 2xl:grid-cols-3">
              {#each hardware.accelerators as accelerator (accelerator.index)}
                <article class="rounded-md border bg-muted/20 p-3">
                  <div class="mb-3">
                    <h5 class="font-medium">{acceleratorTitle(accelerator)}</h5>
                    <p class="text-xs text-muted-foreground">{shown(accelerator.vendor)} · {titleCase(accelerator.kind)}</p>
                  </div>
                  <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 text-sm">
                    <dt class="text-muted-foreground">架构</dt><dd>{shown(accelerator.architecture)}</dd>
                    <dt class="text-muted-foreground">内存</dt>
                    <dd>{accelerator.memory.capacity_bytes ? formatCapacity(accelerator.memory.capacity_bytes) : "未检测到"} ({titleCase(accelerator.memory.kind)})</dd>
                    <dt class="text-muted-foreground">驱动</dt><dd>{driverLabel(accelerator)}</dd>
                    <dt class="text-muted-foreground">功耗</dt>
                    <dd>{powerLabel(accelerator)}</dd>
                  </dl>
                </article>
              {/each}
            </div>
          {/if}
        </section>
      {/if}
    </TabsContent>

    <TabsContent value="summary" class="mt-4">
      <section class="rounded-lg border p-4">
        <div class="mb-3 flex items-center justify-between gap-4">
          <p class="text-sm text-muted-foreground">主控节点（node-alpha）纯文本硬件摘要。</p>
          <Button variant="outline" size="sm" onclick={copySummary} title="复制硬件摘要">
            {#if copied}
              <Check /> 已复制
            {:else}
              <Copy /> 复制
            {/if}
          </Button>
        </div>
        <textarea
          class="min-h-112 w-full resize-y rounded-md border bg-muted/20 p-3 font-mono text-sm leading-5"
          aria-label="硬件信息文本摘要"
          readonly
          value={summary}
        ></textarea>
      </section>
    </TabsContent>
  </Tabs>
</div>
