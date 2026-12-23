import { describe, expect, it } from "vitest";
import { esc, fmtBytes, fmtDur, fmtNum, fmtTime } from "./format";

describe("format helpers", () => {
  it("esc escapes html metacharacters", () => {
    expect(esc(`<a href="x">&'`)).toBe("&lt;a href=&quot;x&quot;&gt;&amp;&#39;");
    expect(esc(null)).toBe("");
  });

  it("fmtDur handles seconds and minutes", () => {
    expect(fmtDur(null)).toBe("");
    expect(fmtDur(12.34)).toBe("12.3s");
    expect(fmtDur(125)).toBe("2.1m");
  });

  it("fmtBytes scales and handles null", () => {
    expect(fmtBytes(null)).toBe("—");
    expect(fmtBytes(512)).toBe("512 B");
    expect(fmtBytes(1536)).toBe("1.5 KB");
    expect(fmtBytes(1024 * 1024 * 1024)).toBe("1.0 GB");
  });

  it("fmtNum formats numbers and null", () => {
    expect(fmtNum(null)).toBe("—");
    expect(fmtNum(1234567)).toBe("1,234,567");
    expect(fmtNum("42")).toBe("42");
  });

  it("fmtTime trims iso timestamps", () => {
    expect(fmtTime("2026-12-23T18:30:00Z")).toBe("12-23 18:30:00");
    expect(fmtTime("")).toBe("");
  });
});
