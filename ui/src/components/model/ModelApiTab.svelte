<script lang="ts">
  import { onMount } from "svelte";
  import { link } from "svelte-spa-router";
  import {
    AlertTriangle,
    Check,
    CheckCircle2,
    Code2,
    Copy,
    Layers,
    Link2,
    ShieldCheck,
    XCircle,
  } from "@lucide/svelte";
  import type { Model } from "../../lib/types";
  import {
    getConcurrencyMatrix,
    models as allModels,
    type ConcurrencyMatrixResponse,
  } from "../../stores/api";
  import { copyText } from "../../lib/clipboard";
  import { splitModelNodeTag } from "../../lib/nodeBadge";
  import {
    buildClientConfigText,
    buildModelEndpointInfo,
    buildSingleModelCurl,
    buildSingleModelPython,
  } from "../../lib/apiSnippets";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Tabs, TabsContent, TabsList, TabsTrigger } from "$lib/components/ui/tabs/index.js";

  interface Props {
    model: Model;
    matrix?: ConcurrencyMatrixResponse | null;
  }

  let { model, matrix = null }: Props = $props();

  let loadedMatrix = $state<ConcurrencyMatrixResponse | null>(null);
  let matrixError = $state<string | null>(null);
  let useDedicated = $state(false);
  let codeTab = $state("python");
  let copiedKey = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;

  let activeMatrix = $derived(matrix ?? loadedMatrix);

  onMount(() => {
    if (!matrix) {
      void getConcurrencyMatrix()
        .then((res) => {
          loadedMatrix = res;
        })
        .catch((err) => {
          matrixError = err instanceof Error ? err.message : String(err);
        });
    }
    return () => {
      if (copyTimer) clearTimeout(copyTimer);
    };
  });

  async function doCopy(key: string, value: string) {
    if (!(await copyText(value))) return;
    copiedKey = key;
    if (copyTimer) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => {
      copiedKey = null;
    }, 1800);
  }

  let endpoint = $derived(buildModelEndpointInfo(model));
  let parsedSelf = $derived(splitModelNodeTag(model.name || model.id));

  let relation = $derived(
    activeMatrix?.models.find((m) => m.id === model.id) ?? null,
  );

  let modelById = $derived(
    new Map($allModels.map((m) => [m.id, m])),
  );

  let compatibleModels = $derived(
    (relation?.compatible_with ?? [])
      .map((id) => modelById.get(id))
      .filter((m): m is Model => !!m),
  );

  let conflictingModels = $derived(
    (relation?.conflicts_with ?? [])
      .map((id) => modelById.get(id))
      .filter((m): m is Model => !!m),
  );

  let runningOtherModels = $derived(
    $allModels.filter(
      (m) => !m.peerID && m.id !== model.id && (m.state === "ready" || m.state === "starting"),
    ),
  );

  let runningConflicts = $derived(
    runningOtherModels.filter((m) => relation?.conflicts_with.includes(m.id)),
  );

  let runningCompatible = $derived(
    runningOtherModels.filter((m) => relation?.compatible_with.includes(m.id)),
  );

  let pythonCode = $derived(buildSingleModelPython(model, { useDedicated }));
  let curlCode = $derived(buildSingleModelCurl(model, { useDedicated }));
  let clientText = $derived(buildClientConfigText(model));

  function isLive(m: Model): boolean {
    return m.state === "ready" || m.state === "starting";
  }
</script>

<div class="space-y-3 sm:space-y-4">
  <!-- Live concurrency safety banner -->
  {#if model.state === "ready"}
    <div class="flex items-start gap-2.5 rounded-lg border border-emerald-500/40 bg-emerald-500/10 px-3.5 py-2.5 text-sm">
      <CheckCircle2 class="mt-0.5 size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
      <div class="min-w-0">
        <span class="font-medium text-emerald-800 dark:text-emerald-200">本模型当前已就绪</span>
        <span class="text-muted-foreground ml-1.5 text-xs">
          可直接并发调用，无需等待加载，也不会影响其他已运行的兼容模型。
        </span>
      </div>
    </div>
  {:else if runningConflicts.length > 0}
    <div class="flex items-start gap-2.5 rounded-lg border border-amber-500/45 bg-amber-500/10 px-3.5 py-2.5 text-sm">
      <AlertTriangle class="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400" />
      <div class="min-w-0">
        <div class="font-medium text-amber-900 dark:text-amber-200">
          调用本模型会触发同池切换
        </div>
        <p class="text-muted-foreground mt-0.5 text-xs">
          当前正在运行且与本模型互斥的模型：
          {#each runningConflicts as rc, idx (rc.id)}
            {#if idx > 0}、{/if}
            <code class="text-foreground font-mono font-medium">{rc.id}</code>
          {/each}
          。现在请求本模型会将其自动卸载；如需同时并发，请在下方选择绿色兼容组合。
        </p>
      </div>
    </div>
  {:else if activeMatrix}
    <div class="flex items-start gap-2.5 rounded-lg border border-emerald-500/35 bg-emerald-500/5 px-3.5 py-2.5 text-sm">
      <ShieldCheck class="mt-0.5 size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
      <div class="min-w-0">
        <span class="font-medium text-emerald-800 dark:text-emerald-200">现在调用不会踢掉任何运行中模型</span>
        {#if runningCompatible.length > 0}
          <span class="text-muted-foreground ml-1.5 text-xs">
            可与当前运行中的 {runningCompatible.map((m) => m.id).join("、")} 安全共存。
          </span>
        {:else}
          <span class="text-muted-foreground ml-1.5 text-xs">
            当前无冲突运行实例，调用本模型后会自动按需加载。
          </span>
        {/if}
      </div>
    </div>
  {/if}

  <!-- Endpoints card -->
  <Card.Root class="gap-0 overflow-hidden py-0">
    <Card.Header class="flex flex-wrap items-center justify-between gap-2 border-b px-3.5 py-2.5 sm:px-4">
      <div class="flex flex-wrap items-center gap-2">
        <Link2 class="size-4 text-primary" />
        <Card.Title class="text-sm font-semibold">专属 API 接入参数</Card.Title>
        <span class="rounded bg-muted px-1.5 py-0.5 text-[0.6875rem] text-muted-foreground">
          {endpoint.kindLabel}
        </span>
        {#if parsedSelf.nodeTag}
          <span class={`inline-flex items-center rounded border px-1.5 py-0 font-mono text-[0.6875rem] font-medium ${parsedSelf.badgeClass}`}>
            {parsedSelf.nodeTag}
          </span>
        {/if}
      </div>
      <a
        href="/api-access?models={encodeURIComponent(model.id)}"
        use:link
        class="text-primary hover:underline inline-flex items-center gap-1 text-xs font-medium"
      >
        <Layers class="size-3.5" />
        多模型并发搭配
      </a>
    </Card.Header>
    <Card.Content class="divide-y p-0 text-sm">
      <!-- Model ID -->
      <div class="flex flex-col gap-1.5 px-3.5 py-2.5 sm:flex-row sm:items-center sm:justify-between sm:px-4">
        <div class="min-w-0">
          <div class="text-muted-foreground text-xs font-medium">
            精确 Model ID <span class="font-normal">（API 请求体 <code>model</code> 字段请务必填此值）</span>
          </div>
          <code class="mt-0.5 block font-mono text-xs font-semibold break-all text-foreground sm:text-sm">
            {model.id}
          </code>
        </div>
        <Button
          variant="outline"
          size="sm"
          class="h-7 shrink-0 self-start text-xs sm:self-center"
          onclick={() => void doCopy("model-id", model.id)}
        >
          {#if copiedKey === "model-id"}
            <Check class="size-3.5 text-emerald-500" /> 已复制
          {:else}
            <Copy class="size-3.5" /> 复制 ID
          {/if}
        </Button>
      </div>

      <!-- Unified Base URL -->
      {#if endpoint.kind !== "document"}
        <div class="flex flex-col gap-1.5 px-3.5 py-2.5 sm:flex-row sm:items-center sm:justify-between sm:px-4">
          <div class="min-w-0">
            <div class="text-muted-foreground text-xs font-medium">
              统一 OpenAI Base URL <span class="text-emerald-600 dark:text-emerald-400 font-normal">（推荐：多模型并发共用此地址）</span>
            </div>
            <code class="mt-0.5 block font-mono text-xs break-all text-foreground">
              {endpoint.unifiedBaseUrl}
            </code>
          </div>
          <Button
            variant="outline"
            size="sm"
            class="h-7 shrink-0 self-start text-xs sm:self-center"
            onclick={() => void doCopy("unified-url", endpoint.unifiedBaseUrl)}
          >
            {#if copiedKey === "unified-url"}
              <Check class="size-3.5 text-emerald-500" /> 已复制
            {:else}
              <Copy class="size-3.5" /> 复制地址
            {/if}
          </Button>
        </div>
      {/if}

      <!-- Dedicated Direct URL -->
      <div class="flex flex-col gap-1.5 px-3.5 py-2.5 sm:flex-row sm:items-center sm:justify-between sm:px-4">
        <div class="min-w-0">
          <div class="text-muted-foreground text-xs font-medium">
            单模型专属直达 URL <span class="font-normal">（锁定路由至本模型上游，适合独立配置或非标端点）</span>
          </div>
          <code class="mt-0.5 block font-mono text-xs break-all text-foreground">
            {endpoint.dedicatedBaseUrl}
          </code>
        </div>
        <Button
          variant="outline"
          size="sm"
          class="h-7 shrink-0 self-start text-xs sm:self-center"
          onclick={() => void doCopy("dedicated-url", endpoint.dedicatedBaseUrl)}
        >
          {#if copiedKey === "dedicated-url"}
            <Check class="size-3.5 text-emerald-500" /> 已复制
          {:else}
            <Copy class="size-3.5" /> 复制专属 URL
          {/if}
        </Button>
      </div>

      <!-- API Key -->
      {#if endpoint.kind !== "document"}
        <div class="flex flex-col gap-1.5 px-3.5 py-2.5 sm:flex-row sm:items-center sm:justify-between sm:px-4">
          <div class="min-w-0">
            <div class="text-muted-foreground text-xs font-medium">API Key</div>
            <div class="mt-0.5 text-xs text-foreground">
              <code class="rounded bg-muted px-1.5 py-0.5 font-mono">{endpoint.apiKeyPlaceholder}</code>
              <span class="text-muted-foreground ml-1.5">（内网 / Tailscale 认证下任意非空字符串均可）</span>
            </div>
          </div>
          <Button
            variant="outline"
            size="sm"
            class="h-7 shrink-0 self-start text-xs sm:self-center"
            onclick={() => void doCopy("api-key", endpoint.apiKeyPlaceholder)}
          >
            {#if copiedKey === "api-key"}
              <Check class="size-3.5 text-emerald-500" /> 已复制
            {:else}
              <Copy class="size-3.5" /> 复制
            {/if}
          </Button>
        </div>
      {/if}
    </Card.Content>
  </Card.Root>

  <!-- Coexistence & Conflict Matrix Card -->
  <Card.Root class="gap-0 overflow-hidden py-0">
    <Card.Header class="border-b px-3.5 py-2.5 sm:px-4">
      <Card.Title class="text-sm font-semibold">并发共存与互斥关系（实时读取算力矩阵）</Card.Title>
    </Card.Header>
    <Card.Content class="space-y-4 p-3.5 sm:p-4">
      {#if matrixError}
        <p class="text-xs text-destructive">读取并发矩阵失败：{matrixError}</p>
      {:else if !activeMatrix}
        <p class="text-xs text-muted-foreground">正在加载算力并发矩阵…</p>
      {:else}
        <div class="grid gap-4 md:grid-cols-2">
          <!-- Compatible -->
          <div class="rounded-lg border border-emerald-500/30 bg-emerald-500/5 p-3">
            <div class="mb-2 flex items-center gap-1.5 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
              <CheckCircle2 class="size-3.5 shrink-0" />
              可同时并发运行，互不影响（{compatibleModels.length} 个）
            </div>
            {#if compatibleModels.length === 0}
              <p class="text-muted-foreground text-xs">当前配置下无其他可共存模型。</p>
            {:else}
              <div class="flex flex-wrap gap-1.5">
                {#each compatibleModels as cm (cm.id)}
                  {@const parsed = splitModelNodeTag(cm.name || cm.id)}
                  <a
                    href="/api-access?models={encodeURIComponent(model.id)},{encodeURIComponent(cm.id)}"
                    use:link
                    class="bg-background hover:border-emerald-500/60 inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs transition-colors"
                    title="点击进入并发搭配器，生成与 {cm.id} 同时调用的代码"
                  >
                    <span class={`size-2 shrink-0 rounded-full ${isLive(cm) ? "bg-emerald-500" : "bg-muted-foreground/35"}`}></span>
                    <span class="font-medium">{parsed.cleanName}</span>
                    {#if parsed.nodeTag}
                      <span class={`rounded border px-1 font-mono text-[0.6rem] leading-4 ${parsed.badgeClass}`}>
                        {parsed.nodeTag}
                      </span>
                    {/if}
                  </a>
                {/each}
              </div>
              <p class="text-muted-foreground mt-2 text-[0.6875rem]">
                点击任意兼容模型，可直接生成与本模型同时并发调用的示例代码。
              </p>
            {/if}
          </div>

          <!-- Conflicts -->
          <div class="rounded-lg border border-rose-500/25 bg-rose-500/5 p-3">
            <div class="mb-2 flex items-center gap-1.5 text-xs font-semibold text-rose-700 dark:text-rose-300">
              <XCircle class="size-3.5 shrink-0" />
              同池互斥，同时调用会触发卸载（{conflictingModels.length} 个）
            </div>
            {#if conflictingModels.length === 0}
              <p class="text-muted-foreground text-xs">无冲突模型，可与平台所有其他模型共存。</p>
            {:else}
              <div class="flex flex-wrap gap-1.5">
                {#each conflictingModels as cf (cf.id)}
                  {@const parsed = splitModelNodeTag(cf.name || cf.id)}
                  <a
                    href="/models/{encodeURIComponent(cf.id)}?tab=api"
                    use:link
                    class={`bg-background inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs transition-colors ${
                      isLive(cf) ? "border-amber-500/60 ring-1 ring-amber-500/30" : "hover:border-border"
                    }`}
                    title={isLive(cf) ? "该互斥模型当前正在运行！" : "点击查看该模型 API"}
                  >
                    <span class={`size-2 shrink-0 rounded-full ${isLive(cf) ? "bg-amber-500 animate-pulse" : "bg-muted-foreground/35"}`}></span>
                    <span>{parsed.cleanName}</span>
                    {#if isLive(cf)}
                      <span class="rounded bg-amber-500/15 px-1 text-[0.6rem] font-semibold text-amber-700 dark:text-amber-300">
                        运行中
                      </span>
                    {/if}
                    {#if parsed.nodeTag}
                      <span class={`rounded border px-1 font-mono text-[0.6rem] leading-4 ${parsed.badgeClass}`}>
                        {parsed.nodeTag}
                      </span>
                    {/if}
                  </a>
                {/each}
              </div>
            {/if}
          </div>
        </div>
      {/if}
    </Card.Content>
  </Card.Root>

  <!-- Ready-to-use Code Snippets -->
  <Card.Root class="gap-0 overflow-hidden py-0">
    <Card.Header class="flex flex-wrap items-center justify-between gap-2 border-b px-3.5 py-2.5 sm:px-4">
      <div class="flex items-center gap-2">
        <Code2 class="size-4 text-primary" />
        <Card.Title class="text-sm font-semibold">调用示例</Card.Title>
      </div>
      {#if endpoint.kind !== "document"}
        <div class="flex items-center gap-1 rounded-md border bg-muted/40 p-0.5 text-xs">
          <button
            type="button"
            class={`cursor-pointer rounded px-2 py-1 transition-colors ${!useDedicated ? "bg-background font-medium text-foreground shadow-2xs" : "text-muted-foreground hover:text-foreground"}`}
            onclick={() => (useDedicated = false)}
          >
            统一 /v1
          </button>
          <button
            type="button"
            class={`cursor-pointer rounded px-2 py-1 transition-colors ${useDedicated ? "bg-background font-medium text-foreground shadow-2xs" : "text-muted-foreground hover:text-foreground"}`}
            onclick={() => (useDedicated = true)}
          >
            专属直达
          </button>
        </div>
      {/if}
    </Card.Header>
    <Card.Content class="p-3.5 sm:p-4">
      <Tabs bind:value={codeTab}>
        <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
          <TabsList>
            <TabsTrigger value="python">Python</TabsTrigger>
            <TabsTrigger value="curl">cURL</TabsTrigger>
            <TabsTrigger value="client">第三方客户端</TabsTrigger>
          </TabsList>
          <Button
            variant="outline"
            size="sm"
            class="h-7 text-xs"
            onclick={() =>
              void doCopy(
                `code-${codeTab}`,
                codeTab === "python" ? pythonCode : codeTab === "curl" ? curlCode : clientText,
              )}
          >
            {#if copiedKey === `code-${codeTab}`}
              <Check class="size-3.5 text-emerald-500" /> 已复制代码
            {:else}
              <Copy class="size-3.5" /> 复制
            {/if}
          </Button>
        </div>

        <TabsContent value="python">
          <pre class="bg-muted/60 max-w-full overflow-x-auto rounded-md border p-3 font-mono text-xs leading-relaxed"><code>{pythonCode}</code></pre>
        </TabsContent>
        <TabsContent value="curl">
          <pre class="bg-muted/60 max-w-full overflow-x-auto rounded-md border p-3 font-mono text-xs leading-relaxed"><code>{curlCode}</code></pre>
        </TabsContent>
        <TabsContent value="client">
          <pre class="bg-muted/60 max-w-full overflow-x-auto rounded-md border p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-words"><code>{clientText}</code></pre>
        </TabsContent>
      </Tabs>
    </Card.Content>
  </Card.Root>
</div>
