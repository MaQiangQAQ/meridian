import { describe, expect, it } from "vitest";
import { createStoredZip, extractZipEntries } from "./zipUtil";

describe("zipUtil", () => {
  it("round-trips UTF-8 filenames and binary payloads in STORE mode", async () => {
    const enc = new TextEncoder();
    const blob = createStoredZip([
      { name: "论文一/markdown.md", data: enc.encode("# 标题\n\n公式：$E = mc^2$") },
      { name: "论文一/images/fig1.bin", data: new Uint8Array([1, 2, 3, 254, 255]) },
    ]);

    const entries = await extractZipEntries(await blob.arrayBuffer());
    expect(entries.size).toBe(2);
    expect(new TextDecoder().decode(entries.get("论文一/markdown.md"))).toBe(
      "# 标题\n\n公式：$E = mc^2$"
    );
    expect(Array.from(entries.get("论文一/images/fig1.bin") ?? [])).toEqual([1, 2, 3, 254, 255]);
  });

  it("rejects non-zip buffers cleanly", async () => {
    const buf = new TextEncoder().encode("not a zip archive").buffer;
    await expect(extractZipEntries(buf)).rejects.toThrow(/无效的 ZIP/);
  });
});
