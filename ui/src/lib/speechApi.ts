import type { SpeechGenerationRequest } from "./types";
import { playgroundSessionHeaders } from "./playgroundSession";
import { apiUrl } from "./apiPath";

export async function generateSpeech(
  model: string,
  input: string,
  voice: string,
  signal?: AbortSignal
): Promise<Blob> {
  const request: SpeechGenerationRequest = {
    model,
    input,
    voice,
  };

  const response = await fetch(apiUrl("/v1/audio/speech"), {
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
    throw new Error(`语音合成 API 错误：${response.status} - ${errorText}`);
  }

  return response.blob();
}
