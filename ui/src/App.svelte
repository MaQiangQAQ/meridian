<script lang="ts">
  import { onMount } from "svelte";
  import type { Component, ComponentType, SvelteComponent } from "svelte";
  import Router, { replace } from "svelte-spa-router";
  import { wrap } from "svelte-spa-router/wrap";
  import AppSidebar from "./components/AppSidebar.svelte";
  import RouteLoadingImpl from "./components/RouteLoading.svelte";
  import AlwaysMountedStub from "./routes/AlwaysMountedStub.svelte";
  import * as Sidebar from "$lib/components/ui/sidebar/index.js";
  import * as Tooltip from "$lib/components/ui/tooltip/index.js";
  import { Separator } from "$lib/components/ui/separator/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as DropdownMenu from "$lib/components/ui/dropdown-menu/index.js";
  import { Check, ChevronDown, ExternalLink, Loader2, Pause, Play, RefreshCw } from "@lucide/svelte";
  import {
    activeProfile,
    checkPerformanceEnabled,
    enableAPIEvents,
    helpAgentEnabled,
    inferencePaused,
    profiles,
    resumeInference,
    setActiveProfile,
  } from "./stores/api";
  import { initScreenWidth, initSystemThemeListener, isDarkMode, themeName, DEFAULT_APP_TITLE, connectionState } from "./stores/theme";
  import { currentRoute } from "./stores/route";
  import { selectedPlaygroundTab, playgroundTabs } from "./stores/playground";
  import { sidebarOpen, sidebarWidth } from "./stores/sidebar";

  // svelte-spa-router's types predate Svelte 5 (loadingComponent wants the
  // old class-component ComponentType); the cast is safe since Router.svelte
  // just instantiates whatever component object it's given.
  const RouteLoading = RouteLoadingImpl as unknown as ComponentType<SvelteComponent>;

  // Routes are lazy-loaded so their (and their dependencies') code isn't part
  // of the initial bundle; each becomes its own chunk fetched on first visit.
  // loadingComponent covers the (usually brief) fetch with a themed
  // placeholder instead of a blank/white flash.
  const routes = {
    "/": wrap({ asyncComponent: () => import("./routes/Activity.svelte"), loadingComponent: RouteLoading }),
    "/chat": AlwaysMountedStub,
    "/terminal": AlwaysMountedStub,
    "/playground": AlwaysMountedStub,
    "/help": AlwaysMountedStub,
    "/models": wrap({ asyncComponent: () => import("./routes/ModelsDash.svelte"), loadingComponent: RouteLoading }),
    "/models/:id": wrap({ asyncComponent: () => import("./routes/ModelDetail.svelte"), loadingComponent: RouteLoading }),
    "/api-access": wrap({ asyncComponent: () => import("./routes/ApiAccess.svelte"), loadingComponent: RouteLoading }),
    "/logs": wrap({ asyncComponent: () => import("./routes/LogViewer.svelte"), loadingComponent: RouteLoading }),
    "/activity": wrap({ asyncComponent: () => import("./routes/Activity.svelte"), loadingComponent: RouteLoading }),
    "/settings": wrap({ asyncComponent: () => import("./routes/Settings.svelte"), loadingComponent: RouteLoading }),
    "/performance": wrap({ asyncComponent: () => import("./routes/Performance.svelte"), loadingComponent: RouteLoading }),
    "/hardware": wrap({ asyncComponent: () => import("./routes/Hardware.svelte"), loadingComponent: RouteLoading }),
    "/tailcat": wrap({ asyncComponent: () => import("./routes/Tailcat.svelte"), loadingComponent: RouteLoading }),
    "*": wrap({ asyncComponent: () => import("./routes/Activity.svelte"), loadingComponent: RouteLoading }),
  };

  const routeTitles: Record<string, string> = {
    "/": "调用记录",
    "/chat": "AI 对话",
    "/terminal": "集群终端",
    "/playground": "演练场",
    "/help": "帮助",
    "/models": "模型",
    "/api-access": "API 接入",
    "/activity": "调用记录",
    "/logs": "日志",
    "/settings": "设置",
    "/performance": "性能分析",
    "/hardware": "硬件信息",
    "/tailcat": "Tailcat",
  };

  // The phone header is tight (sidebar button, title, profile picker), so the
  // Playground's tab picker there shows the tab name alone rather than the
  // full "Playground / Chat", which would truncate to nothing useful.
  let playgroundTabLabel = $derived(
    playgroundTabs.find((t) => t.id === $selectedPlaygroundTab)?.label ?? "演练场"
  );

  let sectionTitle = $derived.by(() => {
    if ($currentRoute === "/playground") {
      const tab = playgroundTabs.find((t) => t.id === $selectedPlaygroundTab);
      return `演练场 / ${tab?.label ?? ""}`;
    }
    if ($currentRoute.startsWith("/models/")) {
      const id = $currentRoute.slice("/models/".length);
      return id ? `模型 / ${decodeURIComponent(id)}` : "模型";
    }
    if ($currentRoute === "/models") {
      return "模型";
    }
    return routeTitles[$currentRoute] ?? "调用记录";
  });

  // While inference is paused a banner is fixed across the top of the window.
  // --banner-h pushes the layout, including the fixed sidebar, down by its
  // height; it is 0px otherwise.
  let bannerHeight = $derived($inferencePaused ? "2.25rem" : "0px");
  let resuming = $state(false);

  async function handleResume(): Promise<void> {
    resuming = true;
    try {
      await resumeInference();
    } catch (error) {
      console.error(error);
    } finally {
      resuming = false;
    }
  }

  const noProfileValue = "__none__";
  let switchingProfile = $state(false);

  async function handleProfileChange(value: string): Promise<void> {
    switchingProfile = true;
    try {
      await setActiveProfile(value === noProfileValue ? null : value);
    } catch (error) {
      console.error(error);
    } finally {
      switchingProfile = false;
    }
  }

  function handleRouteLoaded(event: { detail: { route: string | RegExp; location?: string } }) {
    const route = event.detail.route;
    // Prefer the actual URL path so parameterised routes (e.g. /models/:id)
    // are reflected accurately in currentRoute for sidebar highlighting.
    const loc = event.detail.location;
    currentRoute.set(loc ?? (typeof route === "string" ? route : "/"));
  }

  $effect(() => {
    document.documentElement.classList.toggle("dark", $isDarkMode);
  });

  $effect(() => {
    const el = document.documentElement;
    if ($themeName === "default") el.removeAttribute("data-theme");
    else el.setAttribute("data-theme", $themeName);
  });

  $effect(() => {
    const icon = $connectionState === "connecting" ? "\u{1F7E1}" : $connectionState === "connected" ? "\u{1F7E2}" : "\u{1F534}";
    document.title = `${icon} ${DEFAULT_APP_TITLE}`;
  });

  // Playground and Help are always mounted (rather than routed) so they keep
  // their state when the user navigates away -- a chat that is still streaming
  // survives a look at the logs. Both are still lazy-loaded on app start so
  // their dependencies (chat markdown/KaTeX/highlight.js rendering) don't
  // block the initial page load.
  let PlaygroundComponent = $state<Component | null>(null);
  let HelpComponent = $state<Component | null>(null);
  let ChatComponent = $state<Component<{ reloadToken?: number }> | null>(null);
  let chatVisited = $state(false);
  let chatReloadToken = $state(0);
  const chatExternalUrl =
    typeof window !== "undefined"
      ? `${window.location.protocol}//${window.location.hostname}:8443/`
      : "https://gateway.example-tailnet.ts.net:8443/";
  let TerminalComponent = $state<Component<{ visible?: boolean }> | null>(null);
  let terminalVisited = $state(false);

  // Lazy-mount AI Chat (Open WebUI) on first visit, then keep it mounted so
  // switching tabs never drops an active streaming conversation.
  $effect(() => {
    if ($currentRoute === "/chat" && !chatVisited) {
      chatVisited = true;
      import("./routes/Chat.svelte").then((m) => {
        ChatComponent = m.default;
      });
    }
  });

  // Lazy-mount Terminal on first visit, then keep it mounted so navigating
  // to Logs/Hardware never tears down active SSH/WebSocket sessions.
  $effect(() => {
    if ($currentRoute === "/terminal" && !terminalVisited) {
      terminalVisited = true;
      import("./routes/Terminal.svelte").then((m) => {
        TerminalComponent = m.default;
      });
    }
  });

  // helpagent.disable in the config hides Help; a bookmarked /help goes home.
  $effect(() => {
    if (!$helpAgentEnabled && $currentRoute === "/help") replace("/");
  });

  onMount(() => {
    const cleanupScreenWidth = initScreenWidth();
    const cleanupSystemTheme = initSystemThemeListener();
    enableAPIEvents(true);
    checkPerformanceEnabled();
    import("./routes/Playground.svelte").then((m) => {
      PlaygroundComponent = m.default;
    });
    import("./routes/Help.svelte").then((m) => {
      HelpComponent = m.default;
    });

    return () => {
      cleanupScreenWidth();
      cleanupSystemTheme();
      enableAPIEvents(false);
    };
  });
</script>

<Tooltip.Provider>
  {#if $inferencePaused}
    <div
      role="status"
      class="bg-warning text-black fixed inset-x-0 top-0 z-30 flex h-9 items-center justify-center gap-2 px-4 text-sm font-medium"
    >
      <Pause class="size-4 shrink-0" />
      <span class="truncate">
        推理已暂停。<span class="hidden sm:inline">恢复前将拒绝所有推理请求。</span>
      </span>
      <button
        type="button"
        class="ml-1 flex h-6 shrink-0 items-center gap-1 rounded-md border border-black/30 bg-white/80 px-2 text-xs font-medium text-black hover:bg-white disabled:opacity-60"
        onclick={handleResume}
        disabled={resuming}
      >
        {#if resuming}
          <Loader2 class="size-3 animate-spin" />
        {:else}
          <Play class="size-3" />
        {/if}
        恢复
      </button>
    </div>
  {/if}
  <Sidebar.Provider
    class="pt-(--banner-h)"
    style="--banner-h: {bannerHeight};"
    open={$sidebarOpen}
    onOpenChange={(v) => sidebarOpen.set(v)}
    width={$sidebarWidth}
    onWidthChange={(w) => sidebarWidth.set(w)}
  >
    <AppSidebar />
    <Sidebar.Inset class="h-[calc(100dvh-var(--banner-h))] min-w-0 overflow-hidden">
      <header
        class="bg-background sticky top-0 z-10 flex min-h-13 shrink-0 items-center gap-1.5 border-b px-2.5 pt-[env(safe-area-inset-top,0px)] sm:min-h-14 sm:gap-2 sm:px-4"
      >
        <Sidebar.Trigger class="-ml-0.5 shrink-0 sm:-ml-1" />
        <Separator orientation="vertical" class="mr-1 !h-4 sm:mr-2" />
        {#if $currentRoute === "/playground"}
          <!-- Phones hide the Playground's tab strip so the full height goes to
               the tab itself, so the header title doubles as the tab picker
               there. Wider screens keep the strip and a plain title. -->
          <DropdownMenu.Root>
            <DropdownMenu.Trigger
              class="hover:bg-muted -mx-1 flex min-w-0 items-center gap-1 rounded-md px-1.5 py-1.5 sm:hidden"
              aria-label="切换演练场标签页"
            >
              <span class="truncate text-sm font-semibold">{playgroundTabLabel}</span>
              <ChevronDown class="text-muted-foreground size-4 shrink-0" />
            </DropdownMenu.Trigger>
            <DropdownMenu.Content align="start" class="min-w-44">
              {#each playgroundTabs as tab (tab.id)}
                <DropdownMenu.Item class="gap-2 py-2.5 text-base" onSelect={() => selectedPlaygroundTab.set(tab.id)}>
                  <Check
                    class="size-4 {$selectedPlaygroundTab === tab.id ? '' : 'invisible'}"
                  />
                  {tab.label}
                </DropdownMenu.Item>
              {/each}
            </DropdownMenu.Content>
          </DropdownMenu.Root>
          <h2 class="hidden truncate pb-0 text-sm font-semibold sm:block">{sectionTitle}</h2>
        {:else}
          <h2 class="min-w-0 truncate pb-0 text-sm font-semibold">{sectionTitle}</h2>
        {/if}

        <div class="ml-auto flex shrink-0 items-center gap-1.5 sm:gap-2">
          {#if $currentRoute === "/chat"}
            <button
              type="button"
              onclick={() => (chatReloadToken += 1)}
              title="重新加载 AI 对话"
              aria-label="重新加载 AI 对话"
              class="text-muted-foreground hover:bg-muted hover:text-foreground inline-flex h-8 items-center gap-1 rounded-md border px-2 text-xs"
            >
              <RefreshCw class="size-3.5" aria-hidden="true" />
              <span class="hidden sm:inline">刷新</span>
            </button>
            <a
              href={chatExternalUrl}
              target="_blank"
              rel="noopener noreferrer"
              title="在新标签页中打开 AI 对话"
              aria-label="在新标签页中打开 AI 对话"
              class="text-muted-foreground hover:bg-muted hover:text-foreground inline-flex h-8 items-center gap-1 rounded-md border px-2 text-xs"
            >
              <ExternalLink class="size-3.5" aria-hidden="true" />
              <span class="hidden sm:inline">独立窗口</span>
            </a>
          {/if}
          {#if $profiles.length > 0}
            <span class="text-muted-foreground hidden text-xs md:inline">配置方案</span>
            <Select.Root
              type="single"
              value={$activeProfile ?? noProfileValue}
              onValueChange={(value) => value && void handleProfileChange(value)}
            >
              <Select.Trigger
                class="w-28 sm:w-40"
                aria-label="当前配置方案"
                disabled={switchingProfile}
              >
                {$activeProfile ?? "无"}
              </Select.Trigger>
              <Select.Content>
                <Select.Item value={noProfileValue}>无</Select.Item>
                {#each $profiles as profile (profile.id)}
                  <Select.Item value={profile.id}>{profile.id}</Select.Item>
                {/each}
              </Select.Content>
            </Select.Root>
          {/if}
        </div>
      </header>

      <main
        class="min-h-0 flex-1 {$currentRoute === '/chat' || $currentRoute === '/terminal'
          ? 'overflow-hidden p-0'
          : 'overflow-auto p-2 pb-[max(0.75rem,env(safe-area-inset-bottom,0px))] sm:p-4'}"
      >
        {#if chatVisited}
          <div class="h-full" class:hidden={$currentRoute !== "/chat"}>
            {#if ChatComponent}
              <ChatComponent reloadToken={chatReloadToken} />
            {:else}
              <RouteLoading />
            {/if}
          </div>
        {/if}
        {#if terminalVisited}
          <div class="h-full" class:hidden={$currentRoute !== "/terminal"}>
            {#if TerminalComponent}
              <TerminalComponent visible={$currentRoute === "/terminal"} />
            {:else}
              <RouteLoading />
            {/if}
          </div>
        {/if}
        <div class="h-full" class:hidden={$currentRoute !== "/playground"}>
          {#if PlaygroundComponent}
            <PlaygroundComponent />
          {:else}
            <RouteLoading />
          {/if}
        </div>
        {#if $helpAgentEnabled}
          <div class="h-full" class:hidden={$currentRoute !== "/help"}>
            {#if HelpComponent}
              <HelpComponent />
            {:else}
              <RouteLoading />
            {/if}
          </div>
        {/if}
        <div class="h-full" class:hidden={$currentRoute === "/chat" || $currentRoute === "/terminal" || $currentRoute === "/playground" || $currentRoute === "/help"}>
          <Router {routes} on:routeLoaded={handleRouteLoaded} />
        </div>
      </main>
    </Sidebar.Inset>
  </Sidebar.Provider>
</Tooltip.Provider>
