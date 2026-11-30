<script lang="ts">
  import { onMount } from "svelte";
  import { link } from "svelte-spa-router";
  import {
    activeProfile,
    fetchPlaygroundModels,
    inferencePaused,
    models,
    pauseInference,
    profiles,
    resumeInference,
    selectorModels,
    unloadAllModels,
  } from "../stores/api";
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
  import { showUnlistedModels as showUnlisted, showCapabilityTags, groupByClass, collapsedSections } from "../stores/modelDisplay";
  import { listCapabilityBadges, capabilityBadgeClass } from "../lib/capabilities";
  import { groupModelsByClass, modelClassLabels, sectionStatusDotColor } from "../lib/modelClasses";
  import { splitModelNodeTag } from "../lib/nodeBadge";
  import type { Model } from "../lib/types";
  import ModelLoadButton from "../components/ModelLoadButton.svelte";
  import Tag from "../components/Tag.svelte";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import * as DropdownMenu from "$lib/components/ui/dropdown-menu/index.js";
  import { PowerOff, Loader2, ExternalLink, Boxes, Pause, Play, ChevronDown, SlidersHorizontal, Code2, AlertTriangle, X } from "@lucide/svelte";
  import { modelServerPath } from "../lib/modelUtils";

  let unloadingAll = $state(false);
  let togglingPause = $state(false);
  let loadClockNow = $state(Date.now());
  let startingSinceById = $state<Record<string, number>>({});

  let hasActiveTransition = $derived(
    Object.keys($pendingLoads).length > 0 ||
      $models.some((m) => m.state === "starting" || m.state === "stopping"),
  );

  $effect(() => {
    const next: Record<string, number> = { ...startingSinceById };
    let changed = false;
    const now = Date.now();
    for (const m of $models) {
      if (m.state === "ready" && $loadErrors[m.id]) {
        clearLoadError(m.id);
      }
      if (m.state === "starting" || m.state === "stopping") {
        if (!next[m.id]) {
          next[m.id] = $pendingLoadStartedAt[m.id] ?? now;
          changed = true;
        }
      } else if (next[m.id]) {
        delete next[m.id];
        changed = true;
      }
    }
    if (changed) startingSinceById = next;
  });

  $effect(() => {
    if (!hasActiveTransition) return;
    loadClockNow = Date.now();
    const timer = setInterval(() => {
      loadClockNow = Date.now();
    }, 1000);
    return () => clearInterval(timer);
  });

  onMount(() => {
    void fetchPlaygroundModels();
  });

  let visibleModels = $derived(
    $showUnlisted ? $models : $models.filter((m) => !m.unlisted)
  );
  let localModels = $derived(visibleModels.filter((model) => !model.peerID));
  // Sections in MODEL_CLASS_ORDER with only the non-empty ones rendered, so a
  // fleet without video models never sees an empty Video card.
  let localClassGroups = $derived(
    groupModelsByClass(localModels).filter((group) => group.models.length > 0)
  );
  // Unified view: one list, same locale-aware order the sections use, so
  // switching modes does not reshuffle models that stay visible.
  let sortedLocalModels = $derived(
    [...localModels].sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true }))
  );
  let peerModels = $derived(visibleModels.filter((model) => model.peerID));
  let selectedProfile = $derived(
    $profiles.find((profile) => profile.id === $activeProfile)
  );
  let profileMappings = $derived(
    Object.entries(selectedProfile?.pins ?? {}).sort(([a], [b]) =>
      a.localeCompare(b, undefined, { numeric: true })
    )
  );

  let readyCount = $derived($models.filter((m) => m.state === "ready").length);
  let anyReady = $derived(readyCount > 0);

  async function handleUnloadAll(): Promise<void> {
    unloadingAll = true;
    try {
      await unloadAllModels();
    } catch (e) {
      console.error(e);
    } finally {
      unloadingAll = false;
    }
  }

  function isSectionCollapsed(sectionId: string): boolean {
    return $collapsedSections[sectionId] === true;
  }

  function toggleSection(sectionId: string): void {
    collapsedSections.update((sections) => {
      const next = { ...sections };
      if (next[sectionId]) {
        delete next[sectionId];
      } else {
        next[sectionId] = true;
      }
      return next;
    });
  }

  async function handleTogglePause(): Promise<void> {
    togglingPause = true;
    try {
      if ($inferencePaused) {
        await resumeInference();
      } else {
        await pauseInference();
      }
    } catch (e) {
      console.error(e);
    } finally {
      togglingPause = false;
    }
  }

  const stateLabels: Record<string, string> = {
    ready: "已就绪",
    starting: "启动中",
    stopping: "停止中",
    stopped: "未加载",
    shutdown: "已关闭",
    unknown: "未知",
  };
</script>

{#snippet modelRow(model: Model)}
  {@const percent = loadingPercent(model)}
  {@const message = loadingMessage(model)}
  {@const parsedName = splitModelNodeTag(model.name || model.id)}
  {@const isPendingLoad = !!$pendingLoads[model.id]}
  {@const isPreparing = isPendingLoad && model.state === "stopped"}
  {@const isTransitioning = isPreparing || model.state === "starting" || model.state === "stopping"}
  {@const elapsed = formatElapsedSec(startingSinceById[model.id] ?? $pendingLoadStartedAt[model.id], loadClockNow)}
  {@const loadErr = $loadErrors[model.id]}
  <div class="hover:bg-muted/50 relative flex flex-col">
  <div class="relative flex flex-wrap items-center gap-x-2.5 gap-y-1.5 px-3 py-2.5 sm:flex-nowrap sm:gap-3 sm:px-4">
    {#if !model.peerID}
      <span class={`size-2.5 shrink-0 rounded-full ${statusDotColor(model, isPendingLoad)}`}></span>
    {/if}
    <a
      href="/models/{encodeURIComponent(model.id)}"
      use:link
      class="min-w-0 flex-1"
    >
      <div class="flex min-w-0 items-center gap-1.5">
        <span class="truncate text-sm font-medium">{parsedName.cleanName}</span>
        {#if parsedName.nodeTag}
          <span
            class={`inline-flex shrink-0 items-center rounded border px-1.5 py-0 font-mono text-[0.625rem] font-medium leading-4 ${parsedName.badgeClass}`}
            title={`运行节点：${parsedName.nodeTag}`}
          >
            {parsedName.nodeTag}
          </span>
        {/if}
      </div>
      <div class="text-muted-foreground truncate text-xs">
        {model.id}
        {#if model.aliases && model.aliases.length > 0}
          · {model.aliases.join(", ")}
        {/if}
      </div>
      {#if message}
        <div class="text-muted-foreground truncate text-xs italic" title={message}>{message}</div>
      {/if}
    </a>
    {#if $showCapabilityTags}
      {@const badges = listCapabilityBadges(model)}
      {#if badges.length > 0}
        <div class="hidden min-w-0 flex-wrap items-center gap-1 sm:flex">
          {#each badges as badge (badge.key)}
            <Tag class={`px-1.5 text-[0.625rem] ${capabilityBadgeClass[badge.key] ?? ""}`}>{badge.label}</Tag>
          {/each}
        </div>
      {/if}
    {/if}
    {#if isPreparing}
      <span class="bg-warning/15 text-warning inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium">
        <Loader2 class="size-3 animate-spin" />
        准备启动中{#if elapsed}&nbsp;<span class="tabular-nums">{elapsed}</span>{/if}
      </span>
    {:else if model.state === "starting"}
      <span class="bg-warning/15 text-warning inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium">
        <Loader2 class="size-3 animate-spin" />
        启动中{#if percent !== undefined}&nbsp;<span class="tabular-nums">{percent}%</span>{:else if elapsed}&nbsp;<span class="tabular-nums">{elapsed}</span>{/if}
      </span>
    {:else if model.state === "stopping"}
      <span class="bg-warning/15 text-warning inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium">
        <Loader2 class="size-3 animate-spin" />
        停止中{#if elapsed}&nbsp;<span class="tabular-nums">{elapsed}</span>{/if}
      </span>
    {:else}
      <span class="text-muted-foreground text-xs uppercase tracking-wide">
        {stateLabels[model.state] ?? model.state}
      </span>
    {/if}
    {#if model.unlisted}
      <Tag class="px-1.5 text-[0.625rem] uppercase">未列出</Tag>
    {/if}
    {#if !model.peerID}
      <a
        href="/models/{encodeURIComponent(model.id)}?tab=api"
        use:link
        class="text-muted-foreground hover:bg-muted hover:text-foreground inline-flex h-7 items-center gap-1 rounded-md border px-2 text-xs font-medium transition-colors"
        title="获取该模型的专属 API 与并发兼容信息"
        aria-label="获取 {model.id} 的专属 API"
      >
        <Code2 class="size-3.5" />
        <span class="hidden sm:inline">API</span>
      </a>
      <a
        href={modelServerPath(model.id)}
        target="_blank"
        rel="noopener noreferrer"
        class="text-muted-foreground hover:text-foreground"
        title="打开模型服务"
        aria-label="打开模型服务"
      >
        <ExternalLink class="size-4" />
      </a>
      <ModelLoadButton {model} />
    {/if}
    {#if percent !== undefined}
      <!-- Loading progress; the percentage next to the state carries it for screen readers. -->
      <div aria-hidden="true" class="bg-muted absolute inset-x-0 bottom-0 h-0.5">
        <div class="bg-warning h-full transition-[width] duration-500" style:width="{percent}%"></div>
      </div>
    {:else if isTransitioning}
      <div aria-hidden="true" class="bg-warning/20 absolute inset-x-0 bottom-0 h-0.5 overflow-hidden">
        <div class="bg-warning h-full w-1/3 animate-pulse"></div>
      </div>
    {/if}
  </div>
  {#if loadErr}
    <div class="bg-destructive/10 text-destructive border-destructive/20 mx-3 mb-2.5 flex items-center gap-2 rounded-md border px-2.5 py-1.5 text-xs sm:mx-4">
      <AlertTriangle class="size-3.5 shrink-0" />
      <span class="min-w-0 flex-1 break-all">启动失败：{loadErr}</span>
      <a
        href="/models/{encodeURIComponent(model.id)}?tab=logs"
        use:link
        class="shrink-0 underline underline-offset-2 hover:opacity-80"
      >
        查看日志
      </a>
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
  </div>
{/snippet}

{#snippet modelSection(sectionId: string, title: string, sectionModels: Model[])}
  {@const collapsed = isSectionCollapsed(sectionId)}
  {@const readyCount = sectionModels.filter((m) => m.state === "ready").length}
  <Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
    <Card.Header class="shrink-0 border-b px-3 py-2.5 sm:px-4">
      <button
        type="button"
        class="flex w-full cursor-pointer items-center gap-2"
        onclick={() => toggleSection(sectionId)}
        aria-expanded={!collapsed}
      >
        <span
          class={`size-2.5 shrink-0 rounded-full ${sectionStatusDotColor(sectionModels)}`}
          role="img"
          aria-label={`共 ${sectionModels.length} 个，${readyCount} 个已就绪`}
        ></span>
        <Card.Title class="text-sm">{title}</Card.Title>
        <span class="text-muted-foreground text-xs">{sectionModels.length}</span>
        <ChevronDown
          class={`text-muted-foreground ml-auto size-4 shrink-0 transition-transform ${collapsed ? "-rotate-90" : ""}`}
          aria-hidden="true"
        />
      </button>
    </Card.Header>
    {#if !collapsed}
      <Card.Content class="p-0">
      {#if sectionModels.length === 0}
        <div class="text-muted-foreground px-3 py-6 sm:px-4 text-center text-sm">
          暂无{title}
        </div>
      {:else}
        <div class="divide-y">
          {#each sectionModels as model (model.id)}
            {@render modelRow(model)}
          {/each}
        </div>
      {/if}
    </Card.Content>
    {/if}
  </Card.Root>
{/snippet}

{#snippet displayOptions()}
  <DropdownMenu.Root>
    <DropdownMenu.Trigger
      class="text-muted-foreground hover:bg-muted hover:text-foreground inline-flex size-7 items-center justify-center rounded-lg"
      title="显示选项"
      aria-label="显示选项"
    >
      <SlidersHorizontal class="size-4" />
    </DropdownMenu.Trigger>
    <DropdownMenu.Content align="end" class="min-w-[14rem]">
      <DropdownMenu.Label class="text-xs font-medium uppercase tracking-wider">
        显示选项
      </DropdownMenu.Label>
      <DropdownMenu.CheckboxItem
        checked={$groupByClass}
        onCheckedChange={(v) => groupByClass.set(!!v)}
        closeOnSelect={false}
      >
        <span class="flex-1">按类别分组</span>
      </DropdownMenu.CheckboxItem>
      <DropdownMenu.CheckboxItem
        checked={$showUnlisted}
        onCheckedChange={(v) => showUnlisted.set(!!v)}
        closeOnSelect={false}
      >
        <span class="flex-1">显示未列出的模型</span>
        <span class="text-muted-foreground text-xs">
          ({$models.filter((m) => m.unlisted).length})
        </span>
      </DropdownMenu.CheckboxItem>
    </DropdownMenu.Content>
  </DropdownMenu.Root>
{/snippet}

<div class="flex min-h-full flex-col gap-3 p-0 sm:gap-4 sm:p-2">
  <Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
    <Card.Header class="shrink-0 gap-2 border-b px-3 py-2.5 sm:px-4 sm:py-3">
      <div class="flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center">
        <div class="flex min-w-0 items-center gap-2">
          <Boxes class="size-5 shrink-0" />
          <Card.Title class="text-lg">模型</Card.Title>
          <span class="text-muted-foreground truncate text-sm">
            （{visibleModels.length} / {$models.length}）
          </span>
          <span class="text-muted-foreground text-xs uppercase tracking-wide">
            {readyCount} 已就绪
          </span>
        </div>
        <div class="flex flex-wrap items-center gap-2 sm:ml-auto">
          <a
            href="/api-access"
            use:link
            class="border-input bg-background hover:bg-accent hover:text-accent-foreground inline-flex h-8 flex-1 items-center justify-center gap-1.5 rounded-md border px-2.5 text-xs font-medium transition-colors sm:flex-none"
            title="查看多模型并发搭配与专属 API 地址"
          >
            <Code2 class="size-3.5" />
            API 与并发
          </a>
          <Button
            variant="outline"
            size="sm"
            class="flex-1 sm:flex-none"
            onclick={handleTogglePause}
            disabled={togglingPause}
            title={$inferencePaused
              ? "恢复接收推理请求"
              : "卸载全部模型并在恢复前拒绝所有推理请求"}
          >
            {#if togglingPause}
              <Loader2 class="size-3.5 animate-spin" />
            {:else if $inferencePaused}
              <Play class="size-3.5" />
            {:else}
              <Pause class="size-3.5" />
            {/if}
            {$inferencePaused ? "恢复" : "暂停"}
          </Button>
          <Button
            variant="outline"
            size="sm"
            class="flex-1 sm:flex-none"
            onclick={handleUnloadAll}
            disabled={!anyReady || unloadingAll}
          >
            {#if unloadingAll}
              <Loader2 class="size-3.5 animate-spin" />
            {:else}
              <PowerOff class="size-3.5" />
            {/if}
            全部卸载
          </Button>
          {@render displayOptions()}
        </div>
      </div>
    </Card.Header>
  </Card.Root>

  <div class="flex min-h-0 shrink-0 flex-col gap-3 sm:gap-4">
    {#if $profiles.length > 0}
      <Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
        <Card.Header class="shrink-0 border-b px-3 py-2.5 sm:px-4">
          <button
            type="button"
            class="flex w-full cursor-pointer flex-col gap-1"
            onclick={() => toggleSection("profiles")}
            aria-expanded={!isSectionCollapsed("profiles")}
          >
            <span class="flex items-center gap-2">
              <Card.Title class="text-sm">配置方案</Card.Title>
              {#if selectedProfile}
                <Tag>{$activeProfile}</Tag>
                <Tag class="bg-success/15 text-success">已启用</Tag>
              {/if}
              <span class="text-muted-foreground ml-auto text-xs">
                {profileMappings.length} 项映射
              </span>
              <ChevronDown
                class={`text-muted-foreground size-4 shrink-0 transition-transform ${isSectionCollapsed("profiles") ? "-rotate-90" : ""}`}
                aria-hidden="true"
              />
            </span>
            {#if selectedProfile?.description}
              <span class="text-muted-foreground text-left text-xs">{selectedProfile.description}</span>
            {/if}
          </button>
        </Card.Header>
        {#if !isSectionCollapsed("profiles")}
        <Card.Content class="p-0">
          {#if !selectedProfile}
            <div class="text-muted-foreground px-3 py-6 sm:px-4 text-center text-sm">
              未启用配置方案
            </div>
          {:else}
            <div class="divide-y">
              {#each profileMappings as [modelID, target] (modelID)}
                {@const targetModel = target
                  ? $models.find((m) => m.id === target) ??
                    $models.find((m) => m.aliases?.includes(target))
                  : undefined}
                <div
                  class="hover:bg-muted/50 flex items-center gap-3 px-3 py-2.5 sm:px-4 has-[>button]:py-1.5"
                >
                  {#if targetModel && !targetModel.peerID}
                    <span class={`size-2.5 shrink-0 rounded-full ${statusDotColor(targetModel)}`} role="img" aria-label={`模型状态：${stateLabels[targetModel.state] ?? targetModel.state}`}></span>
                  {/if}
                  <span class="max-w-[45%] truncate text-sm font-medium">{modelID}</span>
                  <span class="text-muted-foreground text-xs" aria-hidden="true">→</span>
                  {#if target}
                    {#if targetModel}
                      <a
                        href="/models/{encodeURIComponent(targetModel.id)}"
                        use:link
                        class="min-w-0 flex-1 truncate text-sm hover:text-foreground hover:underline"
                      >{target}</a>
                      {#if !targetModel.peerID}
                        <ModelLoadButton model={targetModel} />
                      {/if}
                    {:else}
                      <span class="min-w-0 truncate text-sm">{target}</span>
                    {/if}
                  {:else}
                    <Tag class="px-1.5 text-[0.625rem] uppercase">已禁用</Tag>
                  {/if}
                </div>
              {/each}
            </div>
          {/if}
        </Card.Content>
        {/if}
      </Card.Root>
    {/if}

    {#if $selectorModels.length > 0}
      <Card.Root class="shrink-0 gap-0 overflow-hidden py-0">
        <Card.Header class="shrink-0 border-b px-3 py-2.5 sm:px-4">
          <button
            type="button"
            class="flex w-full cursor-pointer items-center gap-2"
            onclick={() => toggleSection("selectors")}
            aria-expanded={!isSectionCollapsed("selectors")}
          >
            <Card.Title class="text-sm">选择器</Card.Title>
            <span class="text-muted-foreground ml-auto text-xs">
              {$selectorModels.length} 个选择器
            </span>
            <ChevronDown
              class={`text-muted-foreground size-4 shrink-0 transition-transform ${isSectionCollapsed("selectors") ? "-rotate-90" : ""}`}
              aria-hidden="true"
            />
          </button>
        </Card.Header>
        {#if !isSectionCollapsed("selectors")}
        <Card.Content class="p-0">
          <div class="divide-y">
            {#each $selectorModels as selector (selector.id)}
              <div class="hover:bg-muted/50 flex items-center gap-3 px-3 py-2.5 sm:px-4">
                <div class="min-w-0 flex-1">
                  <div class="truncate text-sm font-medium">
                    {selector.name ? `${selector.id} - ${selector.name}` : selector.id}
                  </div>
                  {#if selector.description}
                    <div class="text-muted-foreground truncate text-xs">
                      {selector.description}
                    </div>
                  {/if}
                  <div class="text-muted-foreground flex flex-wrap items-center gap-x-1 text-xs">
                    <span>目标模型：</span>
                    {#each selector.targets ?? [] as target, i (target)}
                      {#if i > 0}<span>,</span>{/if}
                      <a
                        href="/models/{encodeURIComponent(target)}"
                        use:link
                        class="hover:text-foreground hover:underline"
                      >{target}</a>
                    {/each}
                  </div>
                </div>
                {#if selector.strategy === "spillover" && selector.spillover}
                  <Tag>溢出 {selector.spillover}</Tag>
                {/if}
                {#if selector.strategy === "fit" && selector.noEvict}
                  <Tag>不驱逐</Tag>
                {/if}
                <Tag class="px-1.5 text-[0.625rem] uppercase">{selector.strategy}</Tag>
              </div>
            {/each}
          </div>
        </Card.Content>
        {/if}
      </Card.Root>
    {/if}

    {#if $groupByClass}
      {#if localClassGroups.length === 0}
        {@render modelSection("local", "本地模型", localModels)}
      {:else}
        {#each localClassGroups as group (group.class)}
          {@render modelSection(
            group.class,
            modelClassLabels[group.class],
            group.models
          )}
        {/each}
      {/if}
    {:else}
      {@render modelSection("local", "本地模型", sortedLocalModels)}
    {/if}
    {@render modelSection("peers", "远端节点模型", peerModels)}
  </div>
</div>
