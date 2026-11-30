<script lang="ts">
  import { onDestroy } from "svelte";
  import { hasListedModels } from "../../stores/api";
  import { persistentStore } from "../../stores/persistent";
  import { createPlaygroundInterface } from "../../lib/playgroundInterface";
  import { generateVideo, warmVideoModel, type VideoTask } from "../../lib/videoApi";
  import { playgroundStores } from "../../stores/playgroundActivity";
  import ModelSelector from "./ModelSelector.svelte";
  import ExpandableTextarea from "./ExpandableTextarea.svelte";
  import EmptyState from "../EmptyState.svelte";
  import { isSubmitEnter } from "../../lib/ime";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import { Textarea } from "$lib/components/ui/textarea/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import { Download, Film, RotateCcw, Upload, X } from "@lucide/svelte";

  interface GeneratedVideoItem {
    id: string;
    url: string;
    prompt: string;
    task: VideoTask;
    size: string;
    duration: number;
    steps: number;
    elapsedSec: number;
    createdAt: number;
  }

  const iface = createPlaygroundInterface("playground-video-model", playgroundStores.videoGenerating);
  const selectedModelStore = iface.selectedModel;
  const busyStore = iface.busy;
  const error = iface.error;

  const taskStore = persistentStore<VideoTask>("playground-video-task", "t2va");
  const sizeStore = persistentStore<string>("playground-video-size", "960x576");
  const durationStore = persistentStore<string>("playground-video-duration", "2");
  const stepsStore = persistentStore<number>("playground-video-steps", 30);
  const seedStore = persistentStore<number>("playground-video-seed", -1);
  const flowShiftStore = persistentStore<number>("playground-video-flow-shift", 12);
  const audioFlowShiftStore = persistentStore<number>("playground-video-audio-flow-shift", 3);
  const fpsStore = persistentStore<number>("playground-video-fps", 24);
  const negativePromptStore = persistentStore<string>("playground-video-negative-prompt", "");

  let prompt = $state("");
  let isGenerating = $derived($busyStore);
  let showSettings = $state(false);
  let phase = $state<"idle" | "loading" | "generating">("idle");
  let elapsedSec = $state(0);

  let firstFrameFile = $state<File | null>(null);
  let firstFramePreview = $state<string | null>(null);
  let lastFrameFile = $state<File | null>(null);
  let lastFramePreview = $state<string | null>(null);
  let firstFrameInput: HTMLInputElement | undefined = $state();
  let lastFrameInput: HTMLInputElement | undefined = $state();

  let history = $state<GeneratedVideoItem[]>([]);
  let activeIndex = $state(0);

  let activeVideo = $derived(history[activeIndex] ?? null);
  let isImageToVideo = $derived($taskStore === "fl2va");
  let canGenerate = $derived(
    Boolean(prompt.trim()) &&
      Boolean($selectedModelStore) &&
      !isGenerating &&
      (!isImageToVideo || Boolean(firstFrameFile))
  );

  let timerHandle: ReturnType<typeof setInterval> | null = null;

  function startTimer() {
    stopTimer();
    elapsedSec = 0;
    const startedAt = Date.now();
    timerHandle = setInterval(() => {
      elapsedSec = Math.floor((Date.now() - startedAt) / 1000);
    }, 500);
  }

  function stopTimer() {
    if (timerHandle !== null) {
      clearInterval(timerHandle);
      timerHandle = null;
    }
  }

  function formatElapsed(sec: number): string {
    const mins = Math.floor(sec / 60);
    const rem = sec % 60;
    return `${String(mins).padStart(2, "0")}:${String(rem).padStart(2, "0")}`;
  }

  function taskLabel(task: VideoTask): string {
    return task === "fl2va" ? "图生视频" : "文生视频";
  }

  function setFrame(slot: "first" | "last", file: File | null) {
    if (slot === "first") {
      if (firstFramePreview) URL.revokeObjectURL(firstFramePreview);
      firstFrameFile = file;
      firstFramePreview = file ? URL.createObjectURL(file) : null;
      if (!file && firstFrameInput) firstFrameInput.value = "";
    } else {
      if (lastFramePreview) URL.revokeObjectURL(lastFramePreview);
      lastFrameFile = file;
      lastFramePreview = file ? URL.createObjectURL(file) : null;
      if (!file && lastFrameInput) lastFrameInput.value = "";
    }
  }

  function handleFileChange(slot: "first" | "last", event: Event) {
    const input = event.target as HTMLInputElement;
    const file = input.files?.[0] ?? null;
    if (file) {
      setFrame(slot, file);
    }
  }

  function handleDrop(slot: "first" | "last", event: DragEvent) {
    event.preventDefault();
    if (isGenerating) return;
    const file = event.dataTransfer?.files?.[0] ?? null;
    if (file && file.type.startsWith("image/")) {
      setFrame(slot, file);
    }
  }

  function resetSettings() {
    stepsStore.set(30);
    seedStore.set(-1);
    flowShiftStore.set(12);
    audioFlowShiftStore.set(3);
    fpsStore.set(24);
    negativePromptStore.set("");
  }

  async function generate() {
    const trimmedPrompt = prompt.trim();
    if (!trimmedPrompt || !$selectedModelStore || isGenerating) return;
    if (isImageToVideo && !firstFrameFile) {
      $error = "使用图生视频 (fl2va) 模式前，请先上传首帧图片。";
      return;
    }

    const [width, height] = $sizeStore.split("x").map(Number);
    const duration = Number($durationStore) || 2;
    const steps = Number($stepsStore) || 30;
    const fps = Number($fpsStore) || 24;
    const flowShift = Number($flowShiftStore) || 12;
    const audioFlowShift = Number($audioFlowShiftStore) || 3;
    const seed = Number($seedStore);
    const task = $taskStore;
    const startedAt = Date.now();

    startTimer();
    phase = "loading";

    try {
      await iface.run(async (signal) => {
        await warmVideoModel($selectedModelStore, signal);
        phase = "generating";

        const result = await generateVideo(
          {
            model: $selectedModelStore,
            prompt: trimmedPrompt,
            task,
            width,
            height,
            duration,
            fps,
            numInferenceSteps: steps,
            flowShift,
            audioFlowShift,
            seed: Number.isFinite(seed) && seed >= 0 ? seed : undefined,
            negativePrompt: $negativePromptStore,
            firstFrame: firstFrameFile,
            lastFrame: lastFrameFile,
          },
          signal
        );

        const url = URL.createObjectURL(result.blob);
        const item: GeneratedVideoItem = {
          id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
          url,
          prompt: trimmedPrompt,
          task,
          size: `${width}x${height}`,
          duration,
          steps,
          elapsedSec: Math.max(1, Math.round((Date.now() - startedAt) / 1000)),
          createdAt: Date.now(),
        };
        history = [item, ...history];
        activeIndex = 0;
      });
    } finally {
      stopTimer();
      phase = "idle";
    }
  }

  function cancelGeneration() {
    iface.cancel();
  }

  function clearAll() {
    for (const item of history) {
      URL.revokeObjectURL(item.url);
    }
    history = [];
    activeIndex = 0;
    $error = null;
    prompt = "";
  }

  function downloadVideo(item: GeneratedVideoItem) {
    const link = document.createElement("a");
    link.href = item.url;
    link.download = `generated-video-${item.task}-${item.size}-${item.createdAt}.mp4`;
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
  }

  function handleKeyDown(event: KeyboardEvent) {
    if (isSubmitEnter(event)) {
      event.preventDefault();
      generate();
    }
  }

  onDestroy(() => {
    stopTimer();
    if (firstFramePreview) URL.revokeObjectURL(firstFramePreview);
    if (lastFramePreview) URL.revokeObjectURL(lastFramePreview);
    for (const item of history) {
      URL.revokeObjectURL(item.url);
    }
  });
</script>

<div class="flex h-full min-h-0 min-w-0 flex-col overflow-y-auto">
  <!-- Controls bar -->
  <div class="shrink-0 flex flex-wrap items-center gap-2 mb-4">
    <ModelSelector
      bind:value={$selectedModelStore}
      placeholder="选择视频模型..."
      disabled={isGenerating}
      match={{ outputModalities: ["video"], profileIds: ["video"] }}
    />

    <Select.Root
      type="single"
      value={$taskStore}
      onValueChange={(v) => v && taskStore.set(v as VideoTask)}
      disabled={isGenerating}
    >
      <Select.Trigger class="h-9 w-40">{taskLabel($taskStore)}</Select.Trigger>
      <Select.Content>
        <Select.Item value="t2va">文生视频 (t2va)</Select.Item>
        <Select.Item value="fl2va">图生视频 (fl2va)</Select.Item>
      </Select.Content>
    </Select.Root>

    <Select.Root
      type="single"
      value={$sizeStore}
      onValueChange={(v) => v && sizeStore.set(v)}
      disabled={isGenerating}
    >
      <Select.Trigger class="h-9 w-36">{$sizeStore}</Select.Trigger>
      <Select.Content>
        <Select.Group>
          <Select.Label>横屏（32 像素对齐）</Select.Label>
          <Select.Item value="768x448">768x448（快速）</Select.Item>
          <Select.Item value="960x576">960x576 (16:9)</Select.Item>
          <Select.Item value="1344x768">1344x768（高清）</Select.Item>
        </Select.Group>
        <Select.Separator />
        <Select.Group>
          <Select.Label>竖屏（32 像素对齐）</Select.Label>
          <Select.Item value="448x768">448x768（快速）</Select.Item>
          <Select.Item value="576x960">576x960 (9:16)</Select.Item>
          <Select.Item value="768x1344">768x1344（高清）</Select.Item>
        </Select.Group>
      </Select.Content>
    </Select.Root>

    <Select.Root
      type="single"
      value={$durationStore}
      onValueChange={(v) => v && durationStore.set(v)}
      disabled={isGenerating}
    >
      <Select.Trigger class="h-9 w-24">{$durationStore} 秒</Select.Trigger>
      <Select.Content>
        <Select.Item value="2">2 秒</Select.Item>
        <Select.Item value="5">5 秒</Select.Item>
        <Select.Item value="10">10 秒</Select.Item>
      </Select.Content>
    </Select.Root>

    <Button variant="outline" onclick={() => (showSettings = true)} disabled={isGenerating}>
      设置
    </Button>
  </div>

  <!-- Settings Dialog -->
  <Dialog.Root bind:open={showSettings}>
    <Dialog.Content class="max-h-[85dvh] overflow-y-auto sm:max-w-xl">
      <Dialog.Header>
        <Dialog.Title>视频设置</Dialog.Title>
        <Dialog.Description>
          配置视频生成模型的扩散采样参数。
        </Dialog.Description>
      </Dialog.Header>

      <div class="grid grid-cols-2 md:grid-cols-3 gap-3 mb-3">
        <label class="flex flex-col gap-1">
          <span class="text-xs text-muted-foreground">采样步数</span>
          <Input type="number" class="h-8" bind:value={$stepsStore} min="1" max="100" />
        </label>
        <label class="flex flex-col gap-1">
          <span class="text-xs text-muted-foreground">随机种子（-1 表示随机）</span>
          <Input type="number" class="h-8" bind:value={$seedStore} min="-1" />
        </label>
        <label class="flex flex-col gap-1">
          <span class="text-xs text-muted-foreground">帧率 (FPS)（H3 默认 24）</span>
          <Input type="number" class="h-8" bind:value={$fpsStore} min="1" max="60" />
        </label>
        <label class="flex flex-col gap-1">
          <span class="text-xs text-muted-foreground">Flow Shift</span>
          <Input type="number" class="h-8" bind:value={$flowShiftStore} min="0" max="30" step="0.5" />
        </label>
        <label class="flex flex-col gap-1">
          <span class="text-xs text-muted-foreground">音频 Flow Shift</span>
          <Input
            type="number"
            class="h-8"
            bind:value={$audioFlowShiftStore}
            min="0"
            max="20"
            step="0.5"
          />
        </label>
      </div>

      <label class="flex flex-col gap-1 mb-3">
        <span class="text-xs text-muted-foreground">反向提示词</span>
        <Textarea
          bind:value={$negativePromptStore}
          class="max-h-32 resize-none overflow-y-auto"
          rows={2}
          placeholder="需要避免出现的元素..."
        ></Textarea>
      </label>

      <Dialog.Footer class="flex items-center justify-between gap-2">
        <Button variant="ghost" size="sm" onclick={resetSettings}>
          <RotateCcw class="size-3.5 mr-1.5" />
          恢复默认
        </Button>
        <Button onclick={() => (showSettings = false)}>完成</Button>
      </Dialog.Footer>
    </Dialog.Content>
  </Dialog.Root>

  {#if !$hasListedModels}
    <EmptyState message="尚未配置模型。请在配置文件中添加模型后再生成视频。" />
  {:else}
    <!-- Image inputs for Image to Video (fl2va) -->
    {#if isImageToVideo}
      <div class="shrink-0 grid grid-cols-1 sm:grid-cols-2 gap-2 mb-3">
        <!-- First Frame -->
        <div
          class="relative flex items-center gap-3 rounded-md border border-dashed border-border bg-muted/20 px-3 py-2"
          ondragover={(e) => e.preventDefault()}
          ondrop={(e) => handleDrop("first", e)}
          role="region"
          aria-label="上传首帧图片"
        >
          <input
            bind:this={firstFrameInput}
            type="file"
            accept="image/*"
            class="hidden"
            disabled={isGenerating}
            onchange={(e) => handleFileChange("first", e)}
          />
          {#if firstFramePreview && firstFrameFile}
            <img
              src={firstFramePreview}
              alt="首帧图片预览"
              class="h-12 w-16 shrink-0 rounded object-cover border border-border"
            />
            <div class="min-w-0 flex-1">
              <p class="text-xs font-medium">首帧图片</p>
              <p class="text-xs text-muted-foreground truncate">{firstFrameFile.name}</p>
            </div>
            <Button
              variant="ghost"
              size="icon"
              class="h-7 w-7 shrink-0"
              disabled={isGenerating}
              onclick={() => setFrame("first", null)}
              aria-label="移除首帧图片"
            >
              <X class="size-4" />
            </Button>
          {:else}
            <button
              type="button"
              class="flex w-full items-center gap-2.5 text-left text-xs text-muted-foreground hover:text-foreground cursor-pointer disabled:opacity-50"
              disabled={isGenerating}
              onclick={() => firstFrameInput?.click()}
            >
              <Upload class="size-4 shrink-0" />
              <div>
                <p class="font-medium text-foreground">首帧图片（必填）</p>
                <p>点击或拖放图片，作为视频生成的起始参考画面</p>
              </div>
            </button>
          {/if}
        </div>

        <!-- Last Frame -->
        <div
          class="relative flex items-center gap-3 rounded-md border border-dashed border-border bg-muted/20 px-3 py-2"
          ondragover={(e) => e.preventDefault()}
          ondrop={(e) => handleDrop("last", e)}
          role="region"
          aria-label="上传尾帧图片"
        >
          <input
            bind:this={lastFrameInput}
            type="file"
            accept="image/*"
            class="hidden"
            disabled={isGenerating}
            onchange={(e) => handleFileChange("last", e)}
          />
          {#if lastFramePreview && lastFrameFile}
            <img
              src={lastFramePreview}
              alt="尾帧图片预览"
              class="h-12 w-16 shrink-0 rounded object-cover border border-border"
            />
            <div class="min-w-0 flex-1">
              <p class="text-xs font-medium">尾帧图片（可选）</p>
              <p class="text-xs text-muted-foreground truncate">{lastFrameFile.name}</p>
            </div>
            <Button
              variant="ghost"
              size="icon"
              class="h-7 w-7 shrink-0"
              disabled={isGenerating}
              onclick={() => setFrame("last", null)}
              aria-label="移除尾帧图片"
            >
              <X class="size-4" />
            </Button>
          {:else}
            <button
              type="button"
              class="flex w-full items-center gap-2.5 text-left text-xs text-muted-foreground hover:text-foreground cursor-pointer disabled:opacity-50"
              disabled={isGenerating}
              onclick={() => lastFrameInput?.click()}
            >
              <Upload class="size-4 shrink-0" />
              <div>
                <p class="font-medium text-foreground">尾帧图片（可选）</p>
                <p>点击或拖放尾帧图片（通过 input_references 传入）</p>
              </div>
            </button>
          {/if}
        </div>
      </div>
    {/if}

    <!-- Video display area -->
    <div
      class="min-h-48 min-w-0 flex-1 overflow-hidden mb-4 flex flex-col items-center justify-center bg-background border border-border rounded-md"
      role="region"
      aria-label="生成的视频"
    >
      {#if isGenerating}
        <div class="text-center text-muted-foreground p-6">
          <div
            class="inline-block w-8 h-8 border-4 border-primary border-t-transparent rounded-full animate-spin mb-3"
          ></div>
          <p class="text-sm font-medium text-foreground">
            {phase === "loading" ? "正在加载视频模型..." : "正在生成视频..."}
          </p>
          <p class="text-xs mt-1 font-mono">{formatElapsed(elapsedSec)}</p>
          <p class="text-xs mt-2">
            {taskLabel($taskStore)} · {$sizeStore} · {$durationStore} 秒 · {$stepsStore} 步
          </p>
          {#if phase === "loading"}
            <p class="text-xs mt-1 opacity-80">
              正在启动上游服务并加载模型权重（冷启动可能需要 1–3 分钟）。
            </p>
          {/if}
        </div>
      {:else if $error}
        <!-- Keyboard users need to focus this region to scroll long API errors. -->
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div
          class="h-full w-full overflow-auto text-center text-red-500 p-4 [overflow-wrap:anywhere]"
          role="region"
          aria-label="视频生成错误"
          tabindex="0"
        >
          <p class="font-medium">错误</p>
          <p class="text-sm mt-1">{$error}</p>
        </div>
      {:else if activeVideo}
        <div class="flex h-full w-full min-h-0 flex-col">
          <div class="relative flex flex-1 min-h-0 items-center justify-center bg-black/90 p-2">
            <!-- svelte-ignore a11y_media_has_caption -->
            <video
              src={activeVideo.url}
              controls
              autoplay
              loop
              playsinline
              class="aspect-video h-full w-full max-h-[55dvh] sm:max-h-full object-contain rounded"
            ></video>
          </div>

          <div
            class="shrink-0 flex flex-wrap items-center justify-between gap-2 border-t border-border px-3 py-2 text-xs text-muted-foreground"
          >
            <div class="min-w-0 flex-1">
              <p class="truncate text-foreground font-medium" title={activeVideo.prompt}>
                {activeVideo.prompt}
              </p>
              <p class="mt-0.5">
                {taskLabel(activeVideo.task)} · {activeVideo.size} · {activeVideo.duration} 秒 ·
                {activeVideo.steps} 步 · {formatElapsed(activeVideo.elapsedSec)}
              </p>
            </div>
            <Button variant="outline" size="sm" onclick={() => downloadVideo(activeVideo)}>
              <Download class="size-3.5 mr-1.5" />
              下载 MP4
            </Button>
          </div>

          {#if history.length > 1}
            <div
              class="shrink-0 flex items-center gap-1.5 overflow-x-auto border-t border-border px-3 py-1.5"
            >
              {#each history as item, idx (item.id)}
                <button
                  type="button"
                  class="shrink-0 rounded px-2 py-1 text-xs border transition-colors cursor-pointer {idx === activeIndex
                    ? 'border-primary bg-primary/10 text-foreground font-medium'
                    : 'border-border text-muted-foreground hover:text-foreground'}"
                  onclick={() => (activeIndex = idx)}
                >
                  #{history.length - idx} · {item.size} · {item.duration} 秒
                </button>
              {/each}
            </div>
          {/if}
        </div>
      {:else}
        <div class="text-center text-muted-foreground p-6">
          <Film class="size-8 mx-auto mb-2 opacity-50" />
          <p>在下方输入提示词以生成音画同步的视频</p>
          {#if isImageToVideo && !firstFrameFile}
            <p class="text-xs mt-1">请在上方上传首帧图片以启用图生视频。</p>
          {/if}
        </div>
      {/if}
    </div>

    <!-- Prompt input area -->
    <div class="shrink-0 flex flex-col md:flex-row gap-2">
      <ExpandableTextarea
        bind:value={prompt}
        class="max-h-32 overflow-y-auto md:max-h-40"
        placeholder={isImageToVideo
          ? "描述图片中的动态变化、镜头运动及声音效果..."
          : "描述你想生成的视频场景、镜头运动及声音效果..."}
        rows={3}
        onkeydown={handleKeyDown}
        disabled={isGenerating || !$selectedModelStore}
      />
      <div class="flex flex-row md:flex-col gap-2">
        {#if isGenerating}
          <Button variant="destructive" class="flex-1 md:flex-none" onclick={cancelGeneration}>
            取消
          </Button>
        {:else}
          <Button class="flex-1 md:flex-none" onclick={generate} disabled={!canGenerate}>
            生成
          </Button>
          <Button
            variant="outline"
            class="flex-1 md:flex-none"
            onclick={clearAll}
            disabled={history.length === 0 && !$error && !prompt.trim()}
          >
            清空
          </Button>
        {/if}
      </div>
    </div>
  {/if}
</div>
