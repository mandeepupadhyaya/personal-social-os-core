#!/usr/bin/env node
/**
 * Idempotently wires BackgroundWorker Personal Social OS recovery hooks into:
 *   1. apps/server/cmd/openpost/main.go (worker.SetPersonalOSCoordinator(personalOSCoordinator))
 *   2. apps/server/internal/queue/worker.go (recoverStaleJobs -> ReconcileStaleJobIDsWithPersonalOS)
 */
import fs from 'node:fs';
import path from 'node:path';

function wireMainGo() {
  const filePath = path.join('apps', 'server', 'cmd', 'openpost', 'main.go');
  if (!fs.existsSync(filePath)) {
    console.log(`[skip] ${filePath} not found`);
    return;
  }
  const src = fs.readFileSync(filePath, 'utf8');
  if (src.includes('worker.SetPersonalOSCoordinator(personalOSCoordinator)')) {
    console.log(`[already applied] ${filePath} worker PersonalOS wiring`);
    return;
  }
  const re = /([ \t]*worker\.SetRepostService\([^\n]*\)\n)/;
  if (!re.test(src)) {
    console.log(`[warn] worker.SetRepostService(...) anchor not found in ${filePath}`);
    return;
  }
  const updated = src.replace(re, '$1\tworker.SetPersonalOSCoordinator(personalOSCoordinator)\n');
  fs.writeFileSync(filePath, updated, 'utf8');
  console.log(`[applied] ${filePath} worker.SetPersonalOSCoordinator(personalOSCoordinator)`);
}

function wireWorkerGo() {
  const filePath = path.join('apps', 'server', 'internal', 'queue', 'worker.go');
  if (!fs.existsSync(filePath)) {
    console.log(`[skip] ${filePath} not found`);
    return;
  }
  const src = fs.readFileSync(filePath, 'utf8');
  if (src.includes('ReconcileStaleJobIDsWithPersonalOS(')) {
    console.log(`[already applied] ${filePath} recoverStaleJobs PersonalOS hook`);
    return;
  }

  const fnMatch = src.match(/func\s*\((\w+)\s+\*BackgroundWorker\)\s+recoverStaleJobs\s*\(/);
  const recv = fnMatch ? fnMatch[1] : 'w';

  const recoverLineRe = /([ \t]*)([^\n]*publishrecovery\.Recover\(\s*ctx\s*,\s*[^,\n]+,\s*publicationJobIDs\s*,\s*cutoff\s*\)[^\n]*\n)/;
  const lineMatch = src.match(recoverLineRe);
  if (!lineMatch) {
    console.log(`[warn] publishrecovery.Recover(ctx, ..., publicationJobIDs, cutoff) anchor not found in ${filePath}`);
    return;
  }
  const indent = lineMatch[1];
  const hook = `${indent}if ${recv}.PersonalOSCoordinator() != nil {\n${indent}\t_ = ${recv}.ReconcileStaleJobIDsWithPersonalOS(ctx, publicationJobIDs, cutoff)\n${indent}}\n`;
  const updated = src.replace(recoverLineRe, `${hook}$1$2`);
  fs.writeFileSync(filePath, updated, 'utf8');
  console.log(`[applied] ${filePath} recoverStaleJobs -> ReconcileStaleJobIDsWithPersonalOS`);
}

wireMainGo();
wireWorkerGo();
