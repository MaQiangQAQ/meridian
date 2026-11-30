<script lang="ts">
  import { link } from "svelte-spa-router";
  import { FerrisWheel, MessageSquare, HardDrive, ExternalLink, Terminal, Boxes, Code2, Activity, Cat, ScrollText, Gauge, Cpu, Sun, Moon, Monitor, ChevronRight, Settings, CircleQuestionMark } from "@lucide/svelte";
  import * as Sidebar from "$lib/components/ui/sidebar/index.js";
  import * as Collapsible from "$lib/components/ui/collapsible/index.js";
  import { Button } from "$lib/components/ui/button/index.js";
  import { toggleTheme, themeMode, DEFAULT_APP_TITLE } from "../stores/theme";
  import { currentRoute } from "../stores/route";
  import { playgroundActivity, docsAgentStreaming } from "../stores/playgroundActivity";
  import { performanceEnabled, models, tailcatStatus, helpAgentEnabled } from "../stores/api";
  import { showUnlistedModels } from "../stores/modelDisplay";
  import { modelsMenuOpen, modelsGroupsCollapsed } from "../stores/sidebar";
  import { groupModelsByClass, modelClassLabels, sectionStatusDotColor } from "../lib/modelClasses";
  import { splitModelNodeTag } from "../lib/nodeBadge";
  import type { Model } from "../lib/types";
  import ConnectionStatus from "./ConnectionStatus.svelte";
  import MiddleTruncate from "./MiddleTruncate.svelte";

  function isActive(path: string, current: string): boolean {
    return path === "/" ? current === "/" : current.startsWith(path);
  }

  // On small viewports the sidebar is an overlay drawer; collapse it when
  // navigation changes the page so the page is not hidden behind it.
  const sidebarCtx = Sidebar.useSidebar();
  let previousRoute = "";
  $effect(() => {
    const route = $currentRoute;
    if (route !== previousRoute) {
      previousRoute = route;
      if (sidebarCtx.isMobile) sidebarCtx.setOpenMobile(false);
    }
  });

  let visibleLocalModels = $derived(
    $models.filter((model) => !model.peerID && ($showUnlistedModels || !model.unlisted)),
  );
  let visiblePeerModels = $derived(
    $models.filter((model) => model.peerID && ($showUnlistedModels || !model.unlisted)),
  );
  // Category groups for the Models sub-menu, non-empty ones only, in
  // MODEL_CLASS_ORDER - the same grouping the Models dashboard uses.
  let localClassGroups = $derived(
    groupModelsByClass(visibleLocalModels).filter((group) => group.models.length > 0),
  );

  function isGroupCollapsed(classId: string): boolean {
    return $modelsGroupsCollapsed[classId] === true;
  }

  function toggleGroup(classId: string): void {
    modelsGroupsCollapsed.update((groups) => {
      const next = { ...groups };
      if (next[classId]) {
        delete next[classId];
      } else {
        next[classId] = true;
      }
      return next;
    });
  }

  type DotColor = "grey" | "yellow" | "green";
  function statusDotColor(model: Model): DotColor {
    if (model.state === "ready") return "green";
    if (model.state === "starting" || model.state === "stopping") return "yellow";
    return "grey";
  }

  const dotClass: Record<DotColor, string> = {
    grey: "bg-muted-foreground/40",
    yellow: "bg-warning",
    green: "bg-success",
  };

  const themeModeLabels: Record<string, string> = {
    light: "浅色",
    dark: "深色",
    system: "跟随系统",
  };
</script>

{#snippet modelMenuItem(model: Model)}
  {@const parsedName = splitModelNodeTag(model.name || "")}
  <Sidebar.MenuSubItem>
    <Sidebar.MenuSubButton
      isActive={$currentRoute === `/models/${encodeURIComponent(model.id)}`}
    >
      {#snippet child({ props })}
        <a href="/models/{encodeURIComponent(model.id)}" use:link {...props}>
          <span class={`size-2 shrink-0 rounded-full ${dotClass[statusDotColor(model)]}`}></span>
          <MiddleTruncate text={model.id} class="flex-1" />
          {#if parsedName.nodeTag}
            <span
              class={`ml-1 shrink-0 rounded border px-1 font-mono text-[0.575rem] leading-3.5 ${parsedName.badgeClass}`}
              title={`运行节点：${parsedName.nodeTag}`}
            >
              {parsedName.nodeTag}
            </span>
          {/if}
        </a>
      {/snippet}
    </Sidebar.MenuSubButton>
  </Sidebar.MenuSubItem>
{/snippet}

{#snippet categoryGroupItem(classId: string, label: string, groupModels: Model[])}
  {@const open = !isGroupCollapsed(classId)}
  <li>
    <Collapsible.Root open={open} class="gap-0">
      <button
        type="button"
        class="flex h-7 w-full cursor-pointer min-w-0 items-center gap-2 rounded-md px-2 text-xs font-medium text-sidebar-foreground/70 hover:bg-sidebar-accent hover:text-sidebar-accent-foreground"
        onclick={() => toggleGroup(classId)}
        aria-expanded={open}
      >
        <span class="flex size-4 shrink-0 items-center justify-center">
          <span
            class={`size-2 rounded-full ${sectionStatusDotColor(groupModels)}`}
            role="img"
            aria-label={`共 ${groupModels.length} 个模型，${groupModels.filter((m) => m.state === "ready").length} 个已就绪`}
          ></span>
        </span>
        <span class="flex-1 truncate text-left">{label}</span>
        <span class="text-sidebar-foreground/50 tabular-nums">{groupModels.length}</span>
        <ChevronRight class={`size-3.5 shrink-0 transition-transform ${open ? "rotate-90" : ""}`} aria-hidden="true" />
      </button>
      <Collapsible.Content>
        <Sidebar.MenuSub class="my-0.5">
          {#each groupModels as model (model.id)}
            {@render modelMenuItem(model)}
          {/each}
        </Sidebar.MenuSub>
      </Collapsible.Content>
    </Collapsible.Root>
  </li>
{/snippet}

<!-- Sits below the inference-paused banner; see --banner-h in App.svelte. -->
<Sidebar.Root collapsible="icon" class="top-[var(--banner-h,0px)] h-[calc(100dvh-var(--banner-h,0px))]">
  <Sidebar.Header>
    <div class="flex items-center gap-2 px-2 py-1.5">
      <div class="flex shrink-0 items-center justify-center">
        <ConnectionStatus />
      </div>
      <h1
        class="truncate pb-0 text-base font-semibold select-none px-1 group-data-[collapsible=icon]:hidden"
      >
        {DEFAULT_APP_TITLE}
      </h1>
    </div>
  </Sidebar.Header>

  <Sidebar.Content>
    <Sidebar.Group>
      <Sidebar.GroupContent>
        <Sidebar.Menu class="gap-1">
          <Sidebar.MenuItem>
            <Sidebar.MenuButton isActive={$currentRoute === "/" || isActive("/activity", $currentRoute)} tooltipContent="调用记录">
              {#snippet child({ props })}
                <a href="/" use:link {...props}>
                  <Activity />
                  <span>调用记录</span>
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>

          {#if $tailcatStatus.enabled}
            <Sidebar.MenuItem>
              <Sidebar.MenuButton isActive={isActive("/tailcat", $currentRoute)} tooltipContent="Tailcat">
                {#snippet child({ props })}
                  <a href="/tailcat" use:link {...props}>
                    <Cat />
                    <span>Tailcat</span>
                  </a>
                {/snippet}
              </Sidebar.MenuButton>
            </Sidebar.MenuItem>
          {/if}

          <Sidebar.MenuItem>
            <Sidebar.MenuButton isActive={isActive("/chat", $currentRoute)} tooltipContent="AI 对话（Open WebUI · 跨设备同步）">
              {#snippet child({ props })}
                <a href="/chat" use:link {...props}>
                  <MessageSquare />
                  <span>AI 对话</span>
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>

          <Sidebar.MenuItem>
            <Sidebar.MenuButton tooltipContent="NAS 存储（独立窗口）">
              {#snippet child({ props })}
                <a href="/desktop/?os=ugospro" target="_blank" rel="noopener noreferrer" {...props}>
                  <HardDrive />
                  <span>NAS 存储</span>
                  <ExternalLink class="ml-auto size-3.5 opacity-60 group-data-[collapsible=icon]:hidden" aria-hidden="true" />
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>

          <Sidebar.MenuItem>
            <Sidebar.MenuButton isActive={isActive("/terminal", $currentRoute)} tooltipContent="集群终端（需 Tailscale + 密码）">
              {#snippet child({ props })}
                <a href="/terminal" use:link {...props}>
                  <Terminal />
                  <span>集群终端</span>
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>

          <Sidebar.MenuItem>
            <Sidebar.MenuButton isActive={isActive("/playground", $currentRoute)} tooltipContent="演练场">
              {#snippet child({ props })}
                <a href="/playground" use:link {...props}>
                  <FerrisWheel />
                  <span class={$playgroundActivity ? "activity-link" : ""}>演练场</span>
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>

          <Sidebar.MenuItem>
            <Collapsible.Root
              open={$modelsMenuOpen}
              onOpenChange={(v) => modelsMenuOpen.set(v)}
              class="gap-0"
            >
              <Sidebar.MenuButton
                isActive={$currentRoute.startsWith("/models")}
                tooltipContent="模型"
              >
                {#snippet child({ props })}
                  <a href="/models" use:link {...props}>
                    <Boxes />
                    <span>模型</span>
                    <span
                      class="ml-auto transition-transform duration-200 {$modelsMenuOpen ? 'rotate-90' : ''}"
                      role="button"
                      tabindex="0"
                      aria-label="展开或收起模型列表"
                      onclick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        modelsMenuOpen.update((v) => !v);
                      }}
                      onkeydown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault();
                          e.stopPropagation();
                          modelsMenuOpen.update((v) => !v);
                        }
                      }}
                    >
                      <ChevronRight />
                    </span>
                  </a>
                {/snippet}
              </Sidebar.MenuButton>
              <Collapsible.Content>
                <ul class="m-0 flex min-w-0 flex-col gap-0.5 p-0">
                  {#each localClassGroups as group (group.class)}
                    {@render categoryGroupItem(group.class, modelClassLabels[group.class], group.models)}
                  {/each}
                  {#if visiblePeerModels.length > 0}
                    <li>
                      <div class="flex h-7 min-w-0 items-center gap-2 rounded-md px-2 pt-1 text-xs font-medium text-sidebar-foreground/70">
                        <span class="size-4 shrink-0"></span>
                        <span class="flex-1 truncate">远端节点</span>
                        <span class="text-sidebar-foreground/50 tabular-nums">{visiblePeerModels.length}</span>
                      </div>
                      <Sidebar.MenuSub class="my-0.5">
                        {#each visiblePeerModels as model (model.id)}
                          {@render modelMenuItem(model)}
                        {/each}
                      </Sidebar.MenuSub>
                    </li>
                  {/if}
                </ul>
              </Collapsible.Content>
            </Collapsible.Root>
          </Sidebar.MenuItem>

          <Sidebar.MenuItem>
            <Sidebar.MenuButton isActive={isActive("/api-access", $currentRoute)} tooltipContent="API 接入">
              {#snippet child({ props })}
                <a href="/api-access" use:link {...props}>
                  <Code2 />
                  <span>API 接入</span>
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>

          <Sidebar.MenuItem>
            <Sidebar.MenuButton isActive={isActive("/logs", $currentRoute)} tooltipContent="日志">
              {#snippet child({ props })}
                <a href="/logs" use:link {...props}>
                  <ScrollText />
                  <span>日志</span>
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>

          {#if $performanceEnabled}
            <Sidebar.MenuItem>
              <Sidebar.MenuButton isActive={isActive("/performance", $currentRoute)} tooltipContent="性能分析">
                {#snippet child({ props })}
                  <a href="/performance" use:link {...props}>
                    <Gauge />
                    <span>性能分析</span>
                  </a>
                {/snippet}
              </Sidebar.MenuButton>
            </Sidebar.MenuItem>
          {/if}

          <Sidebar.MenuItem>
            <Sidebar.MenuButton isActive={isActive("/hardware", $currentRoute)} tooltipContent="硬件信息">
              {#snippet child({ props })}
                <a href="/hardware" use:link {...props}>
                  <Cpu />
                  <span>硬件信息</span>
                </a>
              {/snippet}
            </Sidebar.MenuButton>
          </Sidebar.MenuItem>
        </Sidebar.Menu>
      </Sidebar.GroupContent>
    </Sidebar.Group>
  </Sidebar.Content>

  <Sidebar.Footer class="pb-[max(0.5rem,env(safe-area-inset-bottom,0px))]">
    {#if $helpAgentEnabled}
      <Sidebar.Menu>
        <Sidebar.MenuItem>
          <Sidebar.MenuButton isActive={isActive("/help", $currentRoute)} tooltipContent="帮助">
            {#snippet child({ props })}
              <a href="/help" use:link {...props}>
                <CircleQuestionMark />
                <span class={$docsAgentStreaming ? "activity-link" : ""}>帮助</span>
              </a>
            {/snippet}
          </Sidebar.MenuButton>
        </Sidebar.MenuItem>
      </Sidebar.Menu>
    {/if}

    <div
      class="flex items-center justify-between gap-2 group-data-[collapsible=icon]:flex-col-reverse"
    >
      <Sidebar.MenuButton
        isActive={isActive("/settings", $currentRoute)}
        tooltipContent="设置"
      >
        {#snippet child({ props })}
          <a href="/settings" use:link {...props}>
            <Settings />
            <span>设置</span>
          </a>
        {/snippet}
      </Sidebar.MenuButton>
      <Button
        variant="ghost"
        size="icon"
        onclick={toggleTheme}
        title="切换主题（当前：{themeModeLabels[$themeMode] ?? $themeMode}）"
      >
        {#if $themeMode === "system"}
          <Monitor />
        {:else if $themeMode === "light"}
          <Sun />
        {:else}
          <Moon />
        {/if}
        <span class="sr-only">切换主题</span>
      </Button>
    </div>
  </Sidebar.Footer>
  <Sidebar.Rail />
</Sidebar.Root>
