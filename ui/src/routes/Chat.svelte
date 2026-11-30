<script lang="ts">
  import { link } from "svelte-spa-router";
  import { ExternalLink, Loader2, RefreshCw } from "@lucide/svelte";
  import { models } from "../stores/api";
  import { classifyModel } from "../lib/modelClasses";

  let { reloadToken = 0 }: { reloadToken?: number } = $props();
  let localReloadToken = $state(0);
  let loading = $state(true);
  let iframeLoaded = $state(false);
  let loadedReadyKey = $state<string | null>(null);

  const chatUrl =
    typeof window !== "undefined"
      ? `${window.location.protocol}//${window.location.hostname}:8443/`
      : "https://gateway.example-tailnet.ts.net:8443/";

  let readyChatModels = $derived(
    $models
      .filter((m) => !m.peerID && !m.unlisted && m.state === "ready" && classifyModel(m) === "chat")
      .sort((a, b) => a.id.localeCompare(b.id, undefined, { numeric: true })),
  );

  let currentReadyKey = $derived(readyChatModels.map((m) => m.id).join(","));
  let modelsChanged = $derived(
    iframeLoaded && loadedReadyKey !== null && currentReadyKey !== loadedReadyKey,
  );
  let combinedReloadKey = $derived(`${reloadToken}-${localReloadToken}`);

  $effect(() => {
    combinedReloadKey;
    loading = true;
    iframeLoaded = false;
  });

  function handleLoad() {
    loading = false;
    iframeLoaded = true;
    loadedReadyKey = currentReadyKey;
  }

  function refreshChatFrame() {
    localReloadToken += 1;
  }
</script>

<div class="relative flex h-full w-full flex-col bg-background pb-[env(safe-area-inset-bottom,0px)]">
  <div class="border-border bg-muted/30 flex min-h-9 shrink-0 flex-wrap items-center justify-between gap-2 border-b px-3 py-1 text-xs">
    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
      <span
        class={`size-2 shrink-0 rounded-full ${readyChatModels.length > 0 ? "bg-success" : "bg-muted-foreground/40"}`}
      ></span>
      <span class="text-muted-foreground shrink-0">
        在线对话模型 ({readyChatModels.length}):
      </span>
      {#if readyChatModels.length > 0}
        <div class="flex flex-wrap items-center gap-1">
          {#each readyChatModels as model (model.id)}
            <span
              class="border-border bg-background text-foreground rounded border px-1.5 py-0.5 font-mono text-[11px] leading-tight"
              title={model.name || model.id}
            >
              {model.id}
            </span>
          {/each}
        </div>
      {:else}
        <span class="text-muted-foreground">
          暂无已启动的对话模型，请先前往
          <a href="/models" use:link class="text-primary underline underline-offset-2">模型管理</a>
          启动
        </span>
      {/if}
    </div>

    <div class="flex shrink-0 items-center gap-1.5">
      {#if modelsChanged}
        <button
          type="button"
          onclick={refreshChatFrame}
          class="bg-primary text-primary-foreground hover:bg-primary/90 inline-flex cursor-pointer items-center gap-1 rounded px-2 py-0.5 text-[11px] font-medium transition-colors"
        >
          <RefreshCw class="size-3" />
          可选模型已变更 · 刷新列表
        </button>
      {:else}
        <button
          type="button"
          onclick={refreshChatFrame}
          title="刷新对话窗口与模型列表"
          class="border-border bg-background text-muted-foreground hover:text-foreground hover:bg-muted inline-flex cursor-pointer items-center gap-1 rounded border px-2 py-0.5 text-[11px] transition-colors"
        >
          <RefreshCw class="size-3" />
          刷新
        </button>
      {/if}
      <a
        href={chatUrl}
        target="_blank"
        rel="noopener noreferrer"
        title="在新标签页打开 Open WebUI"
        class="border-border bg-background text-muted-foreground hover:text-foreground hover:bg-muted inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] transition-colors"
      >
        <ExternalLink class="size-3" />
        新窗口
      </a>
    </div>
  </div>

  <div class="relative flex min-h-0 flex-1 flex-col">
    {#if loading}
      <div
        class="bg-background/90 pointer-events-none absolute inset-0 z-10 flex flex-col items-center justify-center gap-3 px-6 text-center"
      >
        <Loader2 class="text-primary size-7 animate-spin" />
        <div class="space-y-1">
          <p class="text-sm font-medium">正在连接 Meridian AI 对话（Open WebUI）…</p>
          <p class="text-muted-foreground text-xs">
            仅展示平台已启动的对话模型；启停其他模型后可一键刷新下拉列表
          </p>
        </div>
      </div>
    {/if}

    {#key combinedReloadKey}
      <iframe
        src={chatUrl}
        title="Meridian AI 对话"
        class="h-full w-full flex-1 border-0"
        allow="clipboard-read; clipboard-write; microphone"
        onload={handleLoad}
      ></iframe>
    {/key}
  </div>
</div>
