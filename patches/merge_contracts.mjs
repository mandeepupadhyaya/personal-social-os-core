#!/usr/bin/env node
/**
 * Idempotently merges Personal Social OS fragments into:
 *   1. apps/web/openapi.json
 *   2. apps/web/messages/en.json
 *   3. packages/api-contract/src/schema.d.ts (regenerated via openapi-typescript when installed)
 *   4. packages/api-contract/src/index.ts (re-exports ./personal-os.schema)
 */
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';

function mergeJSON(basePath, fragPath, merger) {
  if (!fs.existsSync(basePath)) {
    console.log(`[skip] ${basePath} not found`);
    return;
  }
  if (!fs.existsSync(fragPath)) {
    console.log(`[skip] ${fragPath} not found`);
    return;
  }
  const base = JSON.parse(fs.readFileSync(basePath, 'utf8'));
  const frag = JSON.parse(fs.readFileSync(fragPath, 'utf8'));
  merger(base, frag);
  fs.writeFileSync(basePath, JSON.stringify(base, null, 2) + '\n', 'utf8');
  console.log(`[merged] ${fragPath} -> ${basePath}`);
}

const openApiFile = path.join('apps', 'web', 'openapi.json');
mergeJSON(
  openApiFile,
  path.join('apps', 'web', 'openapi.personal-os.fragment.json'),
  (base, frag) => {
    base.paths = Object.assign(base.paths || {}, frag.paths || {});
    base.components = base.components || {};
    base.components.schemas = Object.assign(
      base.components.schemas || {},
      (frag.components && frag.components.schemas) || {}
    );
  }
);

mergeJSON(
  path.join('apps', 'web', 'messages', 'en.json'),
  path.join('apps', 'web', 'messages', 'en.personal-os.fragment.json'),
  (base, frag) => {
    Object.assign(base, frag);
  }
);

const schemaFile = path.join('packages', 'api-contract', 'src', 'schema.d.ts');
const indexFile = path.join('packages', 'api-contract', 'src', 'index.ts');
const exportLine = "export * from './personal-os.schema';";

// 1. Clean any legacy manual re-export out of generated schema.d.ts so openapi-typescript --check stays clean
if (fs.existsSync(schemaFile)) {
  const current = fs.readFileSync(schemaFile, 'utf8');
  const cleaned = current.replace(/\r?\n*export \* from '\.\/personal-os\.schema';\r?\n*/g, '\n');
  if (cleaned !== current) {
    fs.writeFileSync(schemaFile, cleaned.trimEnd() + '\n', 'utf8');
    console.log(`[cleaned] removed manual personal-os.schema re-export from ${schemaFile}`);
  }
}

// 2. Regenerate packages/api-contract/src/schema.d.ts from merged openapi.json when openapi-typescript is installed
const openApiTsBins = [
  path.join('node_modules', '.bin', 'openapi-typescript'),
  path.join('apps', 'web', 'node_modules', '.bin', 'openapi-typescript')
];
const openApiTsBin = openApiTsBins.find((candidate) => fs.existsSync(candidate));
if (openApiTsBin && fs.existsSync(openApiFile) && fs.existsSync(path.dirname(schemaFile))) {
  execFileSync(openApiTsBin, [openApiFile, '-o', schemaFile], { stdio: 'inherit' });
  console.log(`[generated] ${schemaFile} via ${openApiTsBin}`);
} else {
  console.log(`[skip] openapi-typescript binary not present; skipping ${schemaFile} regeneration`);
}

// 3. Re-export ./personal-os.schema from packages/api-contract/src/index.ts (not generated schema.d.ts)
if (fs.existsSync(indexFile)) {
  const current = fs.readFileSync(indexFile, 'utf8');
  if (!current.includes(exportLine)) {
    fs.writeFileSync(indexFile, current.trimEnd() + '\n' + exportLine + '\n', 'utf8');
    console.log(`[updated] ${indexFile}`);
  } else {
    console.log(`[ok] ${indexFile} already re-exports personal-os.schema`);
  }
} else {
  console.log(`[skip] ${indexFile} not found`);
}
