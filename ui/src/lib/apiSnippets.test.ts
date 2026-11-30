import { describe, it, expect } from "vitest";
import {
  buildModelEndpointInfo,
  buildSingleModelCurl,
  buildSingleModelPython,
  buildMultiModelPythonSnippet,
  detectModelApiKind,
} from "./apiSnippets";

describe("apiSnippets", () => {
  const origin = "https://gateway.example-tailnet.ts.net";

  it("builds unified and dedicated URLs for chat models", () => {
    const model = {
      id: "demo-chat-large",
      name: "Flagship Chat LLM · [alpha+beta]",
      modalities: { in: ["text", "image"], out: ["text"] },
    };
    const info = buildModelEndpointInfo(model, origin);
    expect(info.kind).toBe("chat");
    expect(info.unifiedBaseUrl).toBe(`${origin}/v1`);
    expect(info.dedicatedBaseUrl).toBe(`${origin}/upstream/demo-chat-large/v1`);
    expect(buildSingleModelCurl(model, { origin })).toContain(`"model": "demo-chat-large"`);
    expect(buildSingleModelPython(model, { origin, useDedicated: true })).toContain(
      `base_url="${origin}/upstream/demo-chat-large/v1"`,
    );
  });

  it("detects document model and uses dedicated file_parse endpoint", () => {
    const model = {
      id: "demo-doc-ocr",
      name: "Document OCR · [gamma]",
      modalities: { in: ["document", "image"], out: ["document"] },
    };
    expect(detectModelApiKind(model)).toBe("document");
    const info = buildModelEndpointInfo(model, origin);
    expect(info.dedicatedBaseUrl).toBe(`${origin}/upstream/demo-doc-ocr/`);
    expect(buildSingleModelCurl(model, { origin })).toContain(`${origin}/upstream/demo-doc-ocr/file_parse`);
  });

  it("generates asyncio multi-model script for concurrent models", () => {
    const code = buildMultiModelPythonSnippet(
      [
        { id: "demo-chat-fast", name: "Fast Chat · [alpha]" },
        { id: "demo-chat-large", name: "Flagship Chat · [alpha+beta]" },
      ],
      origin,
    );
    expect(code).toContain("AsyncOpenAI");
    expect(code).toContain(`ask_chat("demo-chat-fast"`);
    expect(code).toContain(`ask_chat("demo-chat-large"`);
    expect(code).toContain("asyncio.gather");
  });
});
