import { describe, expect, it } from "vitest";
import { playerEpisodeInfo, playerVersionInfo } from "./versionsinfo";

describe("player version info", () => {
  it("returns null without versions", () => {
    expect(playerVersionInfo(null)).toBeNull();
    expect(playerVersionInfo({ versions: [] })).toBeNull();
  });

  it("matches current version by id or file basename", () => {
    const PLAYER = {
      kind: "folder",
      file: "/media/show/e02.mkv",
      versions: [
        { id: "v1", file: "/media/show/e01.mkv" },
        { id: "v2", file: "/media/show/e02.mkv", current: true },
      ],
    };
    const info = playerVersionInfo(PLAYER);
    expect(info?.idx).toBe(1);
    expect(info?.v.id).toBe("v2");

    const byFile = playerVersionInfo({
      id: "x",
      file: "/media/show/e01.mkv",
      versions: [
        { id: "a", file: "/other/e02.mkv" },
        { id: "b", file: "/media/show/e01.mkv" },
      ],
    });
    expect(byFile?.idx).toBe(1);
  });

  it("falls back to first version", () => {
    const info = playerVersionInfo({ id: "x", file: "/none", versions: [{ id: "a", file: "/a" }] });
    expect(info?.idx).toBe(0);
    expect(info?.v.id).toBe("a");
  });

  it("episode info only for episode mode", () => {
    const PLAYER = { episode_mode: true, versions: [{ id: "v1", file: "/a" }] };
    expect(playerEpisodeInfo(PLAYER)?.idx).toBe(0);
    expect(playerEpisodeInfo({ versions: [{ id: "v1" }] })).toBeNull();
  });
});
