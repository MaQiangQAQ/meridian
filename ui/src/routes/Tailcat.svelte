<script lang="ts">
  import { untrack } from "svelte";
  import { Check, Copy, Eye, EyeOff } from "@lucide/svelte";
  import type { ActivityLogEntry } from "../lib/types";
  import { activityRevision, getActivity, tailcatStatus } from "../stores/api";
  import { connectionState } from "../stores/theme";
  import { persistentStore } from "../stores/persistent";
  import { copyText } from "../lib/clipboard";
  import ActivityTable from "../components/ActivityTable.svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Tabs, TabsContent, TabsList, TabsTrigger } from "$lib/components/ui/tabs/index.js";
  import { peerConfigYaml } from "../lib/tailcatPeerConfig";

  const DOTS_MASK = "•".repeat(24);
  const REDACTED_TOKEN = "(已隐藏)";

  const storedPageSize = persistentStore<number>("tailcat-activity-page-size", 25);
  let rows = $state<ActivityLogEntry[]>([]);
  let page = $state(1);
  let limit = $state($storedPageSize);
  let sort = $state("id");
  let order = $state<"asc" | "desc">("desc");
  let total = $state(0);
  let totalPages = $state(0);
  let requestID = 0;
  let copied = $state(false);
  let copyTimer: ReturnType<typeof setTimeout> | null = null;
  let tokenRevealed = $state(false);
  let configRevealed = $state(false);
  let configCopied = $state(false);
  let configCopyTimer: ReturnType<typeof setTimeout> | null = null;

  async function copyPeerConfig() {
    if ($tailcatStatus.models.length === 0) return;
    const yaml = peerConfigYaml($tailcatStatus.address, $tailcatStatus.models);
    if (!(await copyText(yaml))) return;
    configCopied = true;
    if (configCopyTimer !== null) clearTimeout(configCopyTimer);
    configCopyTimer = setTimeout(() => { configCopied = false; }, 1800);
  }

  async function refreshActivity() {
    const id = ++requestID;
    try {
      const activity = await getActivity({ page, limit, sort, order, srcPrefix: "tc:" });
      if (id !== requestID) return;
      rows = activity.data;
      total = activity.total;
      totalPages = activity.total_pages;
    } catch (error) {
      console.error("Failed to refresh Tailcat activity:", error);
    }
  }

  function setPage(next: number) { page = next; }
  function setPageSize(next: number) {
    limit = next;
    page = 1;
    storedPageSize.set(next);
  }
  function setSort(nextSort: string, nextOrder: "asc" | "desc") {
    sort = nextSort;
    order = nextOrder;
    page = 1;
  }

  async function copyAddress() {
    if (!$tailcatStatus.address || !(await copyText($tailcatStatus.address))) return;
    copied = true;
    if (copyTimer !== null) clearTimeout(copyTimer);
    copyTimer = setTimeout(() => { copied = false; }, 1800);
  }

  $effect(() => {
    if ($connectionState !== "connected") return;
    page; limit; sort; order;
    untrack(() => void refreshActivity());
  });

  let seenRevision = $activityRevision;
  $effect(() => {
    const revision = $activityRevision;
    untrack(() => {
      if ($connectionState !== "connected" || revision === seenRevision) return;
      seenRevision = revision;
      if (page === 1) void refreshActivity();
    });
  });

  $effect(() => () => {
    if (copyTimer !== null) clearTimeout(copyTimer);
    if (configCopyTimer !== null) clearTimeout(configCopyTimer);
  });
</script>

<div class="space-y-4 p-2">
  <Card.Root>
    <Card.Content>
      {#if $tailcatStatus.enabled && $tailcatStatus.address}
        <Tabs value="token">
          <TabsList variant="line">
            <TabsTrigger value="token">Token</TabsTrigger>
            <TabsTrigger value="peer-config">节点配置</TabsTrigger>
          </TabsList>

          <TabsContent value="token" class="mt-4 space-y-2">
            <p class="text-muted-foreground text-sm">
              请妥善保管此区分大小写的 Token：任何持有它的人都可以尝试连接。
            </p>
            <div class="relative">
              <code class="bg-muted block overflow-x-auto rounded-md px-3 py-2 pr-18 text-xs">
                {tokenRevealed ? $tailcatStatus.address : DOTS_MASK}
              </code>
              <div class="absolute top-1 right-1 flex gap-1">
                <Button
                  variant="secondary"
                  size="icon-sm"
                  onclick={() => (tokenRevealed = !tokenRevealed)}
                  aria-label={tokenRevealed ? "隐藏 Tailcat 连接 Token" : "显示 Tailcat 连接 Token"}
                >
                  {#if tokenRevealed}<EyeOff class="size-4" />{:else}<Eye class="size-4" />{/if}
                </Button>
                <Button
                  variant="secondary"
                  size="icon-sm"
                  onclick={copyAddress}
                  aria-label="复制 Tailcat 连接 Token"
                >
                  {#if copied}<Check class="size-4 text-green-600" />{:else}<Copy class="size-4" />{/if}
                </Button>
              </div>
            </div>
          </TabsContent>

          <TabsContent value="peer-config" class="mt-4 space-y-2">
            {#if $tailcatStatus.models.length === 0}
              <p class="text-muted-foreground text-sm">
                当前 Tailcat 监听器尚未暴露任何模型，暂无可共享配置。
              </p>
            {:else}
              <p class="text-muted-foreground text-sm">
                复制以下可直接粘贴的 <code>peers</code> 配置项（包含已暴露的模型），好友将其添加到本地配置后即可通过此服务器路由请求。
              </p>
              <div class="relative">
                <code class="bg-muted block overflow-x-auto rounded-md px-3 py-2 pr-18 text-xs whitespace-pre"
                  >{peerConfigYaml(
                    configRevealed ? $tailcatStatus.address : REDACTED_TOKEN,
                    $tailcatStatus.models
                  )}</code
                >
                <div class="absolute top-1 right-1 flex gap-1">
                  <Button
                    variant="secondary"
                    size="icon-sm"
                    onclick={() => (configRevealed = !configRevealed)}
                    aria-label={configRevealed ? "隐藏连接 Token" : "显示连接 Token"}
                  >
                    {#if configRevealed}<EyeOff class="size-4" />{:else}<Eye class="size-4" />{/if}
                  </Button>
                  <Button
                    variant="secondary"
                    size="icon-sm"
                    onclick={copyPeerConfig}
                    aria-label="复制节点配置"
                  >
                    {#if configCopied}<Check class="size-4 text-green-600" />{:else}<Copy class="size-4" />{/if}
                  </Button>
                </div>
              </div>
            {/if}
          </TabsContent>
        </Tabs>
      {:else}
        <p class="text-muted-foreground text-sm">Tailcat 当前不可用。</p>
      {/if}
    </Card.Content>
  </Card.Root>

  <ActivityTable
    metrics={rows}
    storagePrefix="tailcat-activity"
    showModelColumn={true}
    showSourceColumn={true}
    showInflight={false}
    showPagination={true}
    {page}
    {limit}
    {total}
    totalPages={totalPages}
    onPageChange={setPage}
    onPageSizeChange={setPageSize}
    {sort}
    {order}
    onSortChange={setSort}
    title="Tailcat 调用记录"
    emptyMessage="暂无 Tailcat 调用记录"
    cardClass="min-h-[30rem] overflow-auto"
  />
</div>
