(function () {
  const STORAGE_KEY = 'social_media_agent_v2';

  const PLATFORMS = [
    { id: 'li', code: 'LI', name: 'LinkedIn', prefix: 'linkedin.com/in/', placeholder: '@alexrivera' },
    { id: 'x', code: 'X', name: 'X (Twitter)', prefix: 'x.com/', placeholder: '@alexrivera' },
    { id: 'ig', code: 'IG', name: 'Instagram', prefix: 'instagram.com/', placeholder: '@alexrivera' },
    { id: 'th', code: 'TH', name: 'Threads', prefix: 'threads.net/', placeholder: '@alexrivera' },
    { id: 'fb', code: 'FB', name: 'Facebook', prefix: 'facebook.com/', placeholder: '@alexrivera' }
  ];

  const PLATFORM_LIMITS = { li: 3000, x: 280, ig: 2200, th: 500, fb: 63206 };

  const PERMISSION_LABELS = [
    { key: 'create', label: 'Create & Publish posts' },
    { key: 'edit', label: 'Edit & Update captions' },
    { key: 'schedule', label: 'Schedule & Queue items' },
    { key: 'autoComment', label: 'Auto-Comment & Reply' },
    { key: 'insights', label: 'Read Insights & metrics' }
  ];

  const AUTONOMY_CATEGORIES = ['Achievement', 'Update', 'Milestone', 'Link'];

  function defaultRulesFor(id) {
    return {
      cadence: id === 'x' || id === 'th' ? 'Daily' : '3x / week',
      windowStart: '09:00',
      windowEnd: '18:00',
      paused: false,
      textOnlySupported: id === 'x' || id === 'th' || id === 'li' || id === 'fb',
      autonomy: { Achievement: false, Update: false, Milestone: false, Link: false }
    };
  }

  function defaultAccounts() {
    return {
      li: { connected: true, handle: '@alexrivera', displayName: 'Alex Rivera', permissions: { create: true, edit: true, schedule: true, autoComment: true, insights: true } },
      x: { connected: true, handle: '@alexrivera_dev', displayName: 'Alex Rivera', permissions: { create: true, edit: true, schedule: true, autoComment: true, insights: false } },
      ig: { connected: false, handle: '', displayName: '', permissions: { create: true, edit: true, schedule: true, autoComment: false, insights: false } },
      th: { connected: false, handle: '', displayName: '', permissions: { create: true, edit: true, schedule: true, autoComment: false, insights: false } },
      fb: { connected: false, handle: '', displayName: '', permissions: { create: true, edit: true, schedule: true, autoComment: false, insights: false } }
    };
  }

  function defaultMediaLibrary() {
    return [
      { id: 'med_1', title: 'Founders Desk Sketch', collection: 'Product', mime: 'image/png', authentic: true, favorite: true, captionHint: 'Early wireframe from our calm workspace sprint.', createdAt: '2026-12-10' },
      { id: 'med_2', title: 'Studio Whiteboard Session', collection: 'Team', mime: 'image/jpeg', authentic: true, favorite: false, captionHint: 'Mapping Q1 milestones with the engineering team.', createdAt: '2026-12-11' },
      { id: 'med_3', title: 'Demo Day Stage Shot', collection: 'Events', mime: 'image/jpeg', authentic: true, favorite: true, captionHint: 'Live walkthrough of Personal Social OS.', createdAt: '2026-12-12' }
    ];
  }

  function defaultTemplates() {
    return [
      { id: 'tpl_1', title: 'Shipping Update', collection: 'Product', favorite: true, body: 'We just shipped a quieter, faster way to plan posts across channels.\n\nWhat changed:\n- Single-pane editorial drafting\n- Explicit preflight checks before scheduling\n\nCurious how you structure your weekly cadence?' },
      { id: 'tpl_2', title: 'Milestone Reflection', collection: 'Team', favorite: false, body: 'Grateful to hit this milestone today. A few lessons from keeping the workflow human-in-the-loop and distraction-free:' }
    ];
  }

  function defaultHashtagGroups() {
    return [
      { id: 'hg_1', title: 'Build in Public', collection: 'Product', favorite: true, tags: '#buildinpublic #productdesign #indiehacker' },
      { id: 'hg_2', title: 'Engineering Craft', collection: 'Team', favorite: false, tags: '#softwareengineering #uxdesign #calmtech' }
    ];
  }

  function defaultAiConfig() {
    return {
      provider: 'Gemini 2.5 Flash',
      fallbackProvider: 'Gemini 2.5 Pro',
      textOnlyOnly: true,
      requestsToday: 4,
      tokensUsed: 1840
    };
  }

  function defaultPosts() {
    return [
      {
        id: 'post_101',
        sourcePostId: 'src_8841a',
        status: 'scheduled',
        category: 'Update',
        title: 'Calm Workspace Architecture',
        body: 'Moved our entire publishing flow into a two-pane editorial canvas with progressive preflight checks.',
        scheduledAt: '2026-12-14T10:00',
        dryRun: false,
        approved: true,
        mediaId: 'med_1',
        idempotencyKey: 'idem_8841a',
        destinations: {
          li: { active: true, skipped: false, text: 'Moved our entire publishing flow into a two-pane editorial canvas with progressive preflight checks. Less noise, clearer intent.', autoComment: 'Read the full changelog in our repo.', status: 'scheduled', checkedStatus: false, error: '' },
          x: { active: true, skipped: false, text: 'Moved our publishing flow into a calm two-pane canvas with explicit preflight checks. Less noise, clearer intent.', autoComment: '', status: 'scheduled', checkedStatus: false, error: '' }
        }
      },
      {
        id: 'post_102',
        sourcePostId: 'src_8842b',
        status: 'idea',
        category: 'Milestone',
        title: 'Zero-Clutter Publishing Principles',
        body: 'Why we replaced 5 stacked caption boxes with a single-focus destination switcher and conservative retry checks.',
        scheduledAt: '',
        dryRun: false,
        approved: false,
        mediaId: null,
        idempotencyKey: '',
        destinations: {}
      }
    ];
  }

  function defaultNotifications() {
    return [
      { id: 'n1', text: 'LinkedIn & X accounts verified with create/schedule scopes.', time: 'Just now', unread: true },
      { id: 'n2', text: 'Instagram autonomous mode remains blocked until original media is attached.', time: '1h ago', unread: false }
    ];
  }

  function defaultState() {
    return {
      sessionActive: true,
      theme: 'light',
      globalPaused: false,
      profile: { name: 'Alex Rivera', role: 'Founder & Product Engineer', timezone: 'Asia/Kolkata' },
      accounts: defaultAccounts(),
      rules: {
        li: defaultRulesFor('li'),
        x: defaultRulesFor('x'),
        ig: defaultRulesFor('ig'),
        th: defaultRulesFor('th'),
        fb: defaultRulesFor('fb')
      },
      mediaLibrary: defaultMediaLibrary(),
      templates: defaultTemplates(),
      hashtagGroups: defaultHashtagGroups(),
      aiConfig: defaultAiConfig(),
      posts: defaultPosts(),
      notifications: defaultNotifications(),
      audit: [
        { id: 'a1', time: '09:00', actor: 'System', action: 'Workspace initialized with conservative defaults (Autonomy OFF)' }
      ]
    };
  }

  function loadState() {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (!raw) {
        const init = defaultState();
        localStorage.setItem(STORAGE_KEY, JSON.stringify(init));
        return init;
      }
      const parsed = JSON.parse(raw);
      const def = defaultState();
      return {
        ...def,
        ...parsed,
        profile: { ...def.profile, ...(parsed.profile || {}) },
        accounts: { ...def.accounts, ...(parsed.accounts || {}) },
        rules: { ...def.rules, ...(parsed.rules || {}) },
        aiConfig: { ...def.aiConfig, ...(parsed.aiConfig || {}) },
        mediaLibrary: Array.isArray(parsed.mediaLibrary) ? parsed.mediaLibrary : def.mediaLibrary,
        templates: Array.isArray(parsed.templates) ? parsed.templates : def.templates,
        hashtagGroups: Array.isArray(parsed.hashtagGroups) ? parsed.hashtagGroups : def.hashtagGroups,
        posts: Array.isArray(parsed.posts) ? parsed.posts : def.posts,
        notifications: Array.isArray(parsed.notifications) ? parsed.notifications : def.notifications,
        audit: Array.isArray(parsed.audit) ? parsed.audit : def.audit
      };
    } catch (e) {
      return defaultState();
    }
  }

  function saveState(state) {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(state));
  }

  function applyTheme(theme) {
    document.documentElement.dataset.theme = theme === 'dark' ? 'dark' : 'light';
  }

  function uid(prefix) {
    return (prefix || 'id') + '_' + Math.random().toString(36).slice(2, 8);
  }

  function escapeHtml(str) {
    return String(str || '').replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function computeIdempotencyKey(payload) {
    const s = JSON.stringify(payload || {});
    let h = 0;
    for (let i = 0; i < s.length; i++) { h = ((h << 5) - h) + s.charCodeAt(i); h |= 0; }
    return 'idem_' + Math.abs(h).toString(36);
  }

  function connectedCount() {
    const st = loadState();
    return Object.values(st.accounts).filter(a => a && a.connected).length;
  }

  function addAudit(actor, action) {
    const st = loadState();
    const now = new Date();
    const time = now.toTimeString().slice(0, 5);
    st.audit.unshift({ id: uid('aud'), time, actor: actor || 'User', action });
    st.audit = st.audit.slice(0, 60);
    saveState(st);
  }

  function addNotification(text) {
    const st = loadState();
    st.notifications.unshift({ id: uid('not'), text, time: 'Just now', unread: true });
    st.notifications = st.notifications.slice(0, 30);
    saveState(st);
  }

  function showToast(message, tone) {
    let stack = document.getElementById('toast-stack');
    if (!stack) {
      stack = document.createElement('div');
      stack.id = 'toast-stack';
      stack.className = 'toast-stack';
      document.body.appendChild(stack);
    }
    const el = document.createElement('div');
    el.className = 'toast' + (tone ? ' ' + tone : '');
    el.textContent = message;
    stack.appendChild(el);
    setTimeout(() => { el.remove(); }, 3400);
  }

  function openModal(title, bodyHtml, onMount) {
    closeModal();
    const bd = document.createElement('div');
    bd.className = 'modal-backdrop';
    bd.id = 'global-modal-backdrop';
    bd.innerHTML = `<div class="modal" role="dialog" aria-modal="true">
      <div class="modal-header"><h2>${escapeHtml(title)}</h2><button class="icon-btn" id="modal-close-btn" aria-label="Close">✕</button></div>
      <div class="modal-body">${bodyHtml}</div>
    </div>`;
    document.body.appendChild(bd);
    bd.addEventListener('click', (e) => { if (e.target === bd) closeModal(); });
    bd.querySelector('#modal-close-btn').addEventListener('click', closeModal);
    if (typeof onMount === 'function') onMount(bd);
  }

  function closeModal() {
    const el = document.getElementById('global-modal-backdrop');
    if (el) el.remove();
  }

  function openDrawer(title, bodyHtml, onMount) {
    closeDrawer();
    const bd = document.createElement('div');
    bd.className = 'drawer-backdrop';
    bd.id = 'global-drawer-backdrop';
    bd.innerHTML = `<aside class="drawer" role="dialog" aria-modal="true">
      <div class="drawer-header"><h2>${escapeHtml(title)}</h2><button class="icon-btn" id="drawer-close-btn" aria-label="Close">✕</button></div>
      <div class="drawer-body">${bodyHtml}</div>
    </aside>`;
    document.body.appendChild(bd);
    bd.addEventListener('click', (e) => { if (e.target === bd) closeDrawer(); });
    bd.querySelector('#drawer-close-btn').addEventListener('click', closeDrawer);
    if (typeof onMount === 'function') onMount(bd);
  }

  function closeDrawer() {
    const el = document.getElementById('global-drawer-backdrop');
    if (el) el.remove();
  }

  function toggleTheme(onUpdate) {
    const st = loadState();
    st.theme = st.theme === 'dark' ? 'light' : 'dark';
    saveState(st);
    applyTheme(st.theme);
    showToast(`Switched to ${st.theme} mode`);
    if (typeof onUpdate === 'function') onUpdate();
  }

  function toggleGlobalPause(onUpdate) {
    const st = loadState();
    st.globalPaused = !st.globalPaused;
    saveState(st);
    addAudit('User', st.globalPaused ? 'Enabled Global Pause' : 'Resumed Global Publishing');
    showToast(st.globalPaused ? 'Global Pause enabled' : 'Publishing resumed', st.globalPaused ? 'warn' : '');
    if (typeof onUpdate === 'function') onUpdate();
  }

  function logOut() {
    const st = loadState();
    st.sessionActive = false;
    saveState(st);
    window.location.href = 'index.html';
  }

  function openProfileModal() {
    const st = loadState();
    openModal('Profile', `
      <label class="field-label">Display Name<input class="field-input" id="prof-name" value="${escapeHtml(st.profile.name)}"></label>
      <label class="field-label">Role / Bio<input class="field-input" id="prof-role" value="${escapeHtml(st.profile.role)}"></label>
      <label class="field-label">Timezone<input class="field-input" id="prof-tz" value="${escapeHtml(st.profile.timezone)}"></label>
      <div style="display:flex;justify-content:flex-end;gap:8px;margin-top:8px;">
        <button class="btn" id="prof-cancel">Cancel</button>
        <button class="btn btn-primary" id="prof-save">Save Profile</button>
      </div>
    `, (bd) => {
      bd.querySelector('#prof-cancel').onclick = closeModal;
      bd.querySelector('#prof-save').onclick = () => {
        const s = loadState();
        s.profile.name = bd.querySelector('#prof-name').value.trim() || s.profile.name;
        s.profile.role = bd.querySelector('#prof-role').value.trim();
        s.profile.timezone = bd.querySelector('#prof-tz').value.trim() || 'UTC';
        saveState(s);
        addAudit('User', 'Updated profile settings');
        closeModal();
        showToast('Profile saved');
      };
    });
  }

  function openManageAccountModal(pid, onDone) {
    const st = loadState();
    const plat = PLATFORMS.find(p => p.id === pid);
    if (!plat) return;
    const acc = st.accounts[pid] || { connected: false, handle: '', displayName: '', permissions: {} };
    const permsHtml = PERMISSION_LABELS.map(pm => `
      <label class="toggle-label"><input type="checkbox" data-perm="${pm.key}" ${acc.permissions && acc.permissions[pm.key] ? 'checked' : ''}> ${escapeHtml(pm.label)}</label>
    `).join('');
    openModal(`${acc.connected ? 'Manage' : 'Setup'} ${plat.name}`, `
      <label class="field-label">Handle (${escapeHtml(plat.prefix)})<input class="field-input" id="acc-handle" placeholder="${escapeHtml(plat.placeholder)}" value="${escapeHtml(acc.handle)}"></label>
      <label class="field-label">Account Label<input class="field-input" id="acc-name" placeholder="Alex Rivera" value="${escapeHtml(acc.displayName)}"></label>
      <div class="card-box"><div class="eyebrow" style="margin:0;">OAuth Scopes</div>${permsHtml}</div>
      <div style="display:flex;justify-content:space-between;gap:8px;margin-top:8px;">
        ${acc.connected ? `<button class="btn btn-danger" id="acc-disconnect">Disconnect</button>` : '<span></span>'}
        <div style="display:flex;gap:8px;">
          <button class="btn" id="acc-cancel">Cancel</button>
          <button class="btn btn-primary" id="acc-save">${acc.connected ? 'Save' : 'Connect Account'}</button>
        </div>
      </div>
    `, (bd) => {
      bd.querySelector('#acc-cancel').onclick = closeModal;
      const disc = bd.querySelector('#acc-disconnect');
      if (disc) disc.onclick = () => {
        const s = loadState();
        s.accounts[pid].connected = false;
        saveState(s);
        addAudit('User', `Disconnected ${plat.name}`);
        closeModal();
        showToast(`${plat.name} disconnected`, 'warn');
        if (typeof onDone === 'function') onDone();
      };
      bd.querySelector('#acc-save').onclick = () => {
        const s = loadState();
        const perms = {};
        bd.querySelectorAll('[data-perm]').forEach(cb => { perms[cb.dataset.perm] = cb.checked; });
        s.accounts[pid] = {
          connected: true,
          handle: bd.querySelector('#acc-handle').value.trim() || plat.placeholder,
          displayName: bd.querySelector('#acc-name').value.trim() || s.profile.name,
          permissions: perms
        };
        saveState(s);
        addAudit('User', `Connected / updated ${plat.name} (${s.accounts[pid].handle})`);
        closeModal();
        showToast(`${plat.name} saved`);
        if (typeof onDone === 'function') onDone();
      };
    });
  }

  function openAccountsModal(onDone) {
    const st = loadState();
    const rows = PLATFORMS.map(p => {
      const a = st.accounts[p.id];
      return `<div class="card-box" style="flex-direction:row;align-items:center;justify-content:space-between;">
        <div>
          <div style="font-weight:600;">${escapeHtml(p.name)}</div>
          <div class="muted" style="font-size:12px;">${a && a.connected ? escapeHtml(a.handle) : 'Not connected'}</div>
        </div>
        <div style="display:flex;align-items:center;gap:8px;">
          <span class="status-pill ${a && a.connected ? 'ok' : ''}">${a && a.connected ? 'Connected' : 'Setup needed'}</span>
          <button class="btn btn-sm" data-manage-pid="${p.id}">${a && a.connected ? 'Manage' : 'Setup'}</button>
        </div>
      </div>`;
    }).join('');
    openModal('My Accounts', rows, (bd) => {
      bd.querySelectorAll('[data-manage-pid]').forEach(btn => {
        btn.onclick = () => openManageAccountModal(btn.dataset.managePid, () => {
          openAccountsModal(onDone);
          if (typeof onDone === 'function') onDone();
        });
      });
    });
  }

  function openNotificationsModal(onDone) {
    const st = loadState();
    st.notifications.forEach(n => { n.unread = false; });
    saveState(st);
    const items = st.notifications.length
      ? st.notifications.map(n => `<div class="card-box"><div style="font-size:13px;">${escapeHtml(n.text)}</div><div class="muted" style="font-size:11px;">${escapeHtml(n.time)}</div></div>`).join('')
      : '<p class="muted">All caught up. No notifications.</p>';
    openDrawer('Notifications', `
      <div style="display:flex;justify-content:space-between;align-items:center;">
        <span class="muted" style="font-size:12px;">Non-secret activity timeline</span>
        <button class="btn btn-xs" id="clear-notifs">Clear all</button>
      </div>
      ${items}
    `, (bd) => {
      bd.querySelector('#clear-notifs').onclick = () => {
        const s = loadState();
        s.notifications = [];
        saveState(s);
        closeDrawer();
        if (typeof onDone === 'function') onDone();
      };
      if (typeof onDone === 'function') onDone();
    });
  }

  function openAuditDrawer() {
    const st = loadState();
    const items = st.audit.map(a => `
      <div class="card-box" style="gap:4px;">
        <div style="display:flex;justify-content:space-between;font-size:12px;">
          <strong>${escapeHtml(a.actor)}</strong><span class="mono muted">${escapeHtml(a.time)}</span>
        </div>
        <div style="font-size:13px;">${escapeHtml(a.action)}</div>
      </div>
    `).join('');
    openDrawer('Audit Log', `
      <div class="muted" style="font-size:12px;">Non-secret operational log (tokens & credentials never stored)</div>
      ${items || '<p class="muted">No audit entries yet.</p>'}
    `);
  }

  function openRulesDrawer(onDone) {
    function renderBody(bd) {
      const st = loadState();
      const ai = st.aiConfig;
      const platCards = PLATFORMS.map(p => {
        const r = st.rules[p.id] || defaultRulesFor(p.id);
        const autoChecks = AUTONOMY_CATEGORIES.map(cat => {
          const checked = !!(r.autonomy && r.autonomy[cat]);
          return `<label class="toggle-label"><input type="checkbox" data-auto="${p.id}:${cat}" ${checked ? 'checked' : ''}> ${cat}</label>`;
        }).join('');
        return `<div class="rule-card">
          <div class="field-row">
            <strong>${escapeHtml(p.name)}</strong>
            <label class="toggle-label"><input type="checkbox" data-rule-paused="${p.id}" ${r.paused ? 'checked' : ''}> Pause platform</label>
          </div>
          <div class="field-row">
            <label class="field-label" style="flex:1;">Cadence
              <select class="field-input" data-rule-cadence="${p.id}">
                <option ${r.cadence === 'Daily' ? 'selected' : ''}>Daily</option>
                <option ${r.cadence === '3x / week' ? 'selected' : ''}>3x / week</option>
                <option ${r.cadence === 'Weekly' ? 'selected' : ''}>Weekly</option>
              </select>
            </label>
            <label class="field-label">Window Start<input class="field-input" type="time" data-rule-start="${p.id}" value="${escapeHtml(r.windowStart)}"></label>
            <label class="field-label">Window End<input class="field-input" type="time" data-rule-end="${p.id}" value="${escapeHtml(r.windowEnd)}"></label>
          </div>
          <label class="toggle-label"><input type="checkbox" data-rule-textonly="${p.id}" ${r.textOnlySupported ? 'checked' : ''}> Text-only capability supported</label>
          <div style="border-top:1px solid var(--border);padding-top:8px;">
            <div style="font-size:11.5px;font-weight:600;margin-bottom:6px;">Limited Autonomy (Explicit Opt-In · Default OFF)</div>
            <div style="display:flex;flex-wrap:wrap;gap:10px;">${autoChecks}</div>
            ${p.id === 'ig' ? '<div class="muted" style="font-size:11px;margin-top:4px;">Instagram autonomous publishing is blocked without original user media.</div>' : ''}
          </div>
        </div>`;
      }).join('');

      const body = bd.querySelector('.drawer-body');
      body.innerHTML = `
        <div class="rule-card">
          <div class="eyebrow" style="margin:0;">Gemini AI & Provenance</div>
          <div class="field-row">
            <label class="field-label" style="flex:1;">Primary Provider
              <select class="field-input" id="ai-provider">
                <option ${ai.provider === 'Gemini 2.5 Flash' ? 'selected' : ''}>Gemini 2.5 Flash</option>
                <option ${ai.provider === 'Gemini 2.5 Pro' ? 'selected' : ''}>Gemini 2.5 Pro</option>
              </select>
            </label>
            <label class="field-label" style="flex:1;">Fallback
              <select class="field-input" id="ai-fallback">
                <option ${ai.fallbackProvider === 'Gemini 2.5 Pro' ? 'selected' : ''}>Gemini 2.5 Pro</option>
                <option ${ai.fallbackProvider === 'Rule-based condensed' ? 'selected' : ''}>Rule-based condensed</option>
              </select>
            </label>
          </div>
          <div class="muted" style="font-size:12px;">Usage today: <span class="mono">${ai.requestsToday}</span> requests · <span class="mono">${ai.tokensUsed}</span> tokens · Text adaptation only</div>
        </div>
        ${platCards}
        <div style="display:flex;justify-content:flex-end;gap:8px;">
          <button class="btn btn-primary" id="save-rules-btn">Save Rules & AI</button>
        </div>
      `;

      body.querySelector('#save-rules-btn').onclick = () => {
        const s = loadState();
        s.aiConfig.provider = body.querySelector('#ai-provider').value;
        s.aiConfig.fallbackProvider = body.querySelector('#ai-fallback').value;
        PLATFORMS.forEach(p => {
          const r = s.rules[p.id] || defaultRulesFor(p.id);
          r.paused = body.querySelector(`[data-rule-paused="${p.id}"]`).checked;
          r.cadence = body.querySelector(`[data-rule-cadence="${p.id}"]`).value;
          r.windowStart = body.querySelector(`[data-rule-start="${p.id}"]`).value;
          r.windowEnd = body.querySelector(`[data-rule-end="${p.id}"]`).value;
          r.textOnlySupported = body.querySelector(`[data-rule-textonly="${p.id}"]`).checked;
          r.autonomy = r.autonomy || {};
          AUTONOMY_CATEGORIES.forEach(cat => {
            r.autonomy[cat] = body.querySelector(`[data-auto="${p.id}:${cat}"]`).checked;
          });
          s.rules[p.id] = r;
        });
        saveState(s);
        addAudit('User', 'Updated Rules & Gemini AI configuration');
        closeDrawer();
        showToast('Rules & AI saved');
        if (typeof onDone === 'function') onDone();
      };
    }
    openDrawer('Rules & AI', '', renderBody);
  }

  function renderTopbar(rootId, opts) {
    const root = document.getElementById(rootId);
    if (!root) return;
    const options = opts || {};
    const st = loadState();
    applyTheme(st.theme);
    const unread = st.notifications.some(n => n.unread);
    const activeView = options.activeView || 'write';
    const showNav = options.showNav !== false;

    root.innerHTML = `
      <header class="topbar">
        <div class="topbar-inner">
          <a href="workspace.html" class="brand"><span class="brand-dot"></span><span class="brand-text">SOCIAL MEDIA AGENT</span></a>
          ${showNav ? `
            <nav class="nav-tabs" aria-label="Workspace spaces">
              <button class="nav-tab ${activeView === 'write' ? 'active' : ''}" data-view="write">Write</button>
              <button class="nav-tab ${activeView === 'schedule' ? 'active' : ''}" data-view="schedule">Schedule</button>
              <button class="nav-tab ${activeView === 'library' ? 'active' : ''}" data-view="library">Library</button>
            </nav>
          ` : '<div></div>'}
          <div class="topbar-actions">
            ${st.globalPaused ? '<span class="pause-chip">Paused</span>' : ''}
            <button class="icon-btn" id="topbar-bell-btn" aria-label="Notifications">
              <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M18 8A6 6 0 0 0 6 8c0 7-3 9-3 9h18s-3-2-3-9"/><path d="M13.73 21a2 2 0 0 1-3.46 0"/></svg>
              ${unread ? '<span class="unread-dot"></span>' : ''}
            </button>
            <button class="icon-btn" id="topbar-menu-btn" aria-label="Workspace menu" aria-expanded="false">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><line x1="4" y1="7" x2="20" y2="7"/><line x1="4" y1="12" x2="20" y2="12"/><line x1="4" y1="17" x2="20" y2="17"/></svg>
            </button>
            <div class="menu-dropdown hidden" id="topbar-menu-dropdown">
              <button class="menu-item" id="menu-theme-btn"><span>Dark Mode</span><span class="switch ${st.theme === 'dark' ? 'on' : ''}"></span></button>
              <button class="menu-item" id="menu-profile-btn"><span>Profile</span><span class="muted">→</span></button>
              <button class="menu-item" id="menu-accounts-btn"><span>My Accounts</span><span class="muted">${connectedCount()}/5</span></button>
              <button class="menu-item" id="menu-rules-btn"><span>Rules & AI</span><span class="muted">→</span></button>
              <button class="menu-item" id="menu-audit-btn"><span>Audit Log</span><span class="muted">→</span></button>
              <div class="menu-divider"></div>
              <button class="menu-item" id="menu-pause-btn"><span>Global Pause</span><span class="switch ${st.globalPaused ? 'on' : ''}"></span></button>
              <button class="menu-item danger" id="menu-logout-btn"><span>Log out</span></button>
            </div>
          </div>
        </div>
      </header>
    `;

    root.querySelectorAll('[data-view]').forEach(btn => {
      btn.onclick = () => {
        if (typeof options.onViewChange === 'function') options.onViewChange(btn.dataset.view);
      };
    });

    const menuBtn = root.querySelector('#topbar-menu-btn');
    const dropdown = root.querySelector('#topbar-menu-dropdown');
    menuBtn.onclick = (e) => {
      e.stopPropagation();
      const isHidden = dropdown.classList.toggle('hidden');
      menuBtn.setAttribute('aria-expanded', String(!isHidden));
    };
    document.addEventListener('click', function onDocClick(e) {
      if (!root.contains(e.target)) dropdown.classList.add('hidden');
    }, { once: false });

    root.querySelector('#topbar-bell-btn').onclick = () => openNotificationsModal(() => renderTopbar(rootId, opts));
    root.querySelector('#menu-theme-btn').onclick = () => toggleTheme(() => { renderTopbar(rootId, opts); if (options.onRefresh) options.onRefresh(); });
    root.querySelector('#menu-profile-btn').onclick = () => { dropdown.classList.add('hidden'); openProfileModal(); };
    root.querySelector('#menu-accounts-btn').onclick = () => { dropdown.classList.add('hidden'); openAccountsModal(() => { renderTopbar(rootId, opts); if (options.onRefresh) options.onRefresh(); }); };
    root.querySelector('#menu-rules-btn').onclick = () => { dropdown.classList.add('hidden'); openRulesDrawer(() => { if (options.onRefresh) options.onRefresh(); }); };
    root.querySelector('#menu-audit-btn').onclick = () => { dropdown.classList.add('hidden'); openAuditDrawer(); };
    root.querySelector('#menu-pause-btn').onclick = () => toggleGlobalPause(() => { renderTopbar(rootId, opts); if (options.onRefresh) options.onRefresh(); });
    root.querySelector('#menu-logout-btn').onclick = logOut;
  }

  const API = {
    PLATFORMS,
    PLATFORM_LIMITS,
    PERMISSION_LABELS,
    AUTONOMY_CATEGORIES,
    loadState,
    getState: loadState,
    saveState,
    applyTheme,
    uid,
    escapeHtml,
    computeIdempotencyKey,
    connectedCount,
    addAudit,
    addNotification,
    showToast,
    renderTopbar,
    openModal,
    closeModal,
    openDrawer,
    closeDrawer,
    openNotificationsModal,
    openAccountsModal,
    openManageAccountModal,
    openManageModal: openManageAccountModal,
    openSetupModal: openManageAccountModal,
    openProfileModal,
    openRulesDrawer,
    openAuditDrawer,
    toggleTheme,
    toggleGlobalPause,
    logOut
  };
const _listeners = [];
const _origSave = saveState;
saveState = function (st) { _origSave(st); _listeners.forEach(fn => { try { fn(st); } catch (_) {} }); };
API.saveState = saveState;
API.subscribe = function (fn) { if (typeof fn === 'function') _listeners.push(fn); return () => { const i = _listeners.indexOf(fn); if (i >= 0) _listeners.splice(i, 1); }; };
API.openSetupModal = function (pid, onDone) {
  const p = PLATFORMS.find(x => x.id === pid);
  if (!p) return;
  const st = loadState();
  const acc = st.accounts[pid] || {};
  let step = 1, h = acc.handle || '', n = acc.displayName || p.name + ' Account', perms = (acc.permissions && acc.permissions.length) ? acc.permissions.slice() : PERMISSION_LABELS.map(x => x.id);
  function draw() {
    const hdr = '<div class="muted small" style="margin-bottom:8px;">Step ' + step + ' of 3</div>';
    let body = '';
    if (step === 1) body = hdr + '<label class="field-label">Handle<input class="input" id="s-h" value="' + escapeHtml(h) + '" placeholder="@handle"></label><label class="field-label" style="margin-top:8px;">Label<input class="input" id="s-n" value="' + escapeHtml(n) + '"></label><div class="modal-actions"><button class="btn ghost" id="s-c">Cancel</button><button class="btn primary" id="s-1">Continue to Verification →</button></div>';
    else if (step === 2) body = hdr + '<p class="muted">Verify <strong>' + escapeHtml(h || '@' + p.id) + '</strong> on ' + escapeHtml(p.name) + '.</p><label class="field-label">Verification Code<input class="input" id="s-code" value="482910"></label><div class="modal-actions"><button class="btn ghost" id="s-b2">← Back</button><button class="btn primary" id="s-2">Verify & Continue →</button></div>';
    else body = hdr + '<div class="perm-list">' + PERMISSION_LABELS.map(pm => '<label class="check-row"><input type="checkbox" class="s-p" value="' + pm.id + '"' + (perms.includes(pm.id) ? ' checked' : '') + '> <span><strong>' + pm.label + '</strong> — ' + pm.desc + '</span></label>').join('') + '</div><div class="modal-actions"><button class="btn ghost" id="s-b3">← Back</button><button class="btn primary" id="s-3">Connect & Grant Full Access</button></div>';
    openModal('Connect ' + p.name, body);
    const g = id => document.getElementById(id);
    if (g('s-c')) g('s-c').onclick = closeModal;
    if (g('s-1')) g('s-1').onclick = () => { h = g('s-h').value.trim() || '@' + p.id; n = g('s-n').value.trim() || p.name; step = 2; draw(); };
    if (g('s-b2')) g('s-b2').onclick = () => { step = 1; draw(); };
    if (g('s-2')) g('s-2').onclick = () => { step = 3; draw(); };
    if (g('s-b3')) g('s-b3').onclick = () => { step = 2; draw(); };
    if (g('s-3')) g('s-3').onclick = () => { perms = Array.from(document.querySelectorAll('.s-p:checked')).map(el => el.value); const c = loadState(); c.accounts[pid] = { connected: true, handle: h, displayName: n, permissions: perms, connectedAt: new Date().toISOString() }; saveState(c); addAudit('account_connected', p.name, 'Connected ' + h); closeModal(); showToast(p.name + ' connected'); if (typeof onDone === 'function') onDone(); };
  }
  draw();
};

  window.App = API;
  window.SocialAgent = API;
})();
