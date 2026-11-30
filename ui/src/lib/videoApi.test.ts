import { describe, expect, it } from "vitest";
import { buildVideoFormData, type VideoGenerationRequest } from "./videoApi";

function baseRequest(overrides: Partial<VideoGenerationRequest> = {}): VideoGenerationRequest {
  return {
    model: "minimax-h3-2x",
    prompt: "A red panda drinking tea in a bamboo forest",
    task: "t2va",
    width: 960,
    height: 576,
    duration: 2,
    fps: 24,
    numInferenceSteps: 30,
    flowShift: 12,
    audioFlowShift: 3,
    ...overrides,
  };
}

describe("buildVideoFormData", () => {
  it("builds t2va payload without model or image fields", () => {
    const first = new File(["img"], "first.png", { type: "image/png" });
    const form = buildVideoFormData(
      baseRequest({
        task: "t2va",
        seed: -1,
        negativePrompt: "   ",
        firstFrame: first,
      })
    );

    expect(form.has("model")).toBe(false);
    expect(form.get("prompt")).toBe("A red panda drinking tea in a bamboo forest");
    expect(form.get("width")).toBe("960");
    expect(form.get("height")).toBe("576");
    expect(form.get("fps")).toBe("24");
    expect(form.get("num_inference_steps")).toBe("30");
    expect(form.get("flow_shift")).toBe("12");
    expect(form.has("seed")).toBe(false);
    expect(form.has("negative_prompt")).toBe(false);
    expect(form.has("input_reference")).toBe(false);
    expect(form.has("input_references")).toBe(false);
    expect(JSON.parse(String(form.get("extra_params")))).toEqual({
      task: "t2va",
      duration: 2,
      audio_flow_shift: 3,
    });
  });

  it("includes seed and negative_prompt when provided", () => {
    const form = buildVideoFormData(
      baseRequest({
        seed: 42,
        negativePrompt: "blurry, low quality",
      })
    );

    expect(form.get("seed")).toBe("42");
    expect(form.get("negative_prompt")).toBe("blurry, low quality");
  });

  it("uses input_reference for fl2va with a single first frame", () => {
    const first = new File(["img1"], "first.png", { type: "image/png" });
    const form = buildVideoFormData(
      baseRequest({
        task: "fl2va",
        firstFrame: first,
      })
    );

    expect(form.get("input_reference")).toBe(first);
    expect(form.getAll("input_references")).toEqual([]);
    expect(JSON.parse(String(form.get("extra_params"))).task).toBe("fl2va");
  });

  it("uses input_references exclusively for fl2va with first and last frames", () => {
    const first = new File(["img1"], "first.png", { type: "image/png" });
    const last = new File(["img2"], "last.png", { type: "image/png" });
    const form = buildVideoFormData(
      baseRequest({
        task: "fl2va",
        firstFrame: first,
        lastFrame: last,
      })
    );

    expect(form.has("input_reference")).toBe(false);
    expect(form.getAll("input_references")).toEqual([first, last]);
  });

  it("rejects fl2va without a first frame", () => {
    expect(() => buildVideoFormData(baseRequest({ task: "fl2va", firstFrame: null }))).toThrow(
      /需要上传首帧图片/
    );
  });
});
