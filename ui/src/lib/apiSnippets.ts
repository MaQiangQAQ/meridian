import type { Model } from "./types";
import { classifyModel } from "./modelClasses";

export type ModelApiKind = "chat" | "image" | "video" | "document" | "embedding" | "rerank" | "audio";

export interface ModelEndpointInfo {
  kind: ModelApiKind;
  kindLabel: string;
  unifiedBaseUrl: string;
  dedicatedBaseUrl: string;
  dedicatedRootUrl: string;
  endpointPath: string;
  apiKeyPlaceholder: string;
}

export function detectModelApiKind(model: Pick<Model, "id" | "name" | "capabilities" | "modalities">): ModelApiKind {
  const idLower = model.id.toLowerCase();
  if (idLower.includes("mineru") || model.modalities?.in?.includes("document") || model.modalities?.out?.includes("document")) {
    return "document";
  }
  const cls = classifyModel(model as Model);
  switch (cls) {
    case "image":
      return "image";
    case "video":
      return "video";
    case "document":
      return "document";
    case "embed":
      return "embedding";
    case "rerank":
      return "rerank";
    case "audio":
      return "audio";
    default:
      return "chat";
  }
}

const KIND_LABELS: Record<ModelApiKind, string> = {
  chat: "对话 / 推理（OpenAI 兼容）",
  image: "图像生成（OpenAI Images 兼容）",
  video: "视频生成（异步任务接口）",
  document: "文档解析（MinerU 专属接口）",
  embedding: "文本向量（OpenAI Embeddings 兼容）",
  rerank: "重排（Rerank 兼容）",
  audio: "语音（OpenAI Audio 兼容）",
};

export function getOriginBase(origin?: string): string {
  if (origin) return origin.replace(/\/+$/, "");
  if (typeof window !== "undefined" && window.location?.origin) {
    return window.location.origin.replace(/\/+$/, "");
  }
  return "https://gateway.example-tailnet.ts.net";
}

export function buildModelEndpointInfo(
  model: Pick<Model, "id" | "name" | "capabilities" | "modalities">,
  origin?: string,
): ModelEndpointInfo {
  const base = getOriginBase(origin);
  const kind = detectModelApiKind(model);
  const encodedId = encodeURIComponent(model.id);
  const dedicatedRootUrl = `${base}/upstream/${encodedId}/`;
  const dedicatedBaseUrl = kind === "document" ? dedicatedRootUrl : `${base}/upstream/${encodedId}/v1`;

  let endpointPath = "/v1/chat/completions";
  if (kind === "image") endpointPath = "/v1/images/generations";
  else if (kind === "video") endpointPath = "/v1/videos";
  else if (kind === "embedding") endpointPath = "/v1/embeddings";
  else if (kind === "rerank") endpointPath = "/v1/rerank";
  else if (kind === "audio") endpointPath = "/v1/audio/transcriptions";
  else if (kind === "document") endpointPath = `/upstream/${encodedId}/file_parse`;

  return {
    kind,
    kindLabel: KIND_LABELS[kind],
    unifiedBaseUrl: `${base}/v1`,
    dedicatedBaseUrl,
    dedicatedRootUrl,
    endpointPath,
    apiKeyPlaceholder: "sk-meridian-demo",
  };
}

export function buildSingleModelCurl(
  model: Pick<Model, "id" | "name" | "capabilities" | "modalities">,
  opts?: { origin?: string; useDedicated?: boolean },
): string {
  const info = buildModelEndpointInfo(model, opts?.origin);
  const useDedicated = opts?.useDedicated ?? false;
  const v1Base = useDedicated ? info.dedicatedBaseUrl : info.unifiedBaseUrl;

  if (info.kind === "document") {
    return `curl -X POST "${info.dedicatedRootUrl}file_parse" \\
  -F "files=@./sample.pdf" \\
  -F "return_md=true"`;
  }

  if (info.kind === "image") {
    return `curl "${v1Base}/images/generations" \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer ${info.apiKeyPlaceholder}" \\
  -d '{
    "model": "${model.id}",
    "prompt": "赛博朋克风格的未来大学图书馆，高清细节",
    "size": "1024x1024"
  }'`;
  }

  if (info.kind === "video") {
    return `curl "${v1Base}/videos" \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer ${info.apiKeyPlaceholder}" \\
  -d '{
    "model": "${model.id}",
    "prompt": "清晨阳光洒在图书馆玻璃幕墙上，航拍缓慢推进"
  }'`;
  }

  if (info.kind === "embedding") {
    return `curl "${v1Base}/embeddings" \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer ${info.apiKeyPlaceholder}" \\
  -d '{
    "model": "${model.id}",
    "input": "经纬智能计算实验室"
  }'`;
  }

  if (info.kind === "rerank") {
    return `curl "${v1Base}/rerank" \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer ${info.apiKeyPlaceholder}" \\
  -d '{
    "model": "${model.id}",
    "query": "大模型分布式推理加速",
    "documents": ["异构算力多节点协同推理", "关系型数据库索引设计"]
  }'`;
  }

  return `curl "${v1Base}/chat/completions" \\
  -H "Content-Type: application/json" \\
  -H "Authorization: Bearer ${info.apiKeyPlaceholder}" \\
  -d '{
    "model": "${model.id}",
    "messages": [
      {"role": "user", "content": "你好，请简要介绍一下你自己"}
    ],
    "temperature": 0.7
  }'`;
}

export function buildSingleModelPython(
  model: Pick<Model, "id" | "name" | "capabilities" | "modalities">,
  opts?: { origin?: string; useDedicated?: boolean },
): string {
  const info = buildModelEndpointInfo(model, opts?.origin);
  const useDedicated = opts?.useDedicated ?? false;
  const v1Base = useDedicated ? info.dedicatedBaseUrl : info.unifiedBaseUrl;

  if (info.kind === "document") {
    return `import requests

url = "${info.dedicatedRootUrl}file_parse"
with open("sample.pdf", "rb") as f:
    resp = requests.post(
        url,
        files={"files": ("sample.pdf", f, "application/pdf")},
        data={"return_md": "true"},
        timeout=300,
    )
resp.raise_for_status()
print(resp.json())`;
  }

  if (info.kind === "image") {
    return `from openai import OpenAI

client = OpenAI(
    base_url="${v1Base}",
    api_key="${info.apiKeyPlaceholder}",
)

resp = client.images.generate(
    model="${model.id}",
    prompt="赛博朋克风格的未来大学图书馆，高清细节",
    size="1024x1024",
)
print(resp.data[0].url or resp.data[0].b64_json[:80])`;
  }

  if (info.kind === "video") {
    return `import requests

resp = requests.post(
    "${v1Base}/videos",
    headers={"Authorization": "Bearer ${info.apiKeyPlaceholder}"},
    json={
        "model": "${model.id}",
        "prompt": "清晨阳光洒在图书馆玻璃幕墙上，航拍缓慢推进",
    },
    timeout=600,
)
resp.raise_for_status()
print(resp.json())`;
  }

  return `from openai import OpenAI

client = OpenAI(
    base_url="${v1Base}",
    api_key="${info.apiKeyPlaceholder}",
)

resp = client.chat.completions.create(
    model="${model.id}",
    messages=[
        {"role": "user", "content": "你好，请简要介绍一下你自己"}
    ],
    temperature=0.7,
)
print(resp.choices[0].message.content)`;
}

export function buildClientConfigText(
  model: Pick<Model, "id" | "name" | "capabilities" | "modalities">,
  origin?: string,
): string {
  const info = buildModelEndpointInfo(model, origin);
  if (info.kind === "document") {
    return [
      `服务地址 (Base URL): ${info.dedicatedRootUrl}`,
      `解析接口 (POST):     ${info.dedicatedRootUrl}file_parse`,
      `模型标识 (Model ID): ${model.id}`,
      `说明: MinerU 为文档解析专用服务，可直接通过演练场「文档解析」标签或上述 HTTP 接口调用。`,
    ].join("\n");
  }
  return [
    `统一入口 (推荐多模型并发): ${info.unifiedBaseUrl}`,
    `单模型专属入口 (锁定本模型): ${info.dedicatedBaseUrl}`,
    `模型名称 (Model ID):       ${model.id}`,
    `API Key:                   ${info.apiKeyPlaceholder}（任意非空字符串）`,
    ``,
    `适用于 Cherry Studio / Chatbox / OpenWebUI / Dify / Cline / Cursor 等所有 OpenAI 兼容客户端。`,
  ].join("\n");
}

export function buildMultiModelPythonSnippet(
  selectedModels: Pick<Model, "id" | "name" | "capabilities" | "modalities">[],
  origin?: string,
): string {
  const base = getOriginBase(origin);
  const chatModels = selectedModels.filter((m) => detectModelApiKind(m) === "chat");
  const otherModels = selectedModels.filter((m) => detectModelApiKind(m) !== "chat");

  const lines: string[] = [
    `import asyncio`,
    `from openai import AsyncOpenAI`,
    ``,
    `# 所有模型共享同一个统一 /v1 入口，按 model 字段并发路由，互不干扰`,
    `client = AsyncOpenAI(`,
    `    base_url="${base}/v1",`,
    `    api_key="sk-meridian-demo",`,
    `)`,
    ``,
  ];

  if (chatModels.length > 0) {
    lines.push(
      `async def ask_chat(model_id: str, prompt: str):`,
      `    resp = await client.chat.completions.create(`,
      `        model=model_id,`,
      `        messages=[{"role": "user", "content": prompt}],`,
      `    )`,
      `    return model_id, resp.choices[0].message.content`,
      ``,
    );
  }

  if (otherModels.some((m) => detectModelApiKind(m) === "image")) {
    lines.push(
      `async def gen_image(model_id: str, prompt: str):`,
      `    resp = await client.images.generate(model=model_id, prompt=prompt, size="1024x1024")`,
      `    return model_id, f"image_ready ({len(resp.data)} items)"`,
      ``,
    );
  }

  lines.push(`async def main():`, `    tasks = [`);
  for (const m of selectedModels) {
    const kind = detectModelApiKind(m);
    if (kind === "chat") {
      lines.push(`        ask_chat("${m.id}", "用一句话概括你的核心优势"),`);
    } else if (kind === "image") {
      lines.push(`        gen_image("${m.id}", "极简几何风格的科技海报"),`);
    } else if (kind === "document") {
      lines.push(`        # 文档解析 (${m.id}) 可并发 POST ${base}/upstream/${encodeURIComponent(m.id)}/file_parse`);
    } else if (kind === "video") {
      lines.push(`        # 视频生成 (${m.id}) 可并发 POST ${base}/v1/videos`);
    }
  }
  lines.push(
    `    ]`,
    `    results = await asyncio.gather(*tasks)`,
    `    for model_id, output in results:`,
    `        print(f"=== {model_id} ===\\n{output}\\n")`,
    ``,
    `if __name__ == "__main__":`,
    `    asyncio.run(main())`,
  );

  return lines.join("\n");
}

export function buildMultiModelCurlSnippet(
  selectedModels: Pick<Model, "id" | "name" | "capabilities" | "modalities">[],
  origin?: string,
): string {
  const base = getOriginBase(origin);
  const blocks = selectedModels.map((m) => {
    const kind = detectModelApiKind(m);
    if (kind === "document") {
      return `# ${m.id}（文档解析，后台并发）\ncurl -sS -X POST "${base}/upstream/${encodeURIComponent(m.id)}/file_parse" -F "files=@./sample.pdf" -F "return_md=true" &`;
    }
    if (kind === "image") {
      return `# ${m.id}（生图，后台并发）\ncurl -sS "${base}/v1/images/generations" -H "Content-Type: application/json" -H "Authorization: Bearer sk-meridian-demo" -d '{"model":"${m.id}","prompt":"极简科技海报","size":"1024x1024"}' &`;
    }
    if (kind === "video") {
      return `# ${m.id}（视频生成，后台并发）\ncurl -sS "${base}/v1/videos" -H "Content-Type: application/json" -H "Authorization: Bearer sk-meridian-demo" -d '{"model":"${m.id}","prompt":"清晨校园航拍"}' &`;
    }
    return `# ${m.id}（对话，后台并发）\ncurl -sS "${base}/v1/chat/completions" -H "Content-Type: application/json" -H "Authorization: Bearer sk-meridian-demo" -d '{"model":"${m.id}","messages":[{"role":"user","content":"你好"}]}' &`;
  });
  return `${blocks.join("\n\n")}\n\nwait\necho "全部并发请求完成"`;
}
