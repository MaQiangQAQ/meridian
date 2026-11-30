import { describe, expect, it } from "vitest";
import { buildCreateTaskPayload, isTerminalTaskStatus } from "./documentApi";

describe("buildCreateTaskPayload", () => {
  it("omits tier when auto and includes file metadata", () => {
    const payload = buildCreateTaskPayload(
      [
        { name: "paper1.pdf", size: 12345 },
        { name: "scan.png", size: 6789 },
      ],
      {
        tier: "auto",
        ocrMode: "auto",
        pageRange: "   ",
        outputFormats: ["default"],
      }
    );

    expect(payload).toEqual({
      ocr_mode: "auto",
      output_formats: ["default"],
      files: [
        { file_name: "paper1.pdf", bytes: 12345 },
        { file_name: "scan.png", bytes: 6789 },
      ],
    });
  });

  it("includes explicit tier, page_range, and extra output formats", () => {
    const payload = buildCreateTaskPayload([{ name: "report.pdf", size: 50000 }], {
      tier: "standard",
      ocrMode: "ocr",
      pageRange: "1-5,8",
      outputFormats: ["default", "docx", "latex"],
    });

    expect(payload).toEqual({
      tier: "standard",
      ocr_mode: "ocr",
      page_range: "1-5,8",
      output_formats: ["default", "docx", "latex"],
      files: [{ file_name: "report.pdf", bytes: 50000 }],
    });
  });

  it("rejects empty file lists and zero-byte files", () => {
    expect(() =>
      buildCreateTaskPayload([], {
        tier: "auto",
        ocrMode: "auto",
        outputFormats: ["default"],
      })
    ).toThrow(/至少选择一个/);

    expect(() =>
      buildCreateTaskPayload([{ name: "empty.pdf", size: 0 }], {
        tier: "auto",
        ocrMode: "auto",
        outputFormats: ["default"],
      })
    ).toThrow(/文件为空/);
  });

  it("recognizes terminal task statuses", () => {
    expect(isTerminalTaskStatus("running")).toBe(false);
    expect(isTerminalTaskStatus("waiting-file")).toBe(false);
    expect(isTerminalTaskStatus("completed")).toBe(true);
    expect(isTerminalTaskStatus("partial")).toBe(true);
    expect(isTerminalTaskStatus("failed")).toBe(true);
    expect(isTerminalTaskStatus("canceled")).toBe(true);
  });
});
