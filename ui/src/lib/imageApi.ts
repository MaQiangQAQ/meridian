import type { ImageGenerationRequest, ImageGenerationResponse } from "./types";
import { playgroundSessionHeaders } from "./playgroundSession";
import { apiUrl } from "./apiPath";

export async function generateImage(
  model: string,
  prompt: string,
  size: string,
  signal?: AbortSignal
): Promise<ImageGenerationResponse> {
  const request: ImageGenerationRequest = {
    model,
    prompt,
    n: 1,
    size,
  };

  const response = await fetch(apiUrl("/v1/images/generations"), {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      ...playgroundSessionHeaders,
    },
    body: JSON.stringify(request),
    signal,
  });

  if (!response.ok) {
    const errorText = await response.text();
    throw new Error(`图像 API 错误：${response.status} - ${errorText}`);
  }

  return response.json();
}
