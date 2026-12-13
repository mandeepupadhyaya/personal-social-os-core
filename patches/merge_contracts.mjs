#!/usr/bin/env node
/**
 * Idempotently merges Personal Social OS fragments into:
 *   1. apps/web/openapi.json
 *   2. apps/web/messages/en.json
 *   3. packages/api-contract/src/schema.d.ts
 */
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

mergeJSON(
  path.join('apps', 'web', 'openapi.json'),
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
const exportLine = "export * from './personal-os.schema';";
if (fs.existsSync(schemaFile)) {
  const current = fs.readFileSync(schemaFile, 'utf8');
  if (!current.includes(exportLine)) {
    fs.writeFileSync(schemaFile, current.trimEnd() + '\n\n' + exportLine + '\n', 'utf8');
    console.log(`[updated] ${schemaFile}`);
  } else {
    console.log(`[ok] ${schemaFile} already re-exports personal-os.schema`);
  }
} else {
  console.log(`[skip] ${schemaFile} not found`);
}
