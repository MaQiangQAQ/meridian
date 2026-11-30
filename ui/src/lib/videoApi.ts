import { playgroundSessionHeaders } from "./playgroundSession";
import { apiUrl } from "./apiPath";

export type VideoTask = "t2va" | "fl2va";

export interface VideoGenerationRequest {
  model: string;
  prompt: string;
  task: VideoTask;
  width: number;
  height: number;
  duration: number;
  fps: number;
  numInferenceSteps: number;
  flowShift: number;
  audioFlowShift: number;
  seed?: number;
  negativePrompt?: string;
  firstFrame?: File | null;
  lastFrame?: File | null;
}

export interface VideoGenerationResult {
  blob: Blob;
  contentType: string;
}

function upstreamUrl(model: string, subpath: string): string {
  return apiUrl(`/upstream/${encodeURIComponent(model)}${subpath}`);
}

async function parseErrorMessage(response: Response): Promise<string> {
  const rawText = await response.text();
  if (!rawText) return response.statusText || "未知错误";
  try {
    const parsed = JSON.parse(rawText) as { detail?: unknown; error?: { message?: string } | string };
    if (typeof parsed.detail === "string") return parsed.detail;
    if (Array.isArray(parsed.detail)) return JSON.stringify(parsed.detail);
    if (typeof parsed.error === "string") return parsed.error;
    if (parsed.error && typeof parsed.error === "object" && typeof parsed.error.message === "string") {
      return parsed.error.message;
    }
  } catch {
    // Response is plain text; return as-is.
  }
  return rawText;
}

/**
 * Trigger llama-swap model loading via the model's upstream /health endpoint
 * before posting the potentially long-running synchronous video generation call.
 */
export async function warmVideoModel(model: string, signal?: AbortSignal): Promise<void> {
  const response = await fetch(upstreamUrl(model, "/health"), {
    method: "GET",
    headers: playgroundSessionHeaders,
    signal,
  });

  if (!response.ok) {
    const msg = await parseErrorMessage(response);
    throw new Error(`模型启动错误：${response.status} - ${msg}`);
  }
}

/**
 * Build multipart/form-data payload compatible with vLLM-Omni /v1/videos/sync
 * (including MiniMax-H3 FL2VA t2va & fl2va tasks).
 *
 * Intentionally omits the `model` form field: llama-swap already routes by
 * `/upstream/<model>/...`, while vLLM-Omni rejects a `model` field that does
 * not match its internal weights directory name.
 */
export function buildVideoFormData(request: VideoGenerationRequest): FormData {
  const formData = new FormData();
  formData.append("prompt", request.prompt);
  formData.append("width", String(request.width));
  formData.append("height", String(request.height));
  formData.append("fps", String(request.fps));
  formData.append("num_inference_steps", String(request.numInferenceSteps));
  formData.append("flow_shift", String(request.flowShift));

  if (request.seed !== undefined && Number.isFinite(request.seed) && request.seed >= 0) {
    formData.append("seed", String(Math.trunc(request.seed)));
  }

  const trimmedNegative = request.negativePrompt?.trim();
  if (trimmedNegative) {
    formData.append("negative_prompt", trimmedNegative);
  }

  formData.append(
    "extra_params",
    JSON.stringify({
      task: request.task,
      duration: request.duration,
      audio_flow_shift: request.audioFlowShift,
    })
  );

  if (request.task === "fl2va") {
    if (!request.firstFrame) {
      throw new Error("图生视频 (fl2va) 需要上传首帧图片。");
    }
    if (request.lastFrame) {
      // vLLM-Omni forbids combining `input_reference` with `input_references`.
      formData.append("input_references", request.firstFrame);
      formData.append("input_references", request.lastFrame);
    } else {
      formData.append("input_reference", request.firstFrame);
    }
  }

  return formData;
}

export async function generateVideo(
  request: VideoGenerationRequest,
  signal?: AbortSignal
): Promise<VideoGenerationResult> {
  const formData = buildVideoFormData(request);

  const response = await fetch(upstreamUrl(request.model, "/v1/videos/sync"), {
    method: "POST",
    headers: playgroundSessionHeaders,
    body: formData,
    signal,
  });

  if (!response.ok) {
    const msg = await parseErrorMessage(response);
    throw new Error(`视频 API 错误：${response.status} - ${msg}`);
  }

  const blob = await response.blob();
  if (blob.size === 0) {
    throw new Error("视频 API 返回了空响应。");
  }

  const contentType = response.headers.get("content-type") || blob.type || "video/mp4";
  return { blob, contentType };
}
