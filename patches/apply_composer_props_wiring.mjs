#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';

const REPO_ROOT = process.cwd();
const COMPOSER_REL = path.join('apps', 'web', 'src', 'lib', 'components', 'compose-text-post.svelte');
const COMPOSER_PATH = path.join(REPO_ROOT, COMPOSER_REL);

if (!fs.existsSync(COMPOSER_PATH)) {
  console.log(`[skip] ${COMPOSER_REL} not found`);
  process.exit(0);
}

let src = fs.readFileSync(COMPOSER_PATH, 'utf8');
const original = src;

if (!src.includes('PersonalOSGuardrailPanel')) {
  console.log(`[skip] PersonalOSGuardrailPanel not mounted in ${COMPOSER_REL}`);
  process.exit(0);
}

const scriptMatch = src.match(/<script\b[^>]*>([\s\S]*?)<\/script>/);
if (!scriptMatch) {
  console.log(`[skip] no <script> block in ${COMPOSER_REL}`);
  process.exit(0);
}
const scriptBody = scriptMatch[1];

// Match only top-level component declarations inside <script> (1 tab or 0-2 spaces indent),
// avoiding local callback/function parameter false positives.
function hasTopLevelDecl(name) {
  const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const topDeclRe = new RegExp(
    `^(?:\\t| {0,2})(?:export\\s+)?(?:const|let|var|function)\\s+${escaped}\\b`,
    'm'
  );
  const topImportRe = new RegExp(
    `^(?:\\t| {0,2})import\\s+[^;\\r\\n]*\\b${escaped}\\b`,
    'm'
  );
  return topDeclRe.test(scriptBody) || topImportRe.test(scriptBody);
}

const props = ['store={personalOS}'];

// 1. Workspace ID (compose-text-post.svelte: selectedWorkspaceId)
if (hasTopLevelDecl('selectedWorkspaceId')) {
  props.push("workspaceId={selectedWorkspaceId || 'ws-default'}");
}

// 2. Active platform (compose-text-post.svelte: sidePreviewAccount / selectedAccounts[0] + getPlatformKey)
let needsNormalizeImport = false;
if (hasTopLevelDecl('getPlatformKey') && hasTopLevelDecl('sidePreviewAccount') && hasTopLevelDecl('selectedAccounts')) {
  props.push("platform={normalizePersonalOSPlatform(getPlatformKey((sidePreviewAccount ?? selectedAccounts[0])?.platform ?? ''))}");
  needsNormalizeImport = true;
} else if (hasTopLevelDecl('sidePreviewAccount') && hasTopLevelDecl('selectedAccounts')) {
  props.push("platform={normalizePersonalOSPlatform((sidePreviewAccount ?? selectedAccounts[0])?.platform ?? '')}");
  needsNormalizeImport = true;
} else if (hasTopLevelDecl('selectedAccounts')) {
  props.push("platform={normalizePersonalOSPlatform(selectedAccounts[0]?.platform ?? '')}");
  needsNormalizeImport = true;
}

// 3. Publication ID + caption + authentic media (compose-text-post.svelte: real publicationId / initialPublication?.id, activePost?.content & activePost?.mediaIds)
if (hasTopLevelDecl('publicationId') && hasTopLevelDecl('activePost')) {
  props.push("publicationId={publicationId || initialPublication?.id || activePost?.id || ''}");
} else if (hasTopLevelDecl('publicationId')) {
  props.push("publicationId={publicationId || initialPublication?.id || ''}");
} else if (hasTopLevelDecl('activePost')) {
  props.push("publicationId={activePost?.id ?? ''}");
}
if (hasTopLevelDecl('activePost')) {
  props.push("caption={activePost?.content ?? ''}");
  props.push('hasAuthenticMedia={(activePost?.mediaIds?.length ?? 0) > 0}');
}

if (needsNormalizeImport && !src.includes('normalizePersonalOSPlatform')) {
  src = src.replace(
    /import\s+\{\s*createPersonalOSStore\s*\}\s+from\s+['"]#lib\/stores\/personal-os\.svelte\.ts['"];?/,
    (m) => `${m}\n\timport { normalizePersonalOSPlatform } from '#lib/stores/personal-os.logic.ts';`
  );
}

// Upgrade any extensionless #lib/stores/personal-os.logic import to explicit .ts (required by Node/Bun subpath imports)
src = src.replace(
  /(['"])#lib\/stores\/personal-os\.logic\1/g,
  '$1#lib/stores/personal-os.logic.ts$1'
);

const desktopFallbackCond = 'desktopComposerControls.current && !(wideLayout && sidePreviewVisible && sidePreviewAccount && !activeVariantAccount)';
if (!src.includes(desktopFallbackCond)) {
  src = src.replace(
    /(\s*<\/ReorderList>\s*<\/div>\s*\{\/if\})(\s*\n\t\t\t<\/div>\s*\n\t\t<\/div>\s*\n\t\t\{#if wideLayout && sidePreviewVisible && sidePreviewAccount && !activeVariantAccount\})/,
    `$1\n\t\t\t\t{#if ${desktopFallbackCond}}\n\t\t\t\t\t<div class="mx-auto mt-3 w-full max-w-2xl px-4 pb-3">\n\t\t\t\t\t\t<PersonalOSGuardrailPanel store={personalOS} />\n\t\t\t\t\t</div>\n\t\t\t\t{/if}$2`
  );
}

const targetTag = `<PersonalOSGuardrailPanel ${props.join(' ')} />`;
const panelTagRe = /<PersonalOSGuardrailPanel\b[\s\S]*?\/>/g;
src = src.replace(panelTagRe, targetTag);

if (src !== original) {
  fs.writeFileSync(COMPOSER_PATH, src, 'utf8');
  console.log(`[updated] ${COMPOSER_REL} (${props.length} live component props wired)`);
} else {
  console.log(`[already applied] ${COMPOSER_REL}`);
}
