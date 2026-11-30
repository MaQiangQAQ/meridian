<script lang="ts">
  import { onDestroy } from "svelte";
  import { hasListedModels, playgroundModels } from "../../stores/api";
  import { persistentStore } from "../../stores/persistent";
  import { createPlaygroundInterface } from "../../lib/playgroundInterface";
  import {
    cancelDocumentTask,
    createDocumentTask,
    downloadDocumentResult,
    getDocumentTask,
    isTerminalTaskStatus,
    SUPPORTED_DOCUMENT_EXTENSIONS,
    uploadDocumentFile,
    warmDocumentService,
    type DocumentFileStatus,
    type DocumentOcrMode,
    type DocumentOutputFormat,
    type DocumentTier,
  } from "../../lib/documentApi";
  import { createStoredZip, extractZipEntries } from "../../lib/zipUtil";
  import { renderMarkdown } from "../../lib/markdown";
  import { copyText } from "../../lib/clipboard";
  import { formatDuration, formatFileSize } from "../../lib/format";
  import { playgroundStores } from "../../stores/playgroundActivity";
  import ModelSelector from "./ModelSelector.svelte";
  import EmptyState from "../EmptyState.svelte";
  import { Button } from "$lib/components/ui/button/index.js";
  import { Input } from "$lib/components/ui/input/index.js";
  import * as Select from "$lib/components/ui/select/index.js";
  import * as Dialog from "$lib/components/ui/dialog/index.js";
  import {
    Check,
    Code,
    Copy,
    Download,
    Eye,
    FileText,
    FolderArchive,
    LoaderCircle,
    RotateCcw,
    Settings,
    Trash2,
    Upload,
    X,
  } from "@lucide/svelte";

  type LocalFileStatus = "queued" | "uploading" | DocumentFileStatus;

  interface BatchFileItem {
    localId: string;
    file: File;
    fileId: string | null;
    status: LocalFileStatus;
    tier: string | null;
    durationMs: number | null;
    error: string | null;
    markdown: string | null;
    renderedHtml: string | null;
    imageUrls: string[];
    resultBlob: Blob | null;
    resultFileName: string | null;
    fetchingResult: boolean;
  }

  const iface = createPlaygroundInterface(
    "playground-document-model",
    playgroundStores.documentParsing
  );
  const selectedModelStore = iface.selectedModel;
  const busyStore = iface.busy;
  const error = iface.error;

  const tierStore = persistentStore<DocumentTier>("playground-document-tier", "auto");
  const ocrModeStore = persistentStore<DocumentOcrMode>("playground-document-ocr", "auto");
  const pageRangeStore = persistentStore<string>("playground-document-page-range", "");
  const exportDocxStore = persistentStore<boolean>("playground-document-fmt-docx", false);
  const exportHtmlStore = persistentStore<boolean>("playground-document-fmt-html", false);
  const exportLatexStore = persistentStore<boolean>("playground-document-fmt-latex", false);

  let isParsing = $derived($busyStore);
  let showSettings = $state(false);
  let phase = $state<"idle" | "warming" | "uploading" | "parsing">("idle");
  let activeTaskId = $state<string | null>(null);
  let elapsedSec = $state(0);
  let isDragging = $state(false);
  let viewMode = $state<"rendered" | "raw">("rendered");
  let copiedKey = $state<string | null>(null);
  let fileInput: HTMLInputElement | undefined = $state();

  let items = $state<BatchFileItem[]>([]);
  let selectedLocalId = $state<string | null>(null);

  let selectedItem = $derived(
    items.find((it) => it.localId === selectedLocalId) ?? items[0] ?? null
  );
  let completedCount = $derived(items.filter((it) => it.status === "completed").length);
  let failedCount = $derived(items.filter((it) => it.status === "failed").length);
  let canStart = $derived(
    items.length > 0 && Boolean($selectedModelStore) && !isParsing
  );

  // Auto-select mineru model on first open when nothing is chosen yet
  $effect(() => {
    if (!$selectedModelStore && $playgroundModels.length > 0) {
      const mineru = $playgroundModels.find((m) => m.id.toLowerCase().includes("mineru"));
      if (mineru) {
        selectedModelStore.set(mineru.id);
      }
    }
  });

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

  function tierLabel(tier: DocumentTier): string {
    switch (tier) {
      case "standard":
        return "标准 (VLM 精解析)";
      case "basic":
        return "基础 (轻量模型)";
      case "flash":
        return "极速 (原生提取)";
      default:
        return "自动选择";
    }
  }

  function ocrLabel(mode: DocumentOcrMode): string {
    switch (mode) {
      case "txt":
        return "仅文本";
      case "ocr":
        return "强制 OCR";
      default:
        return "自动 OCR";
    }
  }

  function statusLabel(status: LocalFileStatus): string {
    switch (status) {
      case "queued":
        return "待解析";
      case "uploading":
        return "上传中";
      case "waiting-file":
        return "等待上传";
      case "pending":
        return "排队中";
      case "running":
        return "解析中";
      case "completed":
        return "已完成";
      case "failed":
        return "失败";
      case "canceled":
        return "已取消";
    }
  }

  function statusBadgeClass(status: LocalFileStatus): string {
    switch (status) {
      case "completed":
        return "bg-emerald-500/15 text-emerald-700 dark:text-emerald-300";
      case "failed":
        return "bg-red-500/15 text-red-700 dark:text-red-300";
      case "running":
      case "uploading":
        return "bg-blue-500/15 text-blue-700 dark:text-blue-300";
      case "pending":
      case "waiting-file":
        return "bg-amber-500/15 text-amber-700 dark:text-amber-300";
      default:
        return "bg-muted text-muted-foreground";
    }
  }

  function revokeItemAssets(item: BatchFileItem) {
    for (const url of item.imageUrls) {
      URL.revokeObjectURL(url);
    }
    item.imageUrls = [];
  }

  function addFiles(fileList: FileList | File[]) {
    const incoming = Array.from(fileList);
    if (incoming.length === 0) return;

    const existingKeys = new Set(items.map((it) => `${it.file.name}::${it.file.size}::${it.file.lastModified}`));
    const added: BatchFileItem[] = [];

    for (const file of incoming) {
      if (items.length + added.length >= 100) {
        $error = "单次批量任务最多支持 100 个文件，已自动截断超出部分。";
        break;
      }
      const key = `${file.name}::${file.size}::${file.lastModified}`;
      if (existingKeys.has(key)) continue;
      existingKeys.add(key);

      added.push({
        localId: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        file,
        fileId: null,
        status: "queued",
        tier: null,
        durationMs: null,
        error: null,
        markdown: null,
        renderedHtml: null,
        imageUrls: [],
        resultBlob: null,
        resultFileName: null,
        fetchingResult: false,
      });
    }

    if (added.length > 0) {
      items = [...items, ...added];
      if (!selectedLocalId) {
        selectedLocalId = added[0].localId;
      }
    }
  }

  function handleFileChange(event: Event) {
    const input = event.target as HTMLInputElement;
    if (input.files) {
      addFiles(input.files);
      input.value = "";
    }
  }

  function handleDrop(event: DragEvent) {
    event.preventDefault();
    isDragging = false;
    if (isParsing) return;
    if (event.dataTransfer?.files) {
      addFiles(event.dataTransfer.files);
    }
  }

  function removeItem(localId: string) {
    if (isParsing) return;
    const target = items.find((it) => it.localId === localId);
    if (target) revokeItemAssets(target);
    items = items.filter((it) => it.localId !== localId);
    if (selectedLocalId === localId) {
      selectedLocalId = items[0]?.localId ?? null;
    }
  }

  function clearAll() {
    if (isParsing) return;
    for (const item of items) {
      revokeItemAssets(item);
    }
    items = [];
    selectedLocalId = null;
    activeTaskId = null;
    $error = null;
  }

  function resetSettings() {
    tierStore.set("auto");
    ocrModeStore.set("auto");
    pageRangeStore.set("");
    exportDocxStore.set(false);
    exportHtmlStore.set(false);
    exportLatexStore.set(false);
  }

  function stripExtension(name: string): string {
    const idx = name.lastIndexOf(".");
    return idx > 0 ? name.slice(0, idx) : name;
  }

  function mimeTypeForPath(path: string): string {
    const lower = path.toLowerCase();
    if (lower.endsWith(".png")) return "image/png";
    if (lower.endsWith(".jpg") || lower.endsWith(".jpeg")) return "image/jpeg";
    if (lower.endsWith(".webp")) return "image/webp";
    if (lower.endsWith(".gif")) return "image/gif";
    if (lower.endsWith(".svg")) return "image/svg+xml";
    return "application/octet-stream";
  }

  function rewriteImageSources(markdown: string, imageMap: Map<string, string>): string {
    if (imageMap.size === 0) return markdown;
    // Rewrite both Markdown image links ![alt](images/x.jpg) and HTML <img src="images/x.jpg">
    let out = markdown.replace(/(!\[[^\]]*\]\()([^)]+)(\))/g, (match, pre, rawSrc, post) => {
      const cleaned = rawSrc.trim().replace(/^\.\//, "");
      const url = imageMap.get(cleaned) ?? imageMap.get(`images/${cleaned}`);
      return url ? `${pre}${url}${post}` : match;
    });
    out = out.replace(/(<img\b[^>]*\bsrc=["'])([^"']+)(["'])/gi, (match, pre, rawSrc, post) => {
      const cleaned = rawSrc.trim().replace(/^\.\//, "");
      const url = imageMap.get(cleaned) ?? imageMap.get(`images/${cleaned}`);
      return url ? `${pre}${url}${post}` : match;
    });
    return out;
  }

  async function hydrateItemResult(model: string, item: BatchFileItem, signal: AbortSignal) {
    if (!item.fileId || item.resultBlob || item.fetchingResult) return;
    item.fetchingResult = true;
    try {
      const { blob } = await downloadDocumentResult(model, item.fileId, signal);
      item.resultBlob = blob;
      item.resultFileName = `${stripExtension(item.file.name)}-mineru.zip`;

      const entries = await extractZipEntries(await blob.arrayBuffer());
      const mdBytes = entries.get("markdown.md") ?? entries.get("full.md");
      const decoder = new TextDecoder("utf-8");

      revokeItemAssets(item);
      const imageMap = new Map<string, string>();
      const createdUrls: string[] = [];

      for (const [entryPath, data] of entries.entries()) {
        if (entryPath.startsWith("images/") && data.length > 0) {
          const copy = new Uint8Array(data.byteLength);
          copy.set(data);
          const url = URL.createObjectURL(new Blob([copy], { type: mimeTypeForPath(entryPath) }));
          imageMap.set(entryPath, url);
          imageMap.set(entryPath.slice("images/".length), url);
          createdUrls.push(url);
        }
      }
      item.imageUrls = createdUrls;

      if (mdBytes) {
        const mdText = decoder.decode(mdBytes);
        item.markdown = mdText;
        const previewMd = rewriteImageSources(mdText, imageMap);
        item.renderedHtml = renderMarkdown(previewMd);
      } else {
        item.markdown = "";
        item.renderedHtml = "<p>已生成解析产物压缩包，点击上方下载按钮获取文件。</p>";
      }
    } catch (err) {
      if (!(err instanceof Error && err.name === "AbortError")) {
        item.error = err instanceof Error ? err.message : "下载解析结果失败";
      }
    } finally {
      item.fetchingResult = false;
    }
  }

  function delay(ms: number, signal: AbortSignal): Promise<void> {
    return new Promise((resolve, reject) => {
      if (signal.aborted) {
        reject(new DOMException("Aborted", "AbortError"));
        return;
      }
      const timer = setTimeout(() => {
        signal.removeEventListener("abort", onAbort);
        resolve();
      }, ms);
      function onAbort() {
        clearTimeout(timer);
        reject(new DOMException("Aborted", "AbortError"));
      }
      signal.addEventListener("abort", onAbort, { once: true });
    });
  }

  async function startBatchParse() {
    if (!canStart) return;

    const model = $selectedModelStore;
    const formats: DocumentOutputFormat[] = ["default"];
    if ($exportDocxStore) formats.push("docx");
    if ($exportHtmlStore) formats.push("html");
    if ($exportLatexStore) formats.push("latex");

    // Reset previous run state on queued items
    for (const item of items) {
      revokeItemAssets(item);
      item.fileId = null;
      item.status = "queued";
      item.tier = null;
      item.durationMs = null;
      item.error = null;
      item.markdown = null;
      item.renderedHtml = null;
      item.resultBlob = null;
      item.resultFileName = null;
      item.fetchingResult = false;
    }

    startTimer();
    phase = "warming";
    activeTaskId = null;

    try {
      await iface.run(async (signal) => {
        await warmDocumentService(model, signal);

        phase = "uploading";
        const created = await createDocumentTask(
          model,
          items.map((it) => it.file),
          {
            tier: $tierStore,
            ocrMode: $ocrModeStore,
            pageRange: $pageRangeStore,
            outputFormats: formats,
          },
          signal
        );

        activeTaskId = created.task_id;
        const byFileId = new Map<string, BatchFileItem>();
        created.files.forEach((cf, idx) => {
          const item = items[idx];
          if (item) {
            item.fileId = cf.file_id;
            item.status = cf.status;
            byFileId.set(cf.file_id, item);
          }
        });

        // Upload up to 3 files concurrently
        const uploadQueue = [...items];
        const workers = Array.from({ length: Math.min(3, uploadQueue.length) }, async () => {
          while (uploadQueue.length > 0) {
            if (signal.aborted) throw new DOMException("Aborted", "AbortError");
            const item = uploadQueue.shift();
            if (!item || !item.fileId) continue;
            item.status = "uploading";
            await uploadDocumentFile(model, created.task_id, item.fileId, item.file, signal);
            item.status = "pending";
          }
        });
        await Promise.all(workers);

        phase = "parsing";
        const hydrateTasks: Promise<void>[] = [];

        while (true) {
          const detail = await getDocumentTask(model, created.task_id, signal);
          for (const f of detail.files) {
            const item = byFileId.get(f.file_id);
            if (!item) continue;
            item.status = f.status;
            if (f.parse) {
              item.tier = f.parse.tier;
              item.durationMs = f.parse.duration_ms ?? null;
            }
            if (f.error) {
              item.error = f.error.message;
            }
            if (f.status === "completed" && !item.resultBlob && !item.fetchingResult) {
              hydrateTasks.push(hydrateItemResult(model, item, signal));
              if (!selectedItem || selectedItem.status !== "completed") {
                selectedLocalId = item.localId;
              }
            }
          }

          if (isTerminalTaskStatus(detail.status)) {
            break;
          }
          await delay(1200, signal);
        }

        await Promise.all(hydrateTasks);
      });
    } finally {
      stopTimer();
      phase = "idle";
    }
  }

  async function cancelBatch() {
    const taskId = activeTaskId;
    const model = $selectedModelStore;
    iface.cancel();
    if (taskId && model) {
      await cancelDocumentTask(model, taskId);
    }
  }

  function triggerDownload(blob: Blob, filename: string) {
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  function downloadSingleMarkdown(item: BatchFileItem) {
    if (item.markdown === null) return;
    const blob = new Blob([item.markdown], { type: "text/markdown;charset=utf-8" });
    triggerDownload(blob, `${stripExtension(item.file.name)}.md`);
  }

  function downloadSingleZip(item: BatchFileItem) {
    if (!item.resultBlob) return;
    triggerDownload(item.resultBlob, item.resultFileName ?? `${stripExtension(item.file.name)}-mineru.zip`);
  }

  async function downloadAllAsZip() {
    const completed = items.filter((it) => it.status === "completed" && it.resultBlob);
    if (completed.length === 0) return;

    const entries: { name: string; data: Uint8Array }[] = [];
    const usedNames = new Set<string>();

    for (const item of completed) {
      let base = stripExtension(item.file.name);
      let suffix = 1;
      while (usedNames.has(base)) {
        base = `${stripExtension(item.file.name)}_${suffix++}`;
      }
      usedNames.add(base);

      if (item.markdown !== null) {
        entries.push({
          name: `${base}/${base}.md`,
          data: new TextEncoder().encode(item.markdown),
        });
      }
      if (item.resultBlob) {
        const bytes = new Uint8Array(await item.resultBlob.arrayBuffer());
        entries.push({
          name: `${base}/${base}-full.zip`,
          data: bytes,
        });
      }
    }

    const zipBlob = createStoredZip(entries);
    triggerDownload(zipBlob, `mineru-batch-${Date.now()}.zip`);
  }

  async function handleCopy(key: string, text: string) {
    await copyText(text);
    copiedKey = key;
    setTimeout(() => {
      if (copiedKey === key) copiedKey = null;
    }, 1500);
  }

  async function copyAllMarkdown() {
    const completed = items.filter((it) => it.status === "completed" && it.markdown !== null);
    if (completed.length === 0) return;
    const merged = completed
      .map((it) => `<!-- ${it.file.name} -->\n\n${it.markdown ?? ""}`)
      .join("\n\n---\n\n");
    await handleCopy("all", merged);
  }

  onDestroy(() => {
    stopTimer();
    for (const item of items) {
      revokeItemAssets(item);
    }
  });
</script>

<div class="flex h-full min-h-0 min-w-0 flex-col overflow-hidden">
  <!-- Top Controls Bar -->
  <div class="shrink-0 flex flex-wrap items-center gap-2 mb-3">
    <ModelSelector
      bind:value={$selectedModelStore}
      placeholder="选择文档解析服务（如 demo-doc-ocr）..."
      disabled={isParsing}
      match={{ outputModalities: ["document"] }}
    />

    <Select.Root
      type="single"
      value={$tierStore}
      onValueChange={(v) => v && tierStore.set(v as DocumentTier)}
      disabled={isParsing}
    >
      <Select.Trigger class="h-9 w-40">{tierLabel($tierStore)}</Select.Trigger>
      <Select.Content>
        <Select.Item value="auto">自动选择（推荐）</Select.Item>
        <Select.Item value="standard">标准（VLM 精解析）</Select.Item>
        <Select.Item value="basic">基础（轻量模型）</Select.Item>
        <Select.Item value="flash">极速（原生文档）</Select.Item>
      </Select.Content>
    </Select.Root>

    <Select.Root
      type="single"
      value={$ocrModeStore}
      onValueChange={(v) => v && ocrModeStore.set(v as DocumentOcrMode)}
      disabled={isParsing}
    >
      <Select.Trigger class="h-9 w-28">{ocrLabel($ocrModeStore)}</Select.Trigger>
      <Select.Content>
        <Select.Item value="auto">自动 OCR</Select.Item>
        <Select.Item value="txt">仅文本</Select.Item>
        <Select.Item value="ocr">强制 OCR</Select.Item>
      </Select.Content>
    </Select.Root>

    <Button variant="outline" onclick={() => (showSettings = true)} disabled={isParsing}>
      <Settings class="size-4 mr-1.5" />
      设置
    </Button>

    <div class="flex items-center gap-2 ml-auto">
      {#if isParsing}
        <span class="text-xs text-muted-foreground font-mono">
          {phase === "warming"
            ? "启动服务中"
            : phase === "uploading"
              ? "上传文件中"
              : `解析中 ${completedCount}/${items.length}`}
          · {formatElapsed(elapsedSec)}
        </span>
        <Button variant="destructive" size="sm" onclick={cancelBatch}>
          取消任务
        </Button>
      {:else}
        <Button size="sm" onclick={startBatchParse} disabled={!canStart}>
          开始批量解析{items.length > 0 ? ` (${items.length})` : ""}
        </Button>
        {#if completedCount > 0}
          <Button variant="outline" size="sm" onclick={downloadAllAsZip}>
            <FolderArchive class="size-4 mr-1.5" />
            打包下载全部
          </Button>
          <Button variant="outline" size="sm" onclick={copyAllMarkdown}>
            {#if copiedKey === "all"}
              <Check class="size-4 mr-1.5 text-emerald-500" />
              已复制全部
            {:else}
              <Copy class="size-4 mr-1.5" />
              合并复制 MD
            {/if}
          </Button>
        {/if}
        <Button
          variant="outline"
          size="sm"
          onclick={clearAll}
          disabled={items.length === 0 && !$error}
        >
          清空
        </Button>
      {/if}
    </div>
  </div>

  <!-- Settings Dialog -->
  <Dialog.Root bind:open={showSettings}>
    <Dialog.Content class="max-h-[85dvh] overflow-y-auto sm:max-w-lg">
      <Dialog.Header>
        <Dialog.Title>文档解析设置</Dialog.Title>
        <Dialog.Description>
          配置 MinerU 4 批量解析参数与附加导出格式（默认包含 Markdown、JSON 与插图）。
        </Dialog.Description>
      </Dialog.Header>

      <div class="flex flex-col gap-4 py-2">
        <label class="flex flex-col gap-1">
          <span class="text-xs text-muted-foreground">PDF 页码范围（留空表示全部页面，如 1-5,8）</span>
          <Input
            type="text"
            class="h-8"
            bind:value={$pageRangeStore}
            placeholder="例如：1-10, 15"
          />
        </label>

        <div class="flex flex-col gap-2">
          <span class="text-xs text-muted-foreground">附加导出格式（打包在每个文件的完整 ZIP 中）</span>
          <label class="flex items-center gap-2 text-sm cursor-pointer">
            <input type="checkbox" bind:checked={$exportDocxStore} class="rounded" />
            <span>同时导出 Word 文档（.docx）</span>
          </label>
          <label class="flex items-center gap-2 text-sm cursor-pointer">
            <input type="checkbox" bind:checked={$exportHtmlStore} class="rounded" />
            <span>同时导出独立网页（.html，内嵌插图）</span>
          </label>
          <label class="flex items-center gap-2 text-sm cursor-pointer">
            <input type="checkbox" bind:checked={$exportLatexStore} class="rounded" />
            <span>同时导出 LaTeX 源码（.tex）</span>
          </label>
        </div>
      </div>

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
    <EmptyState message="尚未配置模型，请先在配置中添加 MinerU 服务。" />
  {:else}
    {#if $error}
      <div class="shrink-0 mb-3 rounded-md border border-red-500/40 bg-red-500/10 px-3 py-2 text-xs text-red-600 dark:text-red-400">
        {$error}
      </div>
    {/if}

    <!-- Main two-column workspace: Left = upload & batch queue, Right = preview -->
    <div class="flex-1 min-h-0 grid grid-cols-1 lg:grid-cols-12 gap-3 overflow-hidden">
      <!-- Left column: Batch upload dropzone + file queue -->
      <div class="lg:col-span-4 flex flex-col min-h-0 rounded-md border border-border bg-background overflow-hidden">
        <!-- Dropzone -->
        <div
          class="shrink-0 border-b border-border p-3 transition-colors {isDragging
            ? 'bg-primary/10 border-primary'
            : 'bg-muted/20'}"
          ondragover={(e) => {
            e.preventDefault();
            if (!isParsing) isDragging = true;
          }}
          ondragleave={() => (isDragging = false)}
          ondrop={handleDrop}
          role="region"
          aria-label="批量上传本地文档"
        >
          <input
            bind:this={fileInput}
            type="file"
            multiple
            accept={SUPPORTED_DOCUMENT_EXTENSIONS.join(",")}
            class="hidden"
            disabled={isParsing}
            onchange={handleFileChange}
          />
          <button
            type="button"
            class="flex w-full flex-col items-center justify-center gap-1.5 rounded-md border border-dashed border-border px-3 py-4 text-center text-xs text-muted-foreground hover:border-primary/60 hover:text-foreground transition-colors cursor-pointer disabled:opacity-50"
            disabled={isParsing}
            onclick={() => fileInput?.click()}
          >
            <Upload class="size-5" />
            <span class="font-medium text-foreground">点击选择或拖拽多个本地文档</span>
            <span>支持 PDF、图片、Word/PPT/Excel、HTML、EPUB、OFD（单批最多 100 份）</span>
          </button>
        </div>

        <!-- Queue summary bar -->
        <div class="shrink-0 flex items-center justify-between border-b border-border px-3 py-1.5 text-xs text-muted-foreground">
          <span>队列文件：{items.length}</span>
          {#if completedCount > 0 || failedCount > 0}
            <span>
              成功 {completedCount}{#if failedCount > 0} · 失败 {failedCount}{/if}
            </span>
          {/if}
        </div>

        <!-- Queue list -->
        <div class="flex-1 min-h-0 overflow-y-auto divide-y divide-border">
          {#if items.length === 0}
            <div class="flex h-full items-center justify-center p-6 text-center text-xs text-muted-foreground">
              暂无待解析文档，请从上方添加本地文件。
            </div>
          {:else}
            {#each items as item (item.localId)}
              <div
                class="flex items-center gap-2 px-3 py-2 text-xs transition-colors cursor-pointer {selectedItem?.localId === item.localId
                  ? 'bg-primary/10'
                  : 'hover:bg-muted/40'}"
                onclick={() => (selectedLocalId = item.localId)}
                onkeydown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    selectedLocalId = item.localId;
                  }
                }}
                role="button"
                tabindex="0"
              >
                <FileText class="size-4 shrink-0 text-muted-foreground" />
                <div class="min-w-0 flex-1">
                  <p class="truncate font-medium text-foreground" title={item.file.name}>
                    {item.file.name}
                  </p>
                  <p class="text-[11px] text-muted-foreground mt-0.5">
                    {formatFileSize(item.file.size)}
                    {#if item.tier}
                      · {item.tier}
                    {/if}
                    {#if item.durationMs !== null}
                      · {formatDuration(item.durationMs, { precision: 1, subSecondMs: true })}
                    {/if}
                  </p>
                  {#if item.error}
                    <p class="text-[11px] text-red-500 truncate mt-0.5" title={item.error}>
                      {item.error}
                    </p>
                  {/if}
                </div>

                <span
                  class="shrink-0 inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium {statusBadgeClass(item.status)}"
                >
                  {#if item.status === "running" || item.status === "uploading"}
                    <LoaderCircle class="size-3 animate-spin" />
                  {/if}
                  {statusLabel(item.status)}
                </span>

                {#if !isParsing}
                  <Button
                    variant="ghost"
                    size="icon"
                    class="h-6 w-6 shrink-0 text-muted-foreground hover:text-destructive"
                    onclick={(e) => {
                      e.stopPropagation();
                      removeItem(item.localId);
                    }}
                    aria-label="移除文件"
                  >
                    <Trash2 class="size-3.5" />
                  </Button>
                {/if}
              </div>
            {/each}
          {/if}
        </div>
      </div>

      <!-- Right column: Result Preview -->
      <div class="lg:col-span-8 flex flex-col min-h-0 rounded-md border border-border bg-background overflow-hidden">
        {#if selectedItem && selectedItem.status === "completed"}
          <!-- Preview Header Toolbar -->
          <div class="shrink-0 flex flex-wrap items-center justify-between gap-2 border-b border-border px-3 py-2">
            <div class="min-w-0 flex-1">
              <p class="truncate text-sm font-medium text-foreground" title={selectedItem.file.name}>
                {selectedItem.file.name}
              </p>
            </div>

            <div class="flex flex-wrap items-center gap-1.5">
              <Button
                variant={viewMode === "rendered" ? "secondary" : "ghost"}
                size="sm"
                class="h-7 px-2 text-xs"
                onclick={() => (viewMode = "rendered")}
              >
                <Eye class="size-3.5 mr-1" />
                渲染预览
              </Button>
              <Button
                variant={viewMode === "raw" ? "secondary" : "ghost"}
                size="sm"
                class="h-7 px-2 text-xs"
                onclick={() => (viewMode = "raw")}
              >
                <Code class="size-3.5 mr-1" />
                Markdown 源码
              </Button>
              {#if selectedItem.markdown !== null}
                <Button
                  variant="outline"
                  size="sm"
                  class="h-7 px-2 text-xs"
                  onclick={() => handleCopy(selectedItem.localId, selectedItem.markdown ?? "")}
                >
                  {#if copiedKey === selectedItem.localId}
                    <Check class="size-3.5 mr-1 text-emerald-500" />
                    已复制
                  {:else}
                    <Copy class="size-3.5 mr-1" />
                    复制 MD
                  {/if}
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  class="h-7 px-2 text-xs"
                  onclick={() => downloadSingleMarkdown(selectedItem)}
                >
                  <Download class="size-3.5 mr-1" />
                  下载 .md
                </Button>
              {/if}
              {#if selectedItem.resultBlob}
                <Button
                  variant="outline"
                  size="sm"
                  class="h-7 px-2 text-xs"
                  onclick={() => downloadSingleZip(selectedItem)}
                >
                  <FolderArchive class="size-3.5 mr-1" />
                  下载 .zip
                </Button>
              {/if}
            </div>
          </div>

          <!-- Preview Body -->
          <div class="flex-1 min-h-0 overflow-y-auto p-4">
            {#if selectedItem.fetchingResult}
              <div class="flex h-full items-center justify-center text-sm text-muted-foreground">
                <LoaderCircle class="size-5 animate-spin mr-2" />
                正在加载解析产物...
              </div>
            {:else if viewMode === "raw"}
              <pre class="whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-foreground">{selectedItem.markdown ?? ""}</pre>
            {:else}
              <div class="prose prose-sm dark:prose-invert max-w-none [&_img]:max-h-96 [&_img]:rounded [&_table]:border-collapse [&_td]:border [&_td]:border-border [&_td]:px-2 [&_td]:py-1 [&_th]:border [&_th]:border-border [&_th]:bg-muted/50 [&_th]:px-2 [&_th]:py-1">
                {@html selectedItem.renderedHtml ?? ""}
              </div>
            {/if}
          </div>
        {:else if selectedItem && (selectedItem.status === "running" || selectedItem.status === "uploading" || selectedItem.status === "pending")}
          <div class="flex h-full flex-col items-center justify-center p-6 text-center text-muted-foreground">
            <LoaderCircle class="size-8 animate-spin text-primary mb-3" />
            <p class="text-sm font-medium text-foreground">
              {statusLabel(selectedItem.status)}：{selectedItem.file.name}
            </p>
            <p class="text-xs mt-1 font-mono">{formatElapsed(elapsedSec)}</p>
          </div>
        {:else if selectedItem && selectedItem.status === "failed"}
          <div class="flex h-full flex-col items-center justify-center p-6 text-center text-red-500">
            <X class="size-8 mb-2" />
            <p class="text-sm font-medium">解析失败：{selectedItem.file.name}</p>
            <p class="text-xs mt-1 max-w-md [overflow-wrap:anywhere]">{selectedItem.error ?? "未知错误"}</p>
          </div>
        {:else}
          <div class="flex h-full flex-col items-center justify-center p-6 text-center text-muted-foreground">
            <FileText class="size-10 opacity-40 mb-3" />
            <p class="text-sm font-medium text-foreground">MinerU 4 批量文档解析</p>
            <p class="text-xs mt-1 max-w-md">
              从左侧批量上传本地 PDF、扫描图片或 Office 文档，自动提取结构化 Markdown、LaTeX 公式、表格与插图，支持在线预览与一键打包下载。
            </p>
          </div>
        {/if}
      </div>
    </div>
  {/if}
</div>
