<script lang="ts">
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Label } from "$lib/components/ui/label/index.js";
  import type { ChatHistory } from "../../stores/chatHistory";

  /** The history controls for one chat page: how many to keep, and clearing. */
  let {
    history,
    disabled = false,
    onCleared,
  }: {
    history: ChatHistory<any>;
    disabled?: boolean;
    /** Called after everything was erased. */
    onCleared?: () => void;
  } = $props();

  // The history instance is created once per page and never swapped.
  // svelte-ignore state_referenced_locally
  const limit = history.limit;
  // svelte-ignore state_referenced_locally
  const available = history.available;
  // svelte-ignore state_referenced_locally
  const saveError = history.saveError;

  let confirming = $state(false);

  function onInput(event: Event) {
    const raw = (event.target as HTMLInputElement).value;
    if (raw === "") return;
    void history.setLimit(Number(raw));
  }

  async function clear() {
    confirming = false;
    await history.clear();
    onCleared?.();
  }
</script>

<div class="space-y-4">
  <div>
    <Label class="mb-1" for="history-limit">保留对话数量</Label>
    <Input id="history-limit" type="number" min="0" max="100" step="1" value={$limit} oninput={onInput} />
    <p class="text-muted-foreground mt-1 text-xs">
      设为 1 仅保留最近一次对话；设为 0 则不保存记录，每次打开均开启新对话。图片会计入浏览器存储空间。
    </p>
  </div>

  {#if !$available}
    <p class="text-destructive text-xs">当前浏览器不允许存储历史记录，因此无法保存对话。</p>
  {:else if $saveError}
    <p class="text-destructive text-xs">最近一次对话超出浏览器存储空间限制，未能保存。</p>
  {/if}

  <div class="flex items-center gap-2">
    {#if confirming}
      <Button variant="destructive" onclick={clear}>确认清空全部记录</Button>
      <Button variant="outline" onclick={() => (confirming = false)}>取消</Button>
    {:else}
      <Button variant="outline" {disabled} onclick={() => (confirming = true)}>清空历史记录</Button>
    {/if}
  </div>
</div>
