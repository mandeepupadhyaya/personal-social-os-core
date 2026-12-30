import { expect, test } from "bun:test";

import {
  selectLatestReachableStableTag,
  selectPublishedStableRelease,
} from "./published-release-tag.mjs";

test("selectPublishedStableRelease picks the newest non-draft stable release", () => {
  const pages = [
    [
      { tag_name: "v9.2.0-rc.1", draft: false, prerelease: true, published_at: "2026-12-20T00:00:00Z" },
      { tag_name: "v9.1.1", draft: false, prerelease: false, published_at: "2026-12-10T00:00:00Z" },
      { tag_name: "v9.2.0", draft: true, prerelease: false, published_at: "2026-12-25T00:00:00Z" },
    ],
    [
      { tag_name: "v9.1.0", draft: false, prerelease: false, published_at: "2026-12-01T00:00:00Z" },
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
