import { playgroundSessionHeaders } from "./playgroundSession";
import { apiUrl } from "./apiPath";

export type DocumentTier = "auto" | "standard" | "basic" | "flash";
export type DocumentOcrMode = "auto" | "txt" | "ocr";
export type DocumentOutputFormat = "default" | "docx" | "html" | "latex";
export type DocumentFileStatus =
  | "waiting-file"
  | "pending"
  | "running"
  | "completed"
  | "failed"
  | "canceled";
export type DocumentTaskStatus =
  | "waiting-file"
  | "pending"
  | "running"
  | "completed"
  | "partial"
  | "failed"
  | "canceled";

export interface DocumentErrorDetail {
  code?: string;
  message: string;
  param?: string | null;
}

export interface DocumentCreateOptions {
  tier: DocumentTier;
  ocrMode: DocumentOcrMode;
  pageRange?: string;
  outputFormats: DocumentOutputFormat[];
}

export interface CreatedTaskFile {
  file_id: string;
  file_name: string;
  status: DocumentFileStatus;
}

export interface CreateDocumentTaskResponse {
  task_id: string;
  status: DocumentTaskStatus;
  files: CreatedTaskFile[];
}

export interface DocumentFileParseInfo {
  tier: string;
  duration_ms?: number | null;
  parser_version?: string | null;
}

export interface DocumentTaskFileDetail {
  file_id: string;
  file_name: string;
  bytes?: number | null;
  status: DocumentFileStatus;
  parse?: DocumentFileParseInfo | null;
  error?: DocumentErrorDetail | null;
  result_url?: string | null;
}

export interface DocumentTaskDetailResponse {
  task_id: string;
  status: DocumentTaskStatus;
  output_formats: DocumentOutputFormat[];
  progress: {
    completed: number;
    failed: number;
    total: number;
  };
  files: DocumentTaskFileDetail[];
  error?: DocumentErrorDetail | null;
}

export const SUPPORTED_DOCUMENT_EXTENSIONS = [
  ".pdf",
  ".png",
  ".jpg",
  ".jpeg",
  ".webp",
  ".gif",
  ".bmp",
  ".tiff",
  ".jp2",
  ".doc",
  ".docx",
  ".ppt",
  ".pptx",
  ".xls",
  ".xlsx",
  ".rtf",
  ".odt",
  ".ods",
  ".odp",
  ".epub",
  ".ofd",
  ".html",
  ".htm",
  ".mhtml",
  ".mht",
  ".csv",
  ".tsv",
];

function upstreamUrl(model: string, subpath: string): string {
  return apiUrl(`/upstream/${encodeURIComponent(model)}${subpath}`);
}

async function parseErrorMessage(response: Response): Promise<string> {
  const rawText = await response.text();
  if (!rawText) return response.statusText || "未知错误";
  try {
    const parsed = JSON.parse(rawText) as {
      detail?: unknown;
      error?: { message?: string; code?: string } | string;
    };
    if (typeof parsed.detail === "string") return parsed.detail;
    if (Array.isArray(parsed.detail)) return JSON.stringify(parsed.detail);
    if (typeof parsed.error === "string") return parsed.error;
    if (parsed.error && typeof parsed.error === "object" && typeof parsed.error.message === "string") {
      return parsed.error.message;
    }
  } catch {
    // Plain text fallback
  }
  return rawText;
}

/**
 * Trigger llama-swap on-demand loading of MinerU 4 via its /v1/health endpoint.
 */
export async function warmDocumentService(model: string, signal?: AbortSignal): Promise<void> {
  const response = await fetch(upstreamUrl(model, "/v1/health"), {
    method: "GET",
    headers: playgroundSessionHeaders,
    signal,
  });

  if (!response.ok) {
    const msg = await parseErrorMessage(response);
    throw new Error(`文档解析服务启动失败：${response.status} - ${msg}`);
  }
}

/**
 * Build the JSON payload for MinerU 4.2 POST /v1/tasks.
 */
export function buildCreateTaskPayload(
  files: readonly Pick<File, "name" | "size">[],
  options: DocumentCreateOptions
): Record<string, unknown> {
  if (files.length === 0) {
    throw new Error("请至少选择一个待解析文件。");
  }
  if (files.length > 100) {
    throw new Error("单次批量任务最多支持 100 个文件。");
  }

  const formats: DocumentOutputFormat[] =
    options.outputFormats.length > 0 ? [...options.outputFormats] : ["default"];

  const payload: Record<string, unknown> = {
    ocr_mode: options.ocrMode,
    output_formats: formats,
    files: files.map((file) => {
      if (file.size <= 0) {
        throw new Error(`文件为空，无法解析：${file.name}`);
      }
      return {
        file_name: file.name,
        bytes: file.size,
      };
    }),
  };

  if (options.tier !== "auto") {
    payload.tier = options.tier;
  }

  const trimmedPageRange = options.pageRange?.trim();
  if (trimmedPageRange) {
    payload.page_range = trimmedPageRange;
  }

  return payload;
}

export async function createDocumentTask(
  model: string,
  files: readonly File[],
  options: DocumentCreateOptions,
  signal?: AbortSignal
): Promise<CreateDocumentTaskResponse> {
  const payload = buildCreateTaskPayload(files, options);
  const response = await fetch(upstreamUrl(model, "/v1/tasks"), {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      ...playgroundSessionHeaders,
    },
    body: JSON.stringify(payload),
    signal,
  });

  if (!response.ok) {
    const msg = await parseErrorMessage(response);
    throw new Error(`创建解析任务失败：${response.status} - ${msg}`);
  }

  return response.json();
}

export async function uploadDocumentFile(
  model: string,
  taskId: string,
  fileId: string,
  file: File,
  signal?: AbortSignal
): Promise<void> {
  const path = `/v1/tasks/${encodeURIComponent(taskId)}/uploads/${encodeURIComponent(fileId)}`;
  const response = await fetch(upstreamUrl(model, path), {
    method: "PUT",
    headers: {
      "Content-Type": file.type || "application/octet-stream",
      ...playgroundSessionHeaders,
    },
    body: file,
    signal,
  });

  if (!response.ok) {
    const msg = await parseErrorMessage(response);
    throw new Error(`上传文件失败（${file.name}）：${response.status} - ${msg}`);
  }
}

export async function getDocumentTask(
  model: string,
  taskId: string,
  signal?: AbortSignal
): Promise<DocumentTaskDetailResponse> {
  const path = `/v1/tasks/${encodeURIComponent(taskId)}`;
  const response = await fetch(upstreamUrl(model, path), {
    method: "GET",
    headers: playgroundSessionHeaders,
    signal,
  });

  if (!response.ok) {
    const msg = await parseErrorMessage(response);
    throw new Error(`查询解析进度失败：${response.status} - ${msg}`);
  }

  return response.json();
}

export async function cancelDocumentTask(model: string, taskId: string): Promise<void> {
  const path = `/v1/tasks/${encodeURIComponent(taskId)}/cancel`;
  await fetch(upstreamUrl(model, path), {
    method: "POST",
    headers: playgroundSessionHeaders,
  }).catch(() => {
    // Best-effort cancel
  });
}

export async function downloadDocumentResult(
  model: string,
  fileId: string,
  signal?: AbortSignal
): Promise<{ blob: Blob; contentType: string }> {
  const path = `/v1/files/${encodeURIComponent(fileId)}/content`;
  const response = await fetch(upstreamUrl(model, path), {
    method: "GET",
    headers: playgroundSessionHeaders,
    signal,
  });

  if (!response.ok) {
    const msg = await parseErrorMessage(response);
    throw new Error(`下载解析产物失败：${response.status} - ${msg}`);
  }

  const blob = await response.blob();
  const contentType = response.headers.get("content-type") || blob.type || "application/zip";
  return { blob, contentType };
}

export function isTerminalTaskStatus(status: DocumentTaskStatus): boolean {
  return (
    status === "completed" ||
    status === "partial" ||
    status === "failed" ||
    status === "canceled"
  );
}
