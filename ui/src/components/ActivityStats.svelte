<script lang="ts">
  import type { ActivityStatsData } from "../lib/types";
  import { persistentStore } from "../stores/persistent";
  import TokenHistogram from "./TokenHistogram.svelte";
  import { ChevronDown, X } from "@lucide/svelte";
  import * as Card from "$lib/components/ui/card/index.js";
  import { Button } from "$lib/components/ui/button/index.js";

  interface Props {
    stats: ActivityStatsData | null;
  }

  let { stats }: Props = $props();

  const nf = new Intl.NumberFormat();
  // smaller screens get larger units (e.g. 309.7M) so the numbers don't collide
  const compact = new Intl.NumberFormat(undefined, { notation: "compact", maximumFractionDigits: 1 });
  const items = $derived([
    { label: "请求数", value: stats?.total_requests ?? 0, unit: "已完成" },
    { label: "已缓存", value: stats?.total_cache_tokens ?? 0, unit: "Token" },
    { label: "已处理", value: stats?.total_input_tokens ?? 0, unit: "Token" },
    { label: "已生成", value: stats?.total_output_tokens ?? 0, unit: "Token" },
  ]);
  const histogramCollapsed = persistentStore<boolean>("activity-histogram-collapsed", false);
</script>

<Card.Root class="relative p-3">
  <Button
    variant="ghost"
    size="icon-xs"
    class="text-muted-foreground absolute right-2 top-2 rounded-full"
    onclick={() => ($histogramCollapsed = !$histogramCollapsed)}
    title={$histogramCollapsed ? "展开直方图" : "收起直方图"}
  >
    {#if $histogramCollapsed}
      <ChevronDown />
    {:else}
      <X />
    {/if}
  </Button>
  {#if !$histogramCollapsed}
    <div class="mb-3 flex flex-col gap-6 sm:flex-row">
      <div class="w-full min-w-0 sm:w-1/2">
        <div class="text-muted-foreground mb-1 text-sm font-medium">提示词处理</div>
        {#if stats?.prompt_histogram}
          <TokenHistogram
            data={stats.prompt_histogram}
            unit="提示词 Token/秒"
            colorClass="text-amber-500 dark:text-amber-400"
          />
        {:else}
          <div class="text-muted-foreground py-6 text-center text-sm">暂无提示词处理速度数据</div>
        {/if}
      </div>
      <div class="w-full min-w-0 sm:w-1/2">
        <div class="text-muted-foreground mb-1 text-sm font-medium">Token 生成</div>
        {#if stats?.gen_histogram}
          <TokenHistogram data={stats.gen_histogram} unit="Token/秒" />
        {:else}
          <div class="text-muted-foreground py-6 text-center text-sm">暂无生成速度数据</div>
        {/if}
      </div>
    </div>
  {/if}
  <div class="grid grid-cols-2 gap-x-6 gap-y-3 text-sm sm:grid-cols-4">
    {#each items as item}
      <div class="min-w-0">
        <div class="text-muted-foreground text-xs uppercase tracking-wider">{item.label}</div>
        <div class="text-sm">
          <span class="font-semibold lg:hidden" title={nf.format(item.value)}>{compact.format(item.value)}</span>
          <span class="hidden font-semibold lg:inline">{nf.format(item.value)}</span>
          {item.unit}
        </div>
      </div>
    {/each}
  </div>
</Card.Root>
