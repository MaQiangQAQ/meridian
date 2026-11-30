import { writable, derived } from "svelte/store";

const chatStreaming = writable(false);
const imageGenerating = writable(false);
const videoGenerating = writable(false);
const documentParsing = writable(false);
const speechGenerating = writable(false);
const audioTranscribing = writable(false);
const realtimeConnected = writable(false);
const rerankLoading = writable(false);

/**
 * The Docs Agent's flag. It is not part of playgroundActivity: Help is its own
 * page, so its sidebar link is the one that should show the work.
 */
export const docsAgentStreaming = writable(false);

export const playgroundActivity = derived(
  [
    chatStreaming,
    imageGenerating,
    videoGenerating,
    documentParsing,
    speechGenerating,
    audioTranscribing,
    realtimeConnected,
    rerankLoading,
  ],
  ([$chat, $image, $video, $doc, $speech, $audio, $realtime, $rerank]) =>
    $chat || $image || $video || $doc || $speech || $audio || $realtime || $rerank
);

export const playgroundStores = {
  chatStreaming,
  imageGenerating,
  videoGenerating,
  documentParsing,
  speechGenerating,
  audioTranscribing,
  realtimeConnected,
  rerankLoading,
};
