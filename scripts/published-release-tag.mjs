#!/usr/bin/env bun

import { fileURLToPath } from "node:url";

export function selectPublishedStableRelease(releasePages, excludeTag) {
  return releasePages
    .flat()
    .filter(
      (release) =>
        !release.draft &&
        !release.prerelease &&
        release.tag_name !== excludeTag &&
        // GitHub API JSON is untyped until this boundary validates it.
        // oxlint-disable-next-line anti-slop/no-runtime-typeof
        typeof release.published_at === "string",
    )
    .sort((left, right) => right.published_at.localeCompare(left.published_at))[0]?.tag_name;
}

export function selectLatestReachableStableTag(tags, excludeTag) {
  const semverTag = /^v(\d+)\.(\d+)\.(\d+)$/;
  const parse = (tag) => {
    const match = semverTag.exec(tag.trim());
    return match ? match.slice(1).map(Number) : null;
  };
  return tags
    .map((tag) => tag.trim())
    .filter((tag) => tag !== excludeTag && parse(tag) !== null)
    .sort((left, right) => {
      const a = parse(left);
      const b = parse(right);
      return b[0] - a[0] || b[1] - a[1] || b[2] - a[2];
    })[0];
}

function latestReachableStableTag({ excludeTag } = {}) {
  const result = Bun.spawnSync(["git", "tag", "--merged", "HEAD", "--sort=-v:refname"]);
  if (result.exitCode !== 0) {
    throw new Error(`could not list reachable git tags: ${result.stderr.toString().trim()}`);
  }
  return selectLatestReachableStableTag(result.stdout.toString().split("\n"), excludeTag);
}

export function publishedStableReleaseTag({ excludeTag, fallbackToTag = false } = {}) {
  const result = Bun.spawnSync([
    "gh",
    "api",
    "--paginate",
    "--slurp",
    "repos/{owner}/{repo}/releases?per_page=100",
  ]);
  if (result.exitCode !== 0) {
    throw new Error(`could not list GitHub releases: ${result.stderr.toString().trim()}`);
  }
  const tag = selectPublishedStableRelease(JSON.parse(result.stdout.toString()), excludeTag);
  if (tag) return tag;
  if (fallbackToTag) {
    const fallback = latestReachableStableTag({ excludeTag });
    if (fallback) return fallback;
    throw new Error("no published stable GitHub release or reachable stable git tag found");
  }
  throw new Error("no published stable GitHub release found");
}

function option(name) {
  const index = process.argv.indexOf(name);
  return index >= 0 ? process.argv[index + 1] : undefined;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  process.stdout.write(
    `${publishedStableReleaseTag({
      excludeTag: option("--exclude"),
      fallbackToTag: process.argv.includes("--fallback-latest-tag"),
    })}\n`,
  );
}
