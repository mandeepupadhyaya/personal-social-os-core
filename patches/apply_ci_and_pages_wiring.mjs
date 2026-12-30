#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';

const TARGET_BRANCH = 'mandeepupadhyaya-social-os-project-foundation';
const DEPLOY_BRANCH_GUARD =
  "if: github.ref == 'refs/heads/docs/reader-feedback-and-agent-prompts' || github.ref == 'refs/heads/main'";
const REPO_ROOT = process.cwd();

function wireInvestorPagesWorkflow() {
  const relPath = path.join('.github', 'workflows', 'investor-pages.yml');
  const filePath = path.join(REPO_ROOT, relPath);
  if (!fs.existsSync(filePath)) {
    console.log(`[skip] ${relPath} not found`);
    return;
  }

  let content = fs.readFileSync(filePath, 'utf8');
  const original = content;
  const changes = [];

  // 1. Ensure push trigger includes mandeepupadhyaya-social-os-project-foundation
  if (!content.includes(TARGET_BRANCH)) {
    // Inline branches array: branches: [main] or branches: ['main']
    const inlineBranchesRe = /(^[ \t]*branches:[ \t]*\[)([^\]]+)(\])/m;
    // Block branches list under push:
    const blockBranchesRe = /(^[ \t]*branches:[ \t]*\r?\n)([ \t]*-[ \t]+[^\r\n]+)/m;

    if (inlineBranchesRe.test(content)) {
      content = content.replace(inlineBranchesRe, (_m, open, inner, close) => {
        const trimmed = inner.trim();
        const quote = trimmed.startsWith("'") ? "'" : trimmed.startsWith('"') ? '"' : '';
        return `${open}${trimmed}, ${quote}${TARGET_BRANCH}${quote}${close}`;
      });
      changes.push(`branch trigger (${TARGET_BRANCH})`);
    } else if (blockBranchesRe.test(content)) {
      content = content.replace(blockBranchesRe, (_m, header, firstItem) => {
        const indentMatch = firstItem.match(/^([ \t]*-[ \t]+)/);
        const prefix = indentMatch ? indentMatch[1] : '      - ';
        const trimmedVal = firstItem.replace(/^[ \t]*-[ \t]+/, '').trim();
        const quote = trimmedVal.startsWith("'") ? "'" : trimmedVal.startsWith('"') ? '"' : '';
        return `${header}${firstItem}\n${prefix}${quote}${TARGET_BRANCH}${quote}`;
      });
      changes.push(`branch trigger (${TARGET_BRANCH})`);
    }
  }

  // 2. Ensure pages-demo/personal-os.html is copied into dist/investor-pages/
  const copiesEntirePagesDemo = /\bcp\s+-[a-zA-Z]*[rR][a-zA-Z]*\s+pages-demo\/\.?\s+dist\/investor-pages\/?/.test(content);
  if (!content.includes('pages-demo/personal-os.html') && !copiesEntirePagesDemo) {
    const lines = content.split(/\r?\n/);
    const eol = content.includes('\r\n') ? '\r\n' : '\n';
    let updatedCopy = false;

    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (!line.includes('pages-demo/index.html')) continue;

      // Case A: paths filter entry (e.g., "- pages-demo/index.html" or "- 'pages-demo/index.html'")
      if (/^[ \t]*-[ \t]+['"]?pages-demo\/index\.html['"]?[ \t]*$/.test(line)) {
        const dup = line.replace('pages-demo/index.html', 'pages-demo/personal-os.html');
        lines.splice(i + 1, 0, dup);
        i++;
        continue;
      }

      // Case B: shell cp command copying pages-demo/index.html into dist/investor-pages
      if (/\bcp\b/.test(line) && line.includes('dist/investor-pages')) {
        if (line.includes('styles.css')) {
          // Multi-file cp command on one line
          lines[i] = line.replace(
            'pages-demo/index.html',
            'pages-demo/index.html pages-demo/personal-os.html'
          );
        } else {
          // Single-file cp command; duplicate line for personal-os.html
          const dup = line.replace('pages-demo/index.html', 'pages-demo/personal-os.html');
          lines.splice(i + 1, 0, dup);
          i++;
        }
        updatedCopy = true;
      }
    }

    if (updatedCopy) {
      content = lines.join(eol);
      changes.push('pages-demo/personal-os.html copy');
    } else {
      // Fallback: match any line containing dist/investor-pages and styles.css
      const fallbackIdx = lines.findIndex(
        (l) => /\bcp\b/.test(l) && l.includes('dist/investor-pages')
      );
      if (fallbackIdx !== -1) {
        const indent = (lines[fallbackIdx].match(/^([ \t]*)/) || ['', ''])[1];
        lines.splice(
          fallbackIdx + 1,
          0,
          `${indent}cp pages-demo/personal-os.html dist/investor-pages/`
        );
        content = lines.join(eol);
        changes.push('pages-demo/personal-os.html copy');
      }
    }
  }

  // 3. Guard deploy: job so github-pages environment policy only deploys permitted branches
  {
    const lines = content.split(/\r?\n/);
    const eol = content.includes('\r\n') ? '\r\n' : '\n';
    const deployIdx = lines.findIndex((l) => /^([ \t]+)deploy:[ \t]*(?:#.*)?$/.test(l));
    if (deployIdx !== -1) {
      const deployIndent = (lines[deployIdx].match(/^([ \t]+)/) || ['', '  '])[1];
      let childIndent = null;
      let hasIfGuard = false;

      for (let i = deployIdx + 1; i < lines.length; i++) {
        const line = lines[i];
        if (line.trim() === '' || line.trim().startsWith('#')) {
          continue;
        }
        const curIndent = (line.match(/^([ \t]*)/) || ['', ''])[1];
        if (curIndent.length <= deployIndent.length) {
          break;
        }
        if (childIndent === null) {
          childIndent = curIndent;
        }
        if (curIndent.length === childIndent.length && /^[ \t]+if:[ \t]*/.test(line)) {
          hasIfGuard = true;
          break;
        }
      }

      if (!hasIfGuard) {
        const indent = childIndent ?? `${deployIndent}  `;
        lines.splice(deployIdx + 1, 0, `${indent}${DEPLOY_BRANCH_GUARD}`);
        content = lines.join(eol);
        changes.push('deploy branch guard');
      }
    }
  }

  if (content !== original) {
    fs.writeFileSync(filePath, content, 'utf8');
    console.log(`[updated] ${relPath} (${changes.join(', ')})`);
  } else {
    console.log(`[already applied] ${relPath}`);
  }
}

function syncPinnedActionSHAsFromCI() {
  const ciRel = path.join('.github', 'workflows', 'ci.yml');
  const verifyRel = path.join('.github', 'workflows', 'personal-os-verify.yml');
  const ciPath = path.join(REPO_ROOT, ciRel);
  const verifyPath = path.join(REPO_ROOT, verifyRel);

  if (!fs.existsSync(ciPath) || !fs.existsSync(verifyPath)) {
    return;
  }

  const ciContent = fs.readFileSync(ciPath, 'utf8');
  let verifyContent = fs.readFileSync(verifyPath, 'utf8');
  const original = verifyContent;

  const actions = ['actions/checkout', 'actions/setup-go', 'oven-sh/setup-bun'];
  const synced = [];

  for (const action of actions) {
    const escaped = action.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const ciRe = new RegExp(`uses:[ \\t]*(${escaped}@[a-f0-9]{40}(?:[ \\t]*#[^\\r\\n]*)?)`, 'i');
    const match = ciContent.match(ciRe);
    if (!match) continue;

    const pinnedRef = match[1].trim();
    const verifyRe = new RegExp(`(uses:[ \\t]*)${escaped}@[^\\r\\n]+`, 'g');
    const next = verifyContent.replace(verifyRe, `$1${pinnedRef}`);
    if (next !== verifyContent) {
      verifyContent = next;
      synced.push(action);
    }
  }

  if (verifyContent !== original) {
    fs.writeFileSync(verifyPath, verifyContent, 'utf8');
    console.log(`[synced] ${verifyRel} (pinned SHAs from ci.yml: ${synced.join(', ')})`);
  } else {
    console.log(`[already applied] ${verifyRel}`);
  }
}

wireInvestorPagesWorkflow();
syncPinnedActionSHAsFromCI();
