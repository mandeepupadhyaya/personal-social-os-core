import { afterEach, expect, spyOn, test } from "bun:test";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import {
  publishedStableReleaseTag,
  selectLatestReachableStableTag,
  selectPublishedStableRelease,
} from "./published-release-tag.mjs";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

let spawnSpy;

afterEach(() => {
  spawnSpy?.mockRestore();
  spawnSpy = undefined;
});

function spawnResult({ exitCode = 0, stdout = "", stderr = "" }) {
  return {
    exitCode,
    stdout: Buffer.from(stdout),
    stderr: Buffer.from(stderr),
  };
}

test("selectPublishedStableRelease picks the newest non-draft stable release", () => {
  const pages = [
    [
      {
        tag_name: "v9.2.0-rc.1",
        draft: false,
        prerelease: true,
        published_at: "2026-12-20T00:00:00Z",
      },
      {
        tag_name: "v9.1.1",
        draft: false,
        prerelease: false,
        published_at: "2026-12-10T00:00:00Z",
      },
      {
        tag_name: "v9.2.0",
        draft: true,
        prerelease: false,
        published_at: "2026-12-25T00:00:00Z",
      },
    ],
    [
      {
        tag_name: "v9.1.0",
        draft: false,
        prerelease: false,
        published_at: "2026-12-01T00:00:00Z",
      },
    ],
  ];
  expect(selectPublishedStableRelease(pages)).toBe("v9.1.1");
  expect(selectPublishedStableRelease(pages, "v9.1.1")).toBe("v9.1.0");
  expect(selectPublishedStableRelease([[]])).toBeUndefined();
});

test("selectLatestReachableStableTag ignores prereleases, non-semver tags, and excludeTag", () => {
  const tags = [
    "v9.2.0-beta.1",
    "nightly-2026-12-30",
    "v9.1.1",
    "v9.1.10",
    "v9.0.9",
    "v10.0.0-rc.1",
    "",
  ];
  expect(selectLatestReachableStableTag(tags)).toBe("v9.1.10");
  expect(selectLatestReachableStableTag(tags, "v9.1.10")).toBe("v9.1.1");
  expect(selectLatestReachableStableTag(["v9.2.0-beta.1", "custom-tag"])).toBeUndefined();
});

test("publishedStableReleaseTag throws on GitHub API failure even when fallback is enabled", () => {
  spawnSpy = spyOn(Bun, "spawnSync").mockImplementation((cmd) => {
    if (cmd[0] === "gh") return spawnResult({ exitCode: 1, stderr: "HTTP 502 Bad Gateway" });
    throw new Error(`unexpected fallback command: ${cmd.join(" ")}`);
  });

  expect(() => publishedStableReleaseTag()).toThrow(
    "could not list GitHub releases: HTTP 502 Bad Gateway",
  );
  expect(() => publishedStableReleaseTag({ fallbackToTag: true })).toThrow(
    "could not list GitHub releases: HTTP 502 Bad Gateway",
  );
  expect(spawnSpy).toHaveBeenCalledTimes(2);
});

test("publishedStableReleaseTag fails closed by default when no published stable release exists", () => {
  const calls = [];
  spawnSpy = spyOn(Bun, "spawnSync").mockImplementation((cmd) => {
    calls.push(cmd);
    if (cmd[0] === "gh") return spawnResult({ stdout: JSON.stringify([[]]) });
    throw new Error(`unexpected command: ${cmd.join(" ")}`);
  });

  expect(() => publishedStableReleaseTag()).toThrow("no published stable GitHub release found");
  expect(calls).toHaveLength(1);
  expect(calls[0][0]).toBe("gh");
});

test("publishedStableReleaseTag throws when explicit fallback finds no reachable stable tags", () => {
  spawnSpy = spyOn(Bun, "spawnSync").mockImplementation((cmd) => {
    if (cmd[0] === "gh") return spawnResult({ stdout: JSON.stringify([[]]) });
    if (cmd[0] === "git") return spawnResult({ stdout: "v9.2.0-rc.1\ncustom-tag\n" });
    throw new Error(`unexpected command: ${cmd.join(" ")}`);
  });

  expect(() => publishedStableReleaseTag({ fallbackToTag: true })).toThrow(
    "no published stable GitHub release or reachable stable git tag found",
  );
  expect(spawnSpy).toHaveBeenCalledTimes(2);
});

test("publishedStableReleaseTag returns the latest reachable stable tag only on explicit fallback", () => {
  const calls = [];
  spawnSpy = spyOn(Bun, "spawnSync").mockImplementation((cmd) => {
    calls.push(cmd[0]);
    if (cmd[0] === "gh") return spawnResult({ stdout: JSON.stringify([[]]) });
    if (cmd[0] === "git") {
      return spawnResult({ stdout: "v9.2.0-beta.1\nv9.1.10\nv9.1.1\ncustom\n" });
    }
    throw new Error(`unexpected command: ${cmd.join(" ")}`);
  });

  expect(publishedStableReleaseTag({ fallbackToTag: true })).toBe("v9.1.10");
  expect(publishedStableReleaseTag({ fallbackToTag: true, excludeTag: "v9.1.10" })).toBe("v9.1.1");
  expect(calls).toEqual(["gh", "git", "gh", "git"]);
});

test("publishedStableReleaseTag prefers a published stable release over git tags", () => {
  const calls = [];
  spawnSpy = spyOn(Bun, "spawnSync").mockImplementation((cmd) => {
    calls.push(cmd[0]);
    if (cmd[0] === "gh") {
      return spawnResult({
        stdout: JSON.stringify([
          [
            {
              tag_name: "v9.1.1",
              draft: false,
              prerelease: false,
              published_at: "2026-12-10T00:00:00Z",
            },
          ],
        ]),
      });
    }
    throw new Error(`unexpected command: ${cmd.join(" ")}`);
  });

  expect(publishedStableReleaseTag({ fallbackToTag: true })).toBe("v9.1.1");
  expect(calls).toEqual(["gh"]);
});

test("production release callers never enable git-tag fallback", () => {
  const productionCallers = [
    ".github/workflows/release.yml",
    "scripts/release.mjs",
    "scripts/release-notes.mjs",
    "scripts/record-release-changelog.mjs",
  ];
  for (const relativePath of productionCallers) {
    const content = readFileSync(path.join(repoRoot, relativePath), "utf8");
    expect(content).toContain("published");
    expect(content).not.toContain("--fallback-latest-tag");
    expect(content).not.toContain("fallbackToTag");
  }
});
