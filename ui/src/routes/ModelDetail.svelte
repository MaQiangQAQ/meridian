<script lang="ts">
  import { params, querystring } from "svelte-spa-router";
  import { models } from "../stores/api";
  import {
    clearLoadError,
    formatElapsedSec,
    loadErrors,
    loadingMessage,
    loadingPercent,
    pendingLoads,
    pendingLoadStartedAt,
    statusDotColor,
  } from "../stores/modelLoad";
  import type { Model } from "../lib/types";
  import ModelLoadButton from "../components/ModelLoadButton.svelte";
  import CopyableId from "../components/CopyableId.svelte";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Tabs, TabsList, TabsTrigger, TabsContent } from "$lib/components/ui/tabs/index.js";
  import { AlertTriangle, ExternalLink, Loader2, X } from "@lucide/svelte";
  import ModelActivityTab from "../components/model/ModelActivityTab.svelte";
  import ModelLogsTab from "../components/model/ModelLogsTab.svelte";
  import ModelDetailsTab from "../components/model/ModelDetailsTab.svelte";
  import ModelApiTab from "../components/model/ModelApiTab.svelte";
  import { splitModelNodeTag } from "../lib/nodeBadge";
  import { modelServerPath } from "../lib/modelUtils";
  import { formatAbsoluteTime, formatUptime } from "../lib/format";

  let modelId = $derived($params?.id ?? "");
  let activeTab = $state("activity");

  $effect(() => {
    const requested = new URLSearchParams($querystring ?? "").get("tab");
    if (requested === "api" || requested === "logs" || requested === "details" || requested === "activity") {
      activeTab = requested;
    }
  });

  // Resolve the route param to a model record by ID, falling back to an
  // alias match so links to alias targets (e.g. selector targets) resolve.
  let model = $derived<Model | undefined>(
    $models.find((m) => m.id === modelId) ??
      $models.find((m) => m.aliases?.includes(modelId)),
  );
  let resolvedId = $derived(model?.id ?? modelId);
  // Only show a separate name when it differs from the ID, so the ID isn't
  // displayed twice.
  let hasName = $derived(!!model?.name && model.name !== model.id);

  // Uptime ticks once a second while the model is ready. It counts from
  // readyAt, which is on this browser's clock, so it works even when the
  // server's clock differs; readySince is only shown in the tooltip.
  let readySince = $derived(model?.readySince);
  let readyAt = $derived(model?.readyAt);
  let isReady = $derived(readyAt !== undefined);
  let now = $state(Date.now());
  let isPendingLoad = $derived(!!(model && $pendingLoads[model.id]));
  let isPreparing = $derived(isPendingLoad && model?.state === "stopped");
  let isTransitioning = $derived(isPreparing || model?.state === "starting" || model?.state === "stopping");
  let transitionStartedAt = $state<number | undefined>(undefined);
  let loadErr = $derived(model ? $loadErrors[model.id] : undefined);

  $effect(() => {
    if (!model) {
      transitionStartedAt = undefined;
      return;
    }
    if (model.state === "ready" && $loadErrors[model.id]) {
      clearLoadError(model.id);
    }
    if (isTransitioning) {
      if (!transitionStartedAt) {
        transitionStartedAt = $pendingLoadStartedAt[model.id] ?? Date.now();
      }
    } else {
      transitionStartedAt = undefined;
    }
  });

  // Re-runs when a status update moves readyAt or a transition starts.
  $effect(() => {
    if (readyAt === undefined && !isTransitioning) return;
    now = Date.now();
    const timer = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(timer);
  });
  let uptime = $derived(readyAt !== undefined ? formatUptime(now - readyAt) : "");
  let transitionElapsed = $derived(formatElapsedSec(transitionStartedAt, now));

  // Loading progress the upstream reports through its health check while starting.
  let percent = $derived(loadingPercent(model));
  let message = $derived(loadingMessage(model));

  const stateLabels: Record<string, string> = {
    ready: "已就绪",
    starting: "启动中",
    stopping: "停止中",
    stopped: "未加载",
    shutdown: "已关闭",
    unknown: "未知",
  };
</script>

<div class="flex h-full flex-col gap-3 overflow-y-auto p-0 sm:gap-4 sm:p-2">
  {#if !model}
    <Card.Root class="shrink-0 p-6">
      <p class="text-muted-foreground">未找到模型“{modelId}”。</p>
      <a href="/" class="text-primary hover:underline">返回演练场</a>
    </Card.Root>
  {:else}
    <Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
      <Card.Header class="shrink-0 gap-2 px-4 py-3">
        <div class="flex items-start gap-2">
          <div class="flex min-w-0 flex-1 flex-col gap-1">
            {#if hasName}
              {@const parsedTitle = splitModelNodeTag(model.name || model.id)}
              <Card.Title class="flex flex-wrap items-center gap-2 text-lg break-words">
                <span>{parsedTitle.cleanName}</span>
                {#if parsedTitle.nodeTag}
                  <span class={`inline-flex shrink-0 items-center rounded border px-1.5 py-0 font-mono text-xs font-medium ${parsedTitle.badgeClass}`}>
                    {parsedTitle.nodeTag}
                  </span>
                {/if}
              </Card.Title>
            {:else}
              <Card.Title class="-ml-1 text-lg">
                <CopyableId value={model.id} />
              </Card.Title>
            {/if}
            <div class="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
              {#if hasName}
                <CopyableId value={model.id} class="-ml-1 font-mono text-xs" />
              {/if}
              {#if isPreparing}
                <span class="bg-warning/15 text-warning inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium">
                  <Loader2 class="size-3 animate-spin" />
                  准备启动中{#if transitionElapsed}&nbsp;<span class="tabular-nums">{transitionElapsed}</span>{/if}
                </span>
              {:else if model.state === "starting"}
                <span class="bg-warning/15 text-warning inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium">
                  <Loader2 class="size-3 animate-spin" />
                  启动中{#if percent !== undefined}&nbsp;<span class="tabular-nums">{percent}%</span>{:else if transitionElapsed}&nbsp;<span class="tabular-nums">{transitionElapsed}</span>{/if}
                </span>
              {:else if model.state === "stopping"}
                <span class="bg-warning/15 text-warning inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium">
                  <Loader2 class="size-3 animate-spin" />
                  停止中{#if transitionElapsed}&nbsp;<span class="tabular-nums">{transitionElapsed}</span>{/if}
                </span>
              {:else}
                <span class="text-xs uppercase tracking-wide">{stateLabels[model.state] ?? model.state}</span>
              {/if}
              {#if isReady}
                <span class="text-xs" title={readySince ? `就绪于 ${formatAbsoluteTime(readySince)}` : undefined}>
                  已运行 {uptime}
                </span>
              {/if}
            </div>
          </div>
          <div class="flex shrink-0 items-center gap-2">
            {#if !model.peerID}
              <a
                href={modelServerPath(resolvedId)}
                target="_blank"
                rel="noopener noreferrer"
                class="text-muted-foreground hover:text-foreground"
                title="打开模型服务"
                aria-label="打开模型服务"
              >
                <ExternalLink class="size-4" />
              </a>
              <ModelLoadButton {model} size="sm" />
            {/if}
          </div>
        </div>
        {#if model.description}
          <p class="text-muted-foreground text-sm"><em>{model.description}</em></p>
        {/if}
        {#if message}
          <p class="text-muted-foreground text-xs break-words">{message}</p>
        {/if}
        {#if loadErr}
          <div class="bg-destructive/10 text-destructive border-destructive/20 flex items-center gap-2 rounded-md border px-2.5 py-1.5 text-xs">
            <AlertTriangle class="size-3.5 shrink-0" />
            <span class="min-w-0 flex-1 break-all">启动失败：{loadErr}</span>
            <button
              type="button"
              onclick={() => { activeTab = "logs"; }}
              class="shrink-0 underline underline-offset-2 hover:opacity-80"
            >
              查看日志
            </button>
            <button
              type="button"
              onclick={() => clearLoadError(model.id)}
              class="shrink-0 rounded p-0.5 hover:bg-destructive/15"
              aria-label="关闭错误提示"
            >
              <X class="size-3.5" />
            </button>
          </div>
        {/if}
        {#if model.aliases && model.aliases.length > 0}
          <div class="text-muted-foreground flex flex-wrap items-center gap-x-1 gap-y-1 text-xs">
            <span>别名：</span>
            {#each model.aliases as alias (alias)}
              <CopyableId value={alias} class="font-mono" />
            {/each}
          </div>
        {/if}
      </Card.Header>
      <!-- Load status bar; the state text in the header carries it for screen readers. -->
      {#if percent !== undefined}
        <!-- The upstream reports progress, so fill the bar to it instead of pulsing. -->
        <div aria-hidden="true" class="bg-muted h-1 w-full shrink-0">
          <div class="bg-warning h-full transition-[width] duration-500" style:width="{percent}%"></div>
        </div>
      {:else}
        <div
          aria-hidden="true"
          class={`h-1 w-full shrink-0 transition-colors ${statusDotColor(model)}`}
          class:animate-pulse={model.state === "starting" || model.state === "stopping"}
        ></div>
      {/if}
    </Card.Root>

    <Tabs bind:value={activeTab} class="min-h-[min(20rem,70vh)] flex-1">
      <TabsList variant="line" class="w-full justify-start overflow-x-auto [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        <TabsTrigger value="activity">调用记录</TabsTrigger>
        <TabsTrigger value="api">API 接入</TabsTrigger>
        <TabsTrigger value="logs">日志</TabsTrigger>
        <TabsTrigger value="details">详情</TabsTrigger>
      </TabsList>

      <!-- Activity -->
      <TabsContent value="activity">
        <ModelActivityTab modelId={resolvedId} />
      </TabsContent>

      <!-- API Access -->
      <TabsContent value="api">
        <ModelApiTab {model} />
      </TabsContent>

      <!-- Logs -->
      <TabsContent value="logs" class="min-h-0 flex-1">
        <ModelLogsTab modelId={resolvedId} />
      </TabsContent>

      <!-- Details -->
      <TabsContent value="details">
        <ModelDetailsTab model={model} />
      </TabsContent>
    </Tabs>
  {/if}
</div>
