(function () {
  const STORAGE_KEY = 'social_media_agent_v2';

  const PLATFORMS = [
    { id: 'li', name: 'LinkedIn', prefix: 'linkedin.com/in/', placeholder: '@alexrivera' },
    { id: 'x', name: 'X (Twitter)', prefix: 'x.com/', placeholder: '@alexrivera' },
    { id: 'ig', name: 'Instagram', prefix: 'instagram.com/', placeholder: '@alexrivera' },
    { id: 'th', name: 'Threads', prefix: 'threads.net/', placeholder: '@alexrivera' },
    { id: 'fb', name: 'Facebook', prefix: 'facebook.com/', placeholder: '@alexrivera' }
  ];

  const PLATFORM_LIMITS = {
    li: 3000,
    x: 280,
    ig: 2200,
    th: 500,
    fb: 63206
  };

  const PERMISSION_LABELS = [
    { key: 'create', label: 'Create & Publish posts' },
    { key: 'edit', label: 'Edit & Update captions' },
    { key: 'schedule', label: 'Schedule & Queue items' },
    { key: 'autoComment', label: 'Auto-Comment & Reply' },
    { key: 'insights', label: 'Read Insights & metrics' }
  ];

  const AUTONOMY_CATEGORIES = ['Achievement', 'Update', 'Milestone', 'Link Share'];

  function defaultRulesFor(id) {
    return {
      cadence: id === 'x' || id === 'th' ? 'Daily' : '3x / week',
      windowStart: '09:00',
      windowEnd: '18:00',
      autonomyEnabled: false,
      autonomyCategories: {
        Achievement: false,
        Update: false,
        Milestone: false,
        'Link Share': false
      }
    };
  }

  function defaultAccounts() {
    const map = {};
    PLATFORMS.forEach(p => {
      map[p.id] = {
        connected: false,
        paused: false,
        handle: '',
        displayName: '',
        profileUrl: '',
        verified: false,
        textOnlyCapable: p.id !== 'ig',
        permissions: { create: true, edit: true, schedule: true, autoComment: true, insights: true },
        rules: defaultRulesFor(p.id)
      };
    });
    return map;
  }

  function defaultMediaLibrary() {
    return [
      {
        id: 'med_1',
        filename: 'studio-whiteboard-architecture.jpg',
        type: 'Photo',
        tags: ['architecture', 'launch', 'behind-the-scenes'],
        collection: 'Product Launches',
        favorite: true,
        authenticOriginal: true,
        previewBg: '#e6efe9',
        previewLabel: 'Original Photo · Studio Whiteboard',
        previewDataUrl: '',
        createdAt: new Date(Date.now() - 86400000 * 3).toISOString()
      },
      {
        id: 'med_2',
        filename: 'founder-desk-demo-clip.mp4',
        type: 'Video',
        tags: ['demo', 'walkthrough', 'update'],
        collection: 'Behind the Scenes',
        favorite: false,
        authenticOriginal: true,
        previewBg: '#ebe7df',
        previewLabel: 'Original Video · 0:34 Demo Clip',
        previewDataUrl: '',
        createdAt: new Date(Date.now() - 86400000 * 2).toISOString()
      },
      {
        id: 'med_3',
        filename: 'team-shipping-milestone.png',
        type: 'Photo',
        tags: ['milestone', 'team', 'release'],
        collection: 'Team',
        favorite: true,
        authenticOriginal: true,
        previewBg: '#e4e8f0',
        previewLabel: 'Original Photo · Team Milestone',
        previewDataUrl: '',
        createdAt: new Date(Date.now() - 86400000).toISOString()
      }
    ];
  }

  function defaultTemplates() {
    return [
      {
        id: 'tpl_1',
        name: 'Launch Announcement',
        category: 'Milestone',
        body: 'We just shipped a new milestone for Personal Social OS: calm scheduling, strict human approval, and authentic-only media.'
      },
      {
        id: 'tpl_2',
        name: 'Weekly Engineering Update',
        category: 'Update',
        body: 'This week we hardened idempotency keys, conservative delivery retries, and per-platform preflight checks.'
      },
      {
        id: 'tpl_3',
        name: 'Quick Link Share',
        category: 'Link Share',
        body: 'Sharing our latest notes on building low-cost, human-in-the-loop social workflows:'
      }
    ];
  }

  function defaultHashtagGroups() {
    return [
      { id: 'hg_1', name: 'Product & AI', tags: '#BuildInPublic #HumanInTheLoop #GeminiAI #SocialOS' },
      { id: 'hg_2', name: 'Engineering', tags: '#SoftwareEngineering #Reliability #Idempotency #WebDev' },
      { id: 'hg_3', name: 'Founder Notes', tags: '#IndieMaker #CalmTech #CreatorTools' }
    ];
  }

  function defaultAiConfig() {
    return {
      primaryProvider: 'Gemini',
      primaryModel: 'gemini-2.5-flash',
      fallbackProvider: 'OpenAI',
      fallbackModel: 'gpt-4o-mini',
      textOnlyLocked: true,
      simulateFallback: false,
      requests: 0,
      tokens: 0,
      lastProvenance: null
    };
  }

  function defaultNotifications() {
    return [
      {
        id: 'notif_seed_1',
        title: 'Human Approval Default Active',
        message: 'All scheduled drafts require explicit human approval unless opt-in autonomy is enabled per platform.',
        severity: 'info',
        read: false,
        timestamp: new Date().toISOString()
      },
      {
        id: 'notif_seed_2',
        title: 'Authentic Media Rule Enforced',
        message: 'Instagram posts require an Authentic Original Photo or Video from your Media Library. No synthetic images allowed.',
        severity: 'warn',
        read: false,
        timestamp: new Date().toISOString()
      }
    ];
  }

  function defaultState() {
    return {
      theme: 'light',
      sessionActive: false,
      profile: {
        name: 'Alex Rivera',
        role: 'Founder & Creator',
        email: 'alex@socialos.local',
        timezone: 'America/Los_Angeles'
      },
      globalPaused: false,
      dryRun: false,
      accounts: defaultAccounts(),
      autoCommentDefaults: {
        enabled: true,
        delayMinutes: 10,
        template: 'Thanks for reading! Drop your thoughts or questions below.'
      },
      mediaLibrary: defaultMediaLibrary(),
      templates: defaultTemplates(),
      hashtagGroups: defaultHashtagGroups(),
      aiConfig: defaultAiConfig(),
      notifications: defaultNotifications(),
      ideas: [
        {
          id: 'idea_1',
          title: 'Why Human-in-the-Loop Beats Fully Autonomous Social Agents',
          notes: 'Highlight brand voice protection, authentic media, and zero-surprise publishing.',
          tags: ['Thought Leadership', 'AI'],
          status: 'Active',
          createdAt: new Date(Date.now() - 86400000 * 2).toISOString()
        },
        {
          id: 'idea_2',
          title: 'Behind the Scenes: Our Zero-Duplicate Queue Architecture',
          notes: 'Explain idempotency keys, conservative status checks, and cross-posting to unserved channels.',
          tags: ['Engineering', 'Architecture'],
          status: 'Active',
          createdAt: new Date(Date.now() - 86400000).toISOString()
        }
      ],
      queue: [],
      audit: []
    };
  }

  function loadState() {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (!raw) return defaultState();
      const parsed = JSON.parse(raw);
      const base = defaultState();
      const merged = {
        ...base,
        ...parsed,
        profile: { ...base.profile, ...(parsed.profile || {}) },
        autoCommentDefaults: { ...base.autoCommentDefaults, ...(parsed.autoCommentDefaults || {}) },
        aiConfig: { ...base.aiConfig, ...(parsed.aiConfig || {}), textOnlyLocked: true },
        accounts: { ...base.accounts }
      };
      PLATFORMS.forEach(p => {
        const savedAcc = (parsed.accounts && parsed.accounts[p.id]) || {};
        merged.accounts[p.id] = {
          ...base.accounts[p.id],
          ...savedAcc,
          textOnlyCapable: p.id === 'ig' ? false : (savedAcc.textOnlyCapable !== undefined ? savedAcc.textOnlyCapable : true),
          permissions: { ...base.accounts[p.id].permissions, ...(savedAcc.permissions || {}) },
          rules: {
            ...defaultRulesFor(p.id),
            ...(savedAcc.rules || {}),
            autonomyCategories: {
              ...defaultRulesFor(p.id).autonomyCategories,
              ...((savedAcc.rules && savedAcc.rules.autonomyCategories) || {})
            }
          }
        };
      });
      if (!Array.isArray(merged.mediaLibrary)) merged.mediaLibrary = base.mediaLibrary;
      if (!Array.isArray(merged.templates)) merged.templates = base.templates;
      if (!Array.isArray(merged.hashtagGroups)) merged.hashtagGroups = base.hashtagGroups;
      if (!Array.isArray(merged.notifications)) merged.notifications = base.notifications;
      if (!Array.isArray(merged.ideas)) merged.ideas = base.ideas;
      if (!Array.isArray(merged.queue)) merged.queue = [];
      if (!Array.isArray(merged.audit)) merged.audit = [];
      return merged;
    } catch (e) {
      return defaultState();
    }
  }

  function saveState(state) {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(state));
  }

  function applyTheme(theme) {
    document.documentElement.setAttribute('data-theme', theme === 'dark' ? 'dark' : 'light');
  }

  function uid(prefix) {
    return (prefix || 'id') + '_' + Math.random().toString(36).slice(2, 8) + Date.now().toString(36).slice(-4);
  }

  function escapeHtml(str) {
    return String(str == null ? '' : str)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  function computeIdempotencyKey(text, destinations, scheduledAt) {
    const normalized = String(text || '').trim().toLowerCase().replace(/\s+/g, ' ');
    const destStr = (destinations || []).slice().sort().join(',');
    const slotStr = String(scheduledAt || 'now').trim();
    const input = normalized + '|' + destStr + '|' + slotStr;
    let hash = 2166136261;
    for (let i = 0; i < input.length; i++) {
      hash ^= input.charCodeAt(i);
      hash = Math.imul(hash, 16777619);
    }
    return 'IDEMP-' + (hash >>> 0).toString(16).toUpperCase().padStart(8, '0');
  }

  function addAudit(action, detail, category, meta) {
    const state = loadState();
    state.audit.unshift({
      id: uid('aud'),
      timestamp: new Date().toISOString(),
      action: action || 'Event',
      category: category || 'General',
      detail: detail || '',
      meta: meta || null
    });
    if (state.audit.length > 250) state.audit.length = 250;
    saveState(state);
  }

  function addNotification(title, message, severity) {
    const state = loadState();
    state.notifications.unshift({
      id: uid('notif'),
      title: title || 'Notification',
      message: message || '',
      severity: severity || 'info',
      read: false,
      timestamp: new Date().toISOString()
    });
    if (state.notifications.length > 60) state.notifications.length = 60;
    saveState(state);
  }

  function toggleTheme() {
    const state = loadState();
    state.theme = state.theme === 'dark' ? 'light' : 'dark';
    saveState(state);
    applyTheme(state.theme);
    addAudit('Theme Changed', 'Switched to ' + state.theme + ' mode', 'Pause/Rule');
    renderTopbar();
  }

  function toggleGlobalPause() {
    const state = loadState();
    state.globalPaused = !state.globalPaused;
    saveState(state);
    addAudit('Global Pause', state.globalPaused ? 'All publishing paused globally' : 'Global pause lifted', 'Pause/Rule');
    addNotification(
      state.globalPaused ? 'Global Pause Enabled' : 'Global Pause Lifted',
      state.globalPaused ? 'All automated and scheduled publishing is paused.' : 'Publishing has resumed per platform rules.',
      state.globalPaused ? 'warn' : 'info'
    );
    window.dispatchEvent(new CustomEvent('app:state-updated'));
    renderTopbar();
  }

  function logOut() {
    const state = loadState();
    state.sessionActive = false;
    saveState(state);
    addAudit('Session Ended', 'User logged out', 'General');
    window.location.href = 'index.html';
  }

  function openModal(title, bodyHtml, footerHtml) {
    let backdrop = document.getElementById('app-modal-backdrop');
    if (!backdrop) {
      backdrop = document.createElement('div');
      backdrop.id = 'app-modal-backdrop';
      backdrop.className = 'modal-backdrop';
      document.body.appendChild(backdrop);
    }
    backdrop.innerHTML = `
      <div class="modal-card" role="dialog" aria-modal="true" aria-label="${escapeHtml(title)}">
        <div class="modal-header">
          <h3>${escapeHtml(title)}</h3>
          <button type="button" class="icon-btn" id="modal-close-x" aria-label="Close modal">✕</button>
        </div>
        <div class="modal-body">${bodyHtml}</div>
        ${footerHtml ? `<div class="modal-footer">${footerHtml}</div>` : ''}
      </div>
    `;
    backdrop.classList.add('open');
    document.getElementById('modal-close-x').onclick = closeModal;
    backdrop.onclick = (e) => { if (e.target === backdrop) closeModal(); };
  }

  function closeModal() {
    const backdrop = document.getElementById('app-modal-backdrop');
    if (backdrop) backdrop.classList.remove('open');
  }

  function openNotificationsModal() {
    const state = loadState();
    const listHtml = state.notifications.length
      ? state.notifications.map(n => `
          <div class="notif-item ${n.read ? '' : 'unread'} ${escapeHtml(n.severity || 'info')}">
            <div>
              <strong>${escapeHtml(n.title)}</strong>
              <p class="muted" style="margin:4px 0 0;">${escapeHtml(n.message)}</p>
              <span class="mono" style="font-size:11px;color:var(--text-secondary);">${new Date(n.timestamp).toLocaleString()}</span>
            </div>
          </div>
        `).join('')
      : '<p class="muted">No operational notifications.</p>';

    openModal(
      'Notifications (Non-Secret)',
      `<div class="policy-banner" style="margin-bottom:12px;">
        <span>Operational alerts only — tokens, API keys, and credentials are never stored or displayed here.</span>
      </div>
      <div class="notif-list">${listHtml}</div>`,
      `<button type="button" class="btn-secondary" id="notif-mark-read">Mark all read</button>
       <button type="button" class="btn-secondary" id="notif-clear-read">Clear read</button>
       <button type="button" class="btn-primary" id="notif-done">Done</button>`
    );

    const markBtn = document.getElementById('notif-mark-read');
    if (markBtn) markBtn.onclick = () => {
      const s = loadState();
      s.notifications.forEach(n => { n.read = true; });
      saveState(s);
      renderTopbar();
      openNotificationsModal();
    };
    const clearBtn = document.getElementById('notif-clear-read');
    if (clearBtn) clearBtn.onclick = () => {
      const s = loadState();
      s.notifications = s.notifications.filter(n => !n.read);
      saveState(s);
      renderTopbar();
      openNotificationsModal();
    };
    const doneBtn = document.getElementById('notif-done');
    if (doneBtn) doneBtn.onclick = closeModal;
  }

  function openManageAccountModal(platformId) {
    const p = PLATFORMS.find(item => item.id === platformId);
    if (!p) return;
    const state = loadState();
    const acc = state.accounts[p.id];
    const isIg = p.id === 'ig';

    const permRows = PERMISSION_LABELS.map(perm => `
      <label class="check-row">
        <input type="checkbox" data-perm="${perm.key}" ${acc.permissions[perm.key] ? 'checked' : ''} />
        <span>${escapeHtml(perm.label)}</span>
      </label>
    `).join('');

    openModal(
      'Manage Account: ' + p.name,
      `
        <div class="form-stack">
          <div class="field-group">
            <label>Handle</label>
            <input type="text" id="mgr-handle" value="${escapeHtml(acc.handle)}" placeholder="${escapeHtml(p.placeholder)}" />
          </div>
          <div class="field-group">
            <label>Display Name</label>
            <input type="text" id="mgr-name" value="${escapeHtml(acc.displayName)}" placeholder="${escapeHtml(state.profile.name)}" />
          </div>
          <label class="check-row">
            <input type="checkbox" id="mgr-paused" ${acc.paused ? 'checked' : ''} />
            <span>Pause this platform without disconnecting</span>
          </label>
          <label class="check-row">
            <input type="checkbox" id="mgr-textonly" ${acc.textOnlyCapable ? 'checked' : ''} ${isIg ? 'disabled' : ''} />
            <span>Text-only posting capable ${isIg ? '(Blocked: Instagram requires Authentic Original media)' : ''}</span>
          </label>
          <div class="field-group" style="margin-top:8px;">
            <label>Granted Scopes & Permissions</label>
            <div class="form-stack">${permRows}</div>
          </div>
        </div>
      `,
      `
        <button type="button" class="btn-secondary" id="mgr-disconnect" style="color:var(--danger);">Disconnect</button>
        <button type="button" class="btn-primary" id="mgr-save">Save Account Settings</button>
      `
    );

    document.getElementById('mgr-save').onclick = () => {
      const s = loadState();
      const target = s.accounts[p.id];
      const wasPaused = target.paused;
      target.handle = document.getElementById('mgr-handle').value.trim();
      target.displayName = document.getElementById('mgr-name').value.trim();
      target.paused = document.getElementById('mgr-paused').checked;
      target.textOnlyCapable = isIg ? false : document.getElementById('mgr-textonly').checked;
      document.querySelectorAll('#app-modal-backdrop input[data-perm]').forEach(cb => {
        target.permissions[cb.getAttribute('data-perm')] = cb.checked;
      });
      saveState(s);
      addAudit('Account Updated', p.name + ' settings updated' + (target.paused !== wasPaused ? (target.paused ? ' (Paused)' : ' (Resumed)') : ''), 'Pause/Rule');
      if (target.paused && !wasPaused) {
        addNotification(p.name + ' Paused', p.name + ' was paused without disconnecting.', 'warn');
      }
      closeModal();
      window.dispatchEvent(new CustomEvent('app:state-updated'));
      openAccountsModal();
    };

    document.getElementById('mgr-disconnect').onclick = () => {
      const s = loadState();
      s.accounts[p.id].connected = false;
      s.accounts[p.id].paused = false;
      saveState(s);
      addAudit('Account Disconnected', p.name + ' disconnected by user', 'Pause/Rule');
      addNotification(p.name + ' Disconnected', p.name + ' was disconnected. Reconnect in My Accounts.', 'danger');
      closeModal();
      window.dispatchEvent(new CustomEvent('app:state-updated'));
      openAccountsModal();
    };
  }

  function openAccountsModal() {
    const state = loadState();
    const rows = PLATFORMS.map(p => {
      const acc = state.accounts[p.id];
      const statusText = !acc.connected
        ? 'Not connected'
        : acc.paused
          ? 'Paused (Connected)'
          : 'Connected · ' + (acc.handle || p.placeholder);
      return `
        <div class="account-row">
          <div>
            <strong>${escapeHtml(p.name)}</strong>
            <div class="muted">${escapeHtml(statusText)}</div>
          </div>
          <div style="display:flex;gap:8px;">
            ${acc.connected
              ? `<button type="button" class="btn-secondary btn-sm" data-manage="${p.id}">Manage</button>`
              : `<a class="btn-primary btn-sm" href="setup.html">Setup</a>`}
          </div>
        </div>
      `;
    }).join('');

    openModal(
      'My Accounts',
      `<div class="form-stack">${rows}</div>`,
      `<a class="btn-secondary" href="setup.html">Open Setup Wizard</a>
       <button type="button" class="btn-primary" id="acc-close-btn">Done</button>`
    );

    document.querySelectorAll('#app-modal-backdrop [data-manage]').forEach(btn => {
      btn.onclick = () => openManageAccountModal(btn.getAttribute('data-manage'));
    });
    const closeBtn = document.getElementById('acc-close-btn');
    if (closeBtn) closeBtn.onclick = closeModal;
  }

  function openProfileModal() {
    const state = loadState();
    openModal(
      'Profile Settings',
      `
        <div class="form-stack">
          <div class="field-group">
            <label>Full Name</label>
            <input type="text" id="prof-name" value="${escapeHtml(state.profile.name)}" />
          </div>
          <div class="field-group">
            <label>Role / Byline</label>
            <input type="text" id="prof-role" value="${escapeHtml(state.profile.role)}" />
          </div>
          <div class="field-group">
            <label>Email</label>
            <input type="email" id="prof-email" value="${escapeHtml(state.profile.email)}" />
          </div>
          <div class="field-group">
            <label>Timezone</label>
            <input type="text" id="prof-tz" value="${escapeHtml(state.profile.timezone)}" />
          </div>
        </div>
      `,
      `<button type="button" class="btn-primary" id="prof-save">Save Profile</button>`
    );
    document.getElementById('prof-save').onclick = () => {
      const s = loadState();
      s.profile.name = document.getElementById('prof-name').value.trim() || s.profile.name;
      s.profile.role = document.getElementById('prof-role').value.trim() || s.profile.role;
      s.profile.email = document.getElementById('prof-email').value.trim() || s.profile.email;
      s.profile.timezone = document.getElementById('prof-tz').value.trim() || s.profile.timezone;
      saveState(s);
      addAudit('Profile Updated', 'Updated profile settings for ' + s.profile.name, 'General');
      closeModal();
      renderTopbar();
      window.dispatchEvent(new CustomEvent('app:state-updated'));
    };
  }

  function renderTopbar(activePage) {
    const root = document.getElementById('topbar-root');
    if (!root) return;
    const state = loadState();
    applyTheme(state.theme);
    const unreadCount = (state.notifications || []).filter(n => !n.read).length;

    root.innerHTML = `
      <header class="topbar">
        <div class="topbar-inner">
          <a class="brand" href="${state.sessionActive ? 'workspace.html' : 'index.html'}">
            <span class="brand-mark">OS</span>
            <span class="brand-text">
              <strong>Personal Social OS</strong>
              <small>${escapeHtml(state.profile.name)}</small>
            </span>
          </a>
          <div class="topbar-actions">
            ${state.globalPaused ? '<span class="pill warn">Global Pause ON</span>' : ''}
            ${state.dryRun ? '<span class="pill">Dry-Run</span>' : ''}
            <button type="button" class="notif-btn" id="topbar-notif-btn" aria-label="Notifications">
              <span>Alerts</span>
              ${unreadCount > 0 ? `<span class="notif-badge">${unreadCount}</span>` : ''}
            </button>
            <div class="menu-wrap">
              <button type="button" class="icon-btn menu-trigger" id="topbar-menu-btn" aria-label="Menu" aria-expanded="false">
                <svg width="18" height="18" viewBox="0 0 18 18" fill="none" aria-hidden="true">
                  <path d="M2.5 4.5H15.5M2.5 9H15.5M2.5 13.5H15.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
                </svg>
              </button>
              <div class="dropdown-menu" id="topbar-dropdown" role="menu">
                <button type="button" class="dropdown-item" id="menu-accounts">My Accounts</button>
                <button type="button" class="dropdown-item" id="menu-theme">${state.theme === 'dark' ? 'Light Mode' : 'Dark Mode'}</button>
                <button type="button" class="dropdown-item" id="menu-profile">Profile Settings</button>
                <button type="button" class="dropdown-item" id="menu-pause">${state.globalPaused ? 'Resume Global Pause' : 'Global Pause'}</button>
                <hr class="menu-sep" />
                <button type="button" class="dropdown-item danger" id="menu-logout">Log out</button>
              </div>
            </div>
          </div>
        </div>
      </header>
    `;

    const notifBtn = document.getElementById('topbar-notif-btn');
    if (notifBtn) notifBtn.onclick = openNotificationsModal;

    const menuBtn = document.getElementById('topbar-menu-btn');
    const dropdown = document.getElementById('topbar-dropdown');
    if (menuBtn && dropdown) {
      menuBtn.onclick = (e) => {
        e.stopPropagation();
        const open = dropdown.classList.toggle('open');
        menuBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
      };
      document.addEventListener('click', () => {
        dropdown.classList.remove('open');
        menuBtn.setAttribute('aria-expanded', 'false');
      }, { once: true });
    }

    const accBtn = document.getElementById('menu-accounts');
    if (accBtn) accBtn.onclick = () => { dropdown.classList.remove('open'); openAccountsModal(); };
    const themeBtn = document.getElementById('menu-theme');
    if (themeBtn) themeBtn.onclick = () => { dropdown.classList.remove('open'); toggleTheme(); };
    const profBtn = document.getElementById('menu-profile');
    if (profBtn) profBtn.onclick = () => { dropdown.classList.remove('open'); openProfileModal(); };
    const pauseBtn = document.getElementById('menu-pause');
    if (pauseBtn) pauseBtn.onclick = () => { dropdown.classList.remove('open'); toggleGlobalPause(); };
    const outBtn = document.getElementById('menu-logout');
    if (outBtn) outBtn.onclick = () => { dropdown.classList.remove('open'); logOut(); };
  }

  window.App = {
    PLATFORMS,
    PLATFORM_LIMITS,
    PERMISSION_LABELS,
    AUTONOMY_CATEGORIES,
    loadState,
    saveState,
    applyTheme,
    uid,
    escapeHtml,
    computeIdempotencyKey,
    addAudit,
    addNotification,
    renderTopbar,
    openModal,
    closeModal,
    openNotificationsModal,
    openAccountsModal,
    openManageAccountModal,
    openProfileModal,
    toggleTheme,
    toggleGlobalPause,
    logOut
  };
})();
