import type { PhaseStats } from "./types";

/** The phases a stats line can describe. */
export type PhaseKind = "prompt" | "reasoning" | "response" | "generation";

export type PhaseMetric = "tokens" | "time" | "speed" | "perToken";

export const PHASE_LABEL: Record<PhaseKind, string> = {
  prompt: "输入",
  reasoning: "思考",
  response: "回答",
  generation: "生成",
};

/** One-line description of a phase, for its row label. */
export const PHASE_TOOLTIP: Record<PhaseKind, string> = {
  prompt: "提示词处理：模型在开始生成前读取本轮发送的全部内容。",
  reasoning: "思考：模型在正式开始回答前产生的推理过程。",
  response: "回答：思考过程之后展示给用户的可见回复内容。",
  generation: "生成：模型在本轮中产出的全部内容（包含思考与回答）。",
};

const SPLIT_NOTE =
  " ~ 估算值：后端仅上报总生成量，此处按流式分片拆分思考与回答，以首个回答 Token 作为分界。";
const CHUNK_NOTE = " ~ 在后端返回准确计数前，依据流式分片数量进行估算。";
const BROWSER_NOTE = " ~ 由浏览器端计时测得，非后端直接上报。";

/** Tooltip for one value of a phase, explaining what it measures and how. */
export function phaseValueTooltip(kind: PhaseKind, metric: PhaseMetric, phase: PhaseStats): string {
  const approxSpeed = phase.approxTokens || phase.approxTimings;
  switch (metric) {
    case "tokens":
      switch (kind) {
        case "prompt":
          return "输入 Token：本轮发送给模型的全部内容（含系统提示词、历史记录及当前消息），包含复用缓存的 Token。";
        case "reasoning":
          return "思考 Token：模型在正式输出回答前产生的推理过程 Token 数量。" + (phase.approxTokens ? SPLIT_NOTE : "");
        case "response":
          return "回答 Token：思考过程之后输出给用户的可见回复 Token 数量。" + (phase.approxTokens ? SPLIT_NOTE : "");
        case "generation":
          return "生成 Token：模型在本轮产出的总 Token 数量（包含思考与回答）。" + (phase.approxTokens ? CHUNK_NOTE : "");
      }
      break;
    case "time":
      switch (kind) {
        case "prompt":
          return phase.approxTimings
            ? "首字延迟（TTFT），由浏览器端测得：包含请求排队、模型加载与提示词处理耗时。"
            : "预填充耗时：后端处理本轮中未命中缓存的提示词 Token 所花费的时间。";
        case "reasoning":
          return "思考耗时：从首个思考 Token 出现到首个回答 Token 出现的时间间隔。" + (phase.approxTimings ? BROWSER_NOTE : "");
        case "response":
          return "回答耗时：从首个回答 Token 出现到最后一个回答 Token 结束的时间间隔。" + (phase.approxTimings ? BROWSER_NOTE : "");
        case "generation":
          return phase.approxTimings
            ? "生成耗时：从首个流式 Token 到最后一个流式 Token 的总耗时，由浏览器端测得。"
            : "生成耗时：后端生成全部 Token（包含思考与回答过程）所花费的总时间。";
      }
      break;
    case "speed":
      switch (kind) {
        case "prompt":
          return (
            "预填充速度：每秒处理的提示词 Token 数，仅计入未命中缓存的 Token。" +
            (phase.approxTimings ? " ~ 基于浏览器端测得的首字延迟计算。" : "")
          );
        case "reasoning":
          return "思考速度：模型在推理阶段每秒生成的思考 Token 数量。" + (approxSpeed ? " ~ 基于估算值推算得出。" : "");
        case "response":
          return "回答速度：模型在正式回复阶段每秒生成的回答 Token 数量。" + (approxSpeed ? " ~ 基于估算值推算得出。" : "");
        case "generation":
          return "生成速度：整轮对话中模型每秒生成的平均 Token 数量。" + (approxSpeed ? " ~ 基于估算值推算得出。" : "");
      }
      break;
    case "perToken":
      return kind === "prompt"
        ? "处理单个未命中缓存的提示词 Token 所花费的平均时间。"
        : "生成单个 Token 所需的平均时间，即生成速度的倒数。";
  }
  return "";
}

/** Tooltips for the details under the stats table. */
export const DETAIL_TOOLTIP = {
  cached:
    "命中后端 KV 缓存的输入 Token，无需重复预填充。括号内为缓存占完整输入的比例。",
  draft:
    "投机解码 / MTP：草稿模型提议的 Token 数、主模型接受的数量及接受率。接受率越高，加速效果越显著。",
  firstToken:
    "从发送请求到收到首个流式 Token 的耗时（由浏览器端测得），包含排队、模型加载与提示词处理。",
  wall: "从发送请求到收到最后一个流式 Token 的总耗时（由浏览器端测得）。",
  context:
    "本轮对话占用的模型上下文窗口比例：输入与生成 Token 之和除以模型上下文长度。",
  stop: "生成终止原因：模型正常结束回复、达到 max_tokens 上限、触发工具调用，或由用户手动取消。",
  waiting: "正在等待首字输出：请求已发送，模型尚未返回任何内容。",
  columnTokens: "Token 数量。带有 ~ 标记表示估算值，悬停可查看估算方式。",
  columnTime: "各阶段所花费的时间。",
  columnSpeed: "各阶段每秒处理的 Token 速度。",
  columnPerToken: "各阶段处理单个 Token 的平均耗时。",
} as const;
