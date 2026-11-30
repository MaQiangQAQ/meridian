<script lang="ts">
  import { onMount } from "svelte";
  import { querystring } from "svelte-spa-router";
  import {
    AlertTriangle,
    Check,
    CheckCircle2,
    Code2,
    Copy,
    Layers,
    Sparkles,
    Trash2,
    XCircle,
  } from "@lucide/svelte";
  import {
    checkConcurrency,
    getConcurrencyMatrix,
    models,
    type ConcurrencyCheckResponse,
    type ConcurrencyMatrixResponse,
  } from "../stores/api";
  import type { Model } from "../lib/types";
  import { splitModelNodeTag } from "../lib/nodeBadge";
  import { copyText } from "../lib/clipboard";
  import {
    buildMultiModelCurlSnippet,
    buildMultiModelPythonSnippet,
    getOriginBase,
  } from "../lib/apiSnippets";
  import ModelApiTab from "../components/model/ModelApiTab.svelte";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Tabs, TabsContent, TabsList, TabsTrigger } from "$lib/components/ui/tabs/index.js";

  let activeTab = $state("planner");
  let matrix = $state<ConcurrencyMatrixResponse | null>(null);
  let matrixError = $state<string | null>(null);

  let selectedIds = $state<string[]>([]);
  let checkResult = $state<ConcurrencyCheckResponse | null>(null);
  let checkLoading = $state(false);
  let checkSeq = 0;

  let singleModelId = $state<string>("");
  let multiCodeTab = $state("python");
  let copiedKey = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let localModels = $derived(
    $models.filter((m) => !m.peerID && !m.unlisted),
  );

  let modelById = $derived(
    new Map(localModels.map((m) => [m.id, m])),
  );

  let unifiedBaseUrl = $derived(`${getOriginBase()}/v1`);

  // Initialize from ?models=a,b or sensible default once models load
  let initializedFromQuery = false;
  $effect(() => {
    if (localModels.length === 0) return;

    if (!singleModelId || !modelById.has(singleModelId)) {
      const ready = localModels.find((m) => m.state === "ready");
      singleModelId = (ready ?? localModels[0]).id;
    }

    if (!initializedFromQuery) {
      initializedFromQuery = true;
      const params = new URLSearchParams($querystring ?? "");
      const rawModels = params.get("models");
      if (rawModels) {
        const parsed = rawModels
          .split(",")
          .map((s) => s.trim())
          .filter((id) => modelById.has(id));
        if (parsed.length > 0) {
          selectedIds = [...new Set(parsed)];
          return;
        }
      }
      // Default to flagship dual-pool combo if available
      const defaults = ["demo-chat-fast", "demo-chat-large"].filter((id) =>
        modelById.has(id),
      );
      if (defaults.length > 0) {
        selectedIds = defaults;
      } else if (localModels.length > 0) {
        selectedIds = [localModels[0].id];
      }
    }
  });

  onMount(() => {
    void getConcurrencyMatrix()
      .then((res) => {
        matrix = res;
      })
      .catch((err) => {
        matrixError = err instanceof Error ? err.message : String(err);
      });

    return () => {
      if (copyTimer) clearTimeout(copyTimer);
    };
  });

  // Authoritative server-side check whenever selection or live running state changes
  let runningSignature = $derived(
    localModels
      .filter((m) => m.state === "ready" || m.state === "starting")
      .map((m) => m.id)
      .sort()
      .join(","),
  );

  $effect(() => {
    const ids = [...selectedIds];
    void runningSignature;
    if (ids.length === 0) {
      checkResult = null;
      return;
    }
    const seq = ++checkSeq;
    checkLoading = true;
    void checkConcurrency(ids)
      .then((res) => {
        if (seq === checkSeq) checkResult = res;
      })
      .catch((err) => {
        console.error("Failed to check concurrency:", err);
      })
      .finally(() => {
        if (seq === checkSeq) checkLoading = false;
      });
  });

  interface SlotGroup {
    key: string;
    title: string;
    subtitle: string;
    models: Model[];
  }

  function slotKeyOf(m: Model): string {
    const tag = splitModelNodeTag(m.name || "").nodeTag?.toLowerCase() ?? "";
    if (tag.includes("gpu-worker")) return "pool-c-gpu";
    if (tag.includes("gamma")) return "pool-b";
    if (tag.includes("+")) return "pool-a-multi";
    if (tag.includes("beta")) return "pool-a-beta";
    if (tag.includes("alpha")) return "pool-a-alpha";
    return "other";
  }

  let slotGroups = $derived.by((): SlotGroup[] => {
    const defs: Omit<SlotGroup, "models">[] = [
      {
        key: "pool-a-alpha",
        title: "资源池 A · node-alpha（主控节点）",
        subtitle: "对话 / 生图 / 文档解析等服务",
      },
      {
        key: "pool-a-beta",
        title: "资源池 A · node-beta（工作节点）",
        subtitle: "与主控节点独立并行",
      },
      {
        key: "pool-a-multi",
        title: "资源池 A · 跨节点协同槽位",
        subtitle: "大参数量模型跨节点并行部署，与其他资源池永久并发",
      },
      {
        key: "pool-b",
        title: "资源池 B · node-gamma（扩展节点）",
        subtitle: "独立物理节点，与其他资源池并行运行",
      },
      {
        key: "pool-c-gpu",
        title: "资源池 C · gpu-worker（多卡 GPU 节点）",
        subtitle: "多模态模型常驻推理节点，与各池独立并发",
      },
      {
        key: "other",
        title: "其他本地模型",
        subtitle: "未标注节点后缀的模型",
      },
    ];
    const buckets = new Map<string, Model[]>();
    for (const m of localModels) {
      const k = slotKeyOf(m);
      const list = buckets.get(k) ?? [];
      list.push(m);
      buckets.set(k, list);
    }
    return defs
      .map((d) => ({ ...d, models: buckets.get(d.key) ?? [] }))
      .filter((g) => g.models.length > 0);
  });

  // Fast pairwise hint using /api/concurrency-matrix for unselected cards
  let compatLookup = $derived.by(() => {
    const map = new Map<string, Set<string>>();
    for (const rel of matrix?.models ?? []) {
      map.set(rel.id, new Set(rel.compatible_with));
    }
    return map;
  });

  function isPairwiseCompatibleWithSelection(candidateId: string): boolean {
    if (selectedIds.length === 0) return true;
    const compat = compatLookup.get(candidateId);
    if (!compat) return true;
    return selectedIds.every((id) => id === candidateId || compat.has(id));
  }

  function toggleModel(id: string) {
    if (selectedIds.includes(id)) {
      selectedIds = selectedIds.filter((x) => x !== id);
    } else {
      selectedIds = [...selectedIds, id];
    }
  }

  interface PresetCombo {
    label: string;
    desc: string;
    ids: string[];
  }

  let presets = $derived.by((): PresetCombo[] => {
    const candidates: PresetCombo[] = [
      {
        label: "对话 + 视觉并发 (2)",
        desc: "旗舰对话 + 多模态视觉",
        ids: ["demo-chat-large", "demo-vlm-vision"],
      },
      {
        label: "对话 + 生图 + 文档并发 (3)",
        desc: "对话模型 + 图像生成 + 文档解析",
        ids: ["demo-chat-fast", "demo-image-turbo", "demo-doc-ocr"],
      },
      {
        label: "全模态协同组合 (4)",
        desc: "对话 + 重排 + 语音识别 + 语音合成",
        ids: ["demo-chat-large", "demo-reranker", "demo-asr", "demo-tts"],
      },
    ];
    return candidates
      .map((p) => ({ ...p, ids: p.ids.filter((id) => modelById.has(id)) }))
      .filter((p) => p.ids.length >= 2);
  });

  let selectedModels = $derived(
    selectedIds.map((id) => modelById.get(id)).filter((m): m is Model => !!m),
  );

  let selectedSingleModel = $derived(
    modelById.get(singleModelId) ?? localModels[0] ?? null,
  );

  let multiPythonCode = $derived(buildMultiModelPythonSnippet(selectedModels));
  let multiCurlCode = $derived(buildMultiModelCurlSnippet(selectedModels));
  let multiClientChecklist = $derived(
    selectedModels.length === 0
      ? ""
      : [
          `统一 Base URL: ${unifiedBaseUrl}`,
          `API Key:       sk-meridian-demo（任意非空字符串）`,
          ``,
          `并发模型清单（在各自请求中指定以下精确 model ID，切勿使用 "auto"）：`,
          ...selectedModels.map((m, idx) => {
            const parsed = splitModelNodeTag(m.name || m.id);
            const nodeStr = parsed.nodeTag ? ` [${parsed.nodeTag}]` : "";
            return `  ${idx + 1}. ${m.id}${nodeStr}  →  专属直达: ${getOriginBase()}/upstream/${encodeURIComponent(m.id)}/v1`;
          }),
        ].join("\n"),
  );

  async function doCopy(key: string, value: string) {
    if (!(await copyText(value))) return;
    copiedKey = key;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copiedKey = null;
    }, 1800);
  }
</script>

<div class="mx-auto flex max-w-6xl flex-col gap-3 p-0 sm:gap-4 sm:p-2">
  <!-- Header & Unified Base URL strip -->
  <Card.Root class="gap-0 overflow-hidden py-0">
    <Card.Header class="border-b px-3.5 py-3 sm:px-4">
      <div class="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div class="min-w-0">
          <div class="flex items-center gap-2">
            <Code2 class="size-5 shrink-0 text-primary" />
            <Card.Title class="text-base font-semibold sm:text-lg">API 接入与多模型并发</Card.Title>
          </div>
          <p class="text-muted-foreground mt-0.5 text-xs">
            所有模型共用统一 OpenAI <code>/v1</code> 入口按 <code>model</code> 字段并发路由；也可获取任意单模型的专属 <code>/upstream/&lt;id&gt;/v1</code> 地址，并实时检查多模型并发兼容性。
          </p>
        </div>
        <div class="bg-muted/50 flex flex-wrap items-center gap-2 rounded-lg border px-2.5 py-1.5 text-xs">
          <span class="text-muted-foreground shrink-0">统一入口</span>
          <code class="font-mono text-foreground break-all">{unifiedBaseUrl}</code>
          <Button
            variant="ghost"
            size="sm"
            class="h-6 px-2 text-xs"
            onclick={() => void doCopy("global-v1", unifiedBaseUrl)}
          >
            {#if copiedKey === "global-v1"}
              <Check class="size-3.5 text-emerald-500" /> 已复制
            {:else}
              <Copy class="size-3.5" /> 复制
            {/if}
          </Button>
        </div>
      </div>
    </Card.Header>
  </Card.Root>

  <Tabs bind:value={activeTab}>
    <TabsList variant="line" class="w-full justify-start overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
      <TabsTrigger value="planner">
        <Layers class="mr-1.5 size-3.5" />
        多模型并发搭配检查器
      </TabsTrigger>
      <TabsTrigger value="single">
        <Code2 class="mr-1.5 size-3.5" />
        单模型专属 API 速查
      </TabsTrigger>
    </TabsList>

    <!-- Tab 1: Concurrency Planner -->
    <TabsContent value="planner" class="mt-3 space-y-3 sm:mt-4 sm:space-y-4">
      <!-- Recommended Presets -->
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-muted-foreground inline-flex items-center gap-1 text-xs font-medium">
          <Sparkles class="size-3.5 text-primary" /> 推荐零冲突并发组合：
        </span>
        {#each presets as preset (preset.label)}
          <Button
            variant="outline"
            size="sm"
            class="h-7 text-xs"
            title={preset.desc}
            onclick={() => (selectedIds = [...preset.ids])}
          >
            {preset.label}
          </Button>
        {/each}
        {#if selectedIds.length > 0}
          <Button
            variant="ghost"
            size="sm"
            class="text-muted-foreground ml-auto h-7 text-xs"
            onclick={() => (selectedIds = [])}
          >
            <Trash2 class="size-3.5" /> 清空已选
          </Button>
        {/if}
      </div>

      <!-- Authoritative Check Banner -->
      {#if matrixError}
        <div class="rounded-lg border border-destructive/40 bg-destructive/5 p-3 text-xs text-destructive">
          无法加载并发矩阵：{matrixError}
        </div>
      {:else if selectedIds.length === 0}
        <div class="rounded-lg border border-dashed p-4 text-center text-sm text-muted-foreground">
          请在下方勾选 2~4 个希望同时调用的模型，系统将实时校验它们能否在当前资源池矩阵中无冲突共存，并自动生成并发调用代码。
        </div>
      {:else if checkResult}
        {#if checkResult.can_coexist}
          <div class="rounded-lg border border-emerald-500/45 bg-emerald-500/10 p-3.5">
            <div class="flex flex-wrap items-center gap-2">
              <CheckCircle2 class="size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
              <span class="text-sm font-semibold text-emerald-800 dark:text-emerald-200">
                可同时稳定运行，互不影响（已选 {checkResult.selected.length} 个模型）
              </span>
              {#if checkResult.matching_set}
                <span class="rounded border border-emerald-500/35 bg-background/70 px-1.5 py-0.5 font-mono text-[0.6875rem] text-muted-foreground">
                  匹配矩阵：{checkResult.matching_set}
                </span>
              {/if}
              {#if checkLoading}
                <span class="text-muted-foreground text-xs">校验中…</span>
              {/if}
            </div>

            {#if checkResult.evictions_now.length > 0}
              <div class="mt-2 flex items-start gap-2 rounded-md border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 text-xs text-amber-900 dark:text-amber-200">
                <AlertTriangle class="mt-0.5 size-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
                <span>
                  所选组合内部互相兼容，但<strong>立即调用会卸载</strong>当前正在运行的：
                  <code class="font-mono font-semibold">{checkResult.evictions_now.join("、")}</code>。
                </span>
              </div>
            {:else if checkResult.running_now.length > 0}
              <p class="text-muted-foreground mt-1.5 text-xs">
                当前运行中的 <code class="font-mono">{checkResult.running_now.join("、")}</code> 均不会受到影响。
              </p>
            {/if}
          </div>
        {:else}
          <div class="rounded-lg border border-rose-500/45 bg-rose-500/10 p-3.5">
            <div class="flex flex-wrap items-center gap-2">
              <XCircle class="size-4 shrink-0 text-rose-600 dark:text-rose-400" />
              <span class="text-sm font-semibold text-rose-800 dark:text-rose-200">
                存在资源池冲突，无法同时常驻（后调用者会卸载先调用者）
              </span>
            </div>
            {#if checkResult.conflict_pairs.length > 0}
              <div class="mt-2 flex flex-wrap gap-1.5">
                {#each checkResult.conflict_pairs as [a, b] (`${a}-${b}`)}
                  <span class="rounded border border-rose-500/35 bg-background/80 px-2 py-0.5 font-mono text-xs text-rose-700 dark:text-rose-300">
                    {a} ✕ {b}
                  </span>
                {/each}
              </div>
            {/if}
            <p class="text-muted-foreground mt-2 text-xs">
              建议取消其中冲突的模型，或改用不同物理槽位（例如 <code>alpha</code> + <code>beta</code> + <code>gpu-worker</code>）进行并发组合。
            </p>
          </div>
        {/if}
      {/if}

      <!-- Model Selection Grid Grouped by Physical Slot -->
      <div class="grid gap-3 md:grid-cols-2">
        {#each slotGroups as grp (grp.key)}
          <Card.Root class="gap-0 overflow-hidden py-0">
            <Card.Header class="border-b bg-muted/25 px-3.5 py-2">
              <Card.Title class="text-xs font-semibold">{grp.title}</Card.Title>
              <p class="text-muted-foreground text-[0.6875rem]">{grp.subtitle}</p>
            </Card.Header>
            <Card.Content class="space-y-1.5 p-2.5">
              {#each grp.models as m (m.id)}
                {@const parsed = splitModelNodeTag(m.name || m.id)}
                {@const isSelected = selectedIds.includes(m.id)}
                {@const canAdd = isPairwiseCompatibleWithSelection(m.id)}
                {@const isLive = m.state === "ready" || m.state === "starting"}
                <button
                  type="button"
                  onclick={() => toggleModel(m.id)}
                  aria-pressed={isSelected}
                  class={`flex w-full cursor-pointer items-center gap-2.5 rounded-md border px-2.5 py-2 text-left transition-colors ${
                    isSelected
                      ? "border-primary bg-primary/10 ring-1 ring-primary/30"
                      : canAdd
                        ? "border-border bg-background hover:bg-muted/50"
                        : "border-border/60 bg-muted/25 opacity-75 hover:opacity-100"
                  }`}
                >
                  <span
                    class={`flex size-4 shrink-0 items-center justify-center rounded border text-[0.625rem] ${
                      isSelected
                        ? "border-primary bg-primary text-primary-foreground"
                        : "border-muted-foreground/40"
                    }`}
                  >
                    {#if isSelected}
                      <Check class="size-3" />
                    {/if}
                  </span>

                  <div class="min-w-0 flex-1">
                    <div class="flex flex-wrap items-center gap-1.5">
                      <span class={`size-2 shrink-0 rounded-full ${isLive ? "bg-emerald-500" : "bg-muted-foreground/35"}`}></span>
                      <span class="truncate text-xs font-medium">{parsed.cleanName}</span>
                      {#if parsed.nodeTag}
                        <span class={`rounded border px-1 font-mono text-[0.6rem] leading-4 ${parsed.badgeClass}`}>
                          {parsed.nodeTag}
                        </span>
                      {/if}
                    </div>
                    <div class="text-muted-foreground truncate font-mono text-[0.6875rem]">
                      {m.id}
                    </div>
                  </div>

                  {#if !isSelected && selectedIds.length > 0}
                    {#if canAdd}
                      <span class="shrink-0 rounded bg-emerald-500/15 px-1.5 py-0.5 text-[0.625rem] font-medium text-emerald-700 dark:text-emerald-300">
                        可叠加
                      </span>
                    {:else}
                      <span class="shrink-0 rounded bg-rose-500/15 px-1.5 py-0.5 text-[0.625rem] font-medium text-rose-700 dark:text-rose-300">
                        与已选冲突
                      </span>
                    {/if}
                  {:else if isLive}
                    <span class="shrink-0 rounded bg-emerald-500/15 px-1.5 py-0.5 text-[0.625rem] font-medium text-emerald-700 dark:text-emerald-300">
                      运行中
                    </span>
                  {/if}
                </button>
              {/each}
            </Card.Content>
          </Card.Root>
        {/each}
      </div>

      <!-- Generated Multi-Model Concurrent Code -->
      {#if selectedModels.length > 0}
        <Card.Root class="gap-0 overflow-hidden py-0">
          <Card.Header class="flex flex-wrap items-center justify-between gap-2 border-b px-3.5 py-2.5 sm:px-4">
            <div class="flex items-center gap-2">
              <Code2 class="size-4 text-primary" />
              <Card.Title class="text-sm font-semibold">
                多模型并发调用代码（已选 {selectedModels.length} 个模型）
              </Card.Title>
            </div>
            <Button
              variant="outline"
              size="sm"
              class="h-7 text-xs"
              onclick={() =>
                void doCopy(
                  `multi-${multiCodeTab}`,
                  multiCodeTab === "python"
                    ? multiPythonCode
                    : multiCodeTab === "curl"
                      ? multiCurlCode
                      : multiClientChecklist,
                )}
            >
              {#if copiedKey === `multi-${multiCodeTab}`}
                <Check class="size-3.5 text-emerald-500" /> 已复制
              {:else}
                <Copy class="size-3.5" /> 复制代码
              {/if}
            </Button>
          </Card.Header>
          <Card.Content class="p-3.5 sm:p-4">
            <Tabs bind:value={multiCodeTab}>
              <TabsList class="mb-2">
                <TabsTrigger value="python">Python (asyncio 并发)</TabsTrigger>
                <TabsTrigger value="curl">cURL 并发</TabsTrigger>
                <TabsTrigger value="checklist">客户端配置清单</TabsTrigger>
              </TabsList>
              <TabsContent value="python">
                <pre class="bg-muted/60 max-w-full overflow-x-auto rounded-md border p-3 font-mono text-xs leading-relaxed"><code>{multiPythonCode}</code></pre>
              </TabsContent>
              <TabsContent value="curl">
                <pre class="bg-muted/60 max-w-full overflow-x-auto rounded-md border p-3 font-mono text-xs leading-relaxed"><code>{multiCurlCode}</code></pre>
              </TabsContent>
              <TabsContent value="checklist">
                <pre class="bg-muted/60 max-w-full overflow-x-auto rounded-md border p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-words"><code>{multiClientChecklist}</code></pre>
              </TabsContent>
            </Tabs>
          </Card.Content>
        </Card.Root>
      {/if}
    </TabsContent>

    <!-- Tab 2: Single Model Quick API Lookup -->
    <TabsContent value="single" class="mt-3 space-y-3 sm:mt-4 sm:space-y-4">
      <div class="flex flex-wrap gap-1.5">
        {#each localModels as m (m.id)}
          {@const parsed = splitModelNodeTag(m.name || m.id)}
          {@const isCurrent = selectedSingleModel?.id === m.id}
          {@const isLive = m.state === "ready" || m.state === "starting"}
          <button
            type="button"
            onclick={() => (singleModelId = m.id)}
            class={`inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-xs transition-colors ${
              isCurrent
                ? "border-primary bg-primary text-primary-foreground font-medium"
                : "border-border bg-card hover:bg-muted/60"
            }`}
          >
            <span class={`size-2 shrink-0 rounded-full ${isLive ? (isCurrent ? "bg-emerald-300" : "bg-emerald-500") : "bg-muted-foreground/40"}`}></span>
            <span>{parsed.cleanName}</span>
            {#if parsed.nodeTag}
              <span
                class={`rounded border px-1 font-mono text-[0.6rem] leading-4 ${
                  isCurrent ? "border-primary-foreground/35 bg-primary-foreground/15 text-primary-foreground" : parsed.badgeClass
                }`}
              >
                {parsed.nodeTag}
              </span>
            {/if}
          </button>
        {/each}
      </div>

      {#if selectedSingleModel}
        <ModelApiTab model={selectedSingleModel} {matrix} />
      {:else}
        <div class="rounded-lg border p-6 text-center text-sm text-muted-foreground">
          暂无可用本地模型。
        </div>
      {/if}
    </TabsContent>
  </Tabs>
</div>
