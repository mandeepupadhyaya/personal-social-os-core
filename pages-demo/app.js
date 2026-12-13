(function () {
  const STORAGE_KEY = 'social_media_agent_v2';

  const PLATFORMS = [
    { id: 'li', name: 'LinkedIn', prefix: 'linkedin.com/in/', placeholder: '@alexrivera' },
    { id: 'x', name: 'X (Twitter)', prefix: 'x.com/', placeholder: '@alexrivera' },
    { id: 'ig', name: 'Instagram', prefix: 'instagram.com/', placeholder: '@alexrivera' },
    { id: 'th', name: 'Threads', prefix: 'threads.net/', placeholder: '@alexrivera' },
    { id: 'fb', name: 'Facebook', prefix: 'facebook.com/', placeholder: '@alexrivera' }
  ];

  const PERMISSION_LABELS = [
    { key: 'create', label: 'Create & Publish posts' },
    { key: 'edit', label: 'Edit & Update captions' },
    { key: 'schedule', label: 'Schedule & Queue items' },
    { key: 'autoComment', label: 'Auto-Comment & Reply' },
    { key: 'insights', label: 'Read Insights & metrics' }
  ];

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
        permissions: { create: true, edit: true, schedule: true, autoComment: true, insights: true }
      };
    });
    return map;
  }

  function defaultState() {
    return {
      theme: 'light',
      sessionActive: false,
      profile: { displayName: 'Alex Rivera', primaryHandle: '@alexrivera' },
      globalPaused: false,
      dryRun: false,
      accounts: defaultAccounts(),
      autoCommentDefaults: {
        li: { firstComment: true, autoReply: false, template: 'Full write-up and source links in the thread below.' },
        x: { firstComment: true, autoReply: true, template: 'Bookmarking the repo and changelog here.' },
        ig: { firstComment: true, autoReply: false, template: 'Details and behind-the-scenes notes in bio.' },
        th: { firstComment: false, autoReply: true, template: 'Happy to share the setup if helpful.' },
        fb: { firstComment: false, autoReply: false, template: 'Read the full update at the link.' }
      },
      ideas: [
        { id: 'idea-1', title: 'v2.4 Shipped: Zero-Config Local Workspace', category: 'Achievement', notes: 'Highlight 40% faster build times and editorial UI.' },
        { id: 'idea-2', title: 'Why Human-in-the-Loop Preflight Matters', category: 'Update', notes: 'Share checklist for authentic media and platform rules.' },
        { id: 'idea-3', title: '1,000th Community Contributor Milestone', category: 'Milestone', notes: 'Thank contributors and link release notes.' }
      ],
      queue: [],
      audit: [
        { id: 'aud-1', ts: 'Initialized', actor: 'System', action: 'Workspace initialized with local-first state.' }
      ]
    };
  }

  function loadState() {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (!raw) return defaultState();
      const parsed = JSON.parse(raw);
      const base = defaultState();
      const merged = Object.assign({}, base, parsed);
      merged.profile = Object.assign({}, base.profile, parsed.profile || {});
      merged.accounts = Object.assign({}, base.accounts, parsed.accounts || {});
      merged.autoCommentDefaults = Object.assign({}, base.autoCommentDefaults, parsed.autoCommentDefaults || {});
      return merged;
    } catch (e) {
      return defaultState();
    }
  }

  let state = loadState();
  let onStateChange = null;

  function applyTheme(theme) {
    document.documentElement.dataset.theme = theme === 'dark' ? 'dark' : 'light';
  }
  applyTheme(state.theme);

  function saveState(next) {
    if (next) state = next;
    applyTheme(state.theme);
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(state));
    } catch (e) {}
    if (typeof onStateChange === 'function') onStateChange(state);
  }

  function addAudit(action, actor) {
    const now = new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    state.audit.unshift({ id: 'aud-' + Date.now(), ts: now, actor: actor || 'User', action });
    if (state.audit.length > 50) state.audit = state.audit.slice(0, 50);
  }

  function connectedCount() {
    return PLATFORMS.filter(p => state.accounts[p.id] && state.accounts[p.id].connected).length;
  }

  function escapeHtml(str) {
    return String(str || '').replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  // Modal state
  let modalState = { type: null, platformId: null, step: 1, code: '482910', draft: {} };

  function ensureModalRoot() {
    let root = document.getElementById('sa-modal-root');
    if (!root) {
      root = document.createElement('div');
      root.id = 'sa-modal-root';
      document.body.appendChild(root);
    }
    return root;
  }

  function closeModal() {
    modalState = { type: null, platformId: null, step: 1, code: '482910', draft: {} };
    const root = document.getElementById('sa-modal-root');
    if (root) root.innerHTML = '';
  }

  function openSetupModal(platformId) {
    const p = PLATFORMS.find(x => x.id === platformId);
    if (!p) return;
    const code = String(Math.floor(100000 + Math.random() * 900000));
    const existing = state.accounts[platformId] || {};
    modalState = {
      type: 'setup',
      platformId,
      step: 1,
      code,
      draft: {
        handle: existing.handle || state.profile.primaryHandle || p.placeholder,
        displayName: existing.displayName || state.profile.displayName || 'Alex Rivera',
        profileUrl: existing.profileUrl || (p.prefix + (state.profile.primaryHandle || 'alexrivera').replace(/^@/, '')),
        enteredCode: '',
        permissions: Object.assign({ create: true, edit: true, schedule: true, autoComment: true, insights: true }, existing.permissions || {})
      }
    };
    renderModal();
  }

  function openManageModal(platformId) {
    modalState = { type: 'manage', platformId, step: 1, code: '', draft: {} };
    renderModal();
  }

  function openProfileModal() {
    modalState = {
      type: 'profile',
      platformId: null,
      step: 1,
      code: '',
      draft: {
        displayName: state.profile.displayName || '',
        primaryHandle: state.profile.primaryHandle || ''
      }
    };
    renderModal();
  }

  function renderModal() {
    const root = ensureModalRoot();
    if (!modalState.type) {
      root.innerHTML = '';
      return;
    }

    if (modalState.type === 'profile') {
      root.innerHTML =
        '<div class="modal-backdrop open" id="sa-backdrop">' +
          '<div class="modal-dialog" role="dialog" aria-modal="true">' +
            '<div class="modal-header">' +
              '<div><div class="eyebrow">Profile Settings</div><h3 class="display-title" style="font-size:1.5rem;margin-top:4px;">Editorial Identity</h3></div>' +
              '<button class="btn btn-secondary btn-sm" id="sa-close-modal" type="button">Close</button>' +
            '</div>' +
            '<div class="field"><label>Display Name</label><input class="input" id="sa-prof-name" value="' + escapeHtml(modalState.draft.displayName) + '"></div>' +
            '<div class="field"><label>Primary Handle</label><input class="input" id="sa-prof-handle" value="' + escapeHtml(modalState.draft.primaryHandle) + '"></div>' +
            '<div style="display:flex;justify-content:flex-end;gap:10px;margin-top:16px;">' +
              '<button class="btn btn-secondary" id="sa-cancel-modal" type="button">Cancel</button>' +
              '<button class="btn btn-primary" id="sa-save-profile" type="button">Save Profile</button>' +
            '</div>' +
          '</div>' +
        '</div>';
      document.getElementById('sa-close-modal').onclick = closeModal;
      document.getElementById('sa-cancel-modal').onclick = closeModal;
      document.getElementById('sa-save-profile').onclick = function () {
        state.profile.displayName = document.getElementById('sa-prof-name').value.trim() || 'Alex Rivera';
        state.profile.primaryHandle = document.getElementById('sa-prof-handle').value.trim() || '@alexrivera';
        addAudit('Updated profile identity (' + state.profile.primaryHandle + ').');
        saveState();
        closeModal();
      };
      return;
    }

    const p = PLATFORMS.find(x => x.id === modalState.platformId);
    const acc = state.accounts[modalState.platformId];

    if (modalState.type === 'manage') {
      const permsHtml = PERMISSION_LABELS.map(item =>
        '<div class="check-row ' + (acc.permissions[item.key] ? 'ok' : '') + '">' +
          '<span>' + (acc.permissions[item.key] ? '✓' : '—') + '</span>' +
          '<span>' + escapeHtml(item.label) + '</span>' +
        '</div>'
      ).join('');
      root.innerHTML =
        '<div class="modal-backdrop open" id="sa-backdrop">' +
          '<div class="modal-dialog" role="dialog" aria-modal="true">' +
            '<div class="modal-header">' +
              '<div><div class="eyebrow">Manage Account</div><h3 class="display-title" style="font-size:1.55rem;margin-top:4px;">' + escapeHtml(p.name) + '</h3></div>' +
              '<button class="btn btn-secondary btn-sm" id="sa-close-modal" type="button">Close</button>' +
            '</div>' +
            '<div class="card" style="padding:14px;margin-bottom:14px;">' +
              '<div class="mono-label">Connected Handle</div>' +
              '<div style="font-weight:600;margin-top:2px;">' + escapeHtml(acc.displayName) + ' (' + escapeHtml(acc.handle) + ')</div>' +
              '<div class="muted" style="font-size:12.5px;margin-top:2px;">' + escapeHtml(acc.profileUrl) + '</div>' +
            '</div>' +
            '<div class="mono-label" style="margin-bottom:8px;">Granted Permissions</div>' +
            '<div class="list-stack" style="gap:6px;margin-bottom:18px;">' + permsHtml + '</div>' +
            '<div style="display:flex;justify-content:space-between;gap:10px;flex-wrap:wrap;">' +
              '<button class="btn btn-danger btn-sm" id="sa-disconnect-acc" type="button">Disconnect</button>' +
              '<button class="btn ' + (acc.paused ? 'btn-accent' : 'btn-secondary') + ' btn-sm" id="sa-toggle-pause-acc" type="button">' + (acc.paused ? 'Resume Platform' : 'Pause Platform') + '</button>' +
            '</div>' +
          '</div>' +
        '</div>';
      document.getElementById('sa-close-modal').onclick = closeModal;
      document.getElementById('sa-toggle-pause-acc').onclick = function () {
        acc.paused = !acc.paused;
        addAudit((acc.paused ? 'Paused ' : 'Resumed ') + p.name + ' (' + acc.handle + ').');
        saveState();
        renderModal();
      };
      document.getElementById('sa-disconnect-acc').onclick = function () {
        acc.connected = false;
        acc.verified = false;
        acc.paused = false;
        addAudit('Disconnected ' + p.name + '.');
        saveState();
        closeModal();
      };
      return;
    }

    // 3-step Setup Modal
    const step = modalState.step;
    let bodyHtml = '';
    if (step === 1) {
      bodyHtml =
        '<div class="field"><label>Account Handle</label><input class="input" id="sa-step1-handle" value="' + escapeHtml(modalState.draft.handle) + '"></div>' +
        '<div class="field"><label>Display Name</label><input class="input" id="sa-step1-name" value="' + escapeHtml(modalState.draft.displayName) + '"></div>' +
        '<div class="field"><label>Profile URL</label><input class="input" id="sa-step1-url" value="' + escapeHtml(modalState.draft.profileUrl) + '"></div>' +
        '<div style="display:flex;justify-content:flex-end;gap:10px;margin-top:16px;">' +
          '<button class="btn btn-secondary" id="sa-cancel-modal" type="button">Cancel</button>' +
          '<button class="btn btn-primary" id="sa-step1-next" type="button">Continue to Verify →</button>' +
        '</div>';
    } else if (step === 2) {
      bodyHtml =
        '<p class="muted" style="font-size:13.5px;margin-top:0;">Confirm ownership of <strong>' + escapeHtml(modalState.draft.handle) + '</strong> using the 6-digit verification code below.</p>' +
        '<div class="code-box">' + modalState.code + '</div>' +
        '<div style="display:flex;gap:8px;margin-bottom:14px;">' +
          '<button class="btn btn-secondary btn-sm" id="sa-copy-code" type="button">Copy Code</button>' +
          '<button class="btn btn-accent btn-sm" id="sa-instant-verify" type="button">Instant Verify</button>' +
        '</div>' +
        '<div class="field"><label>Enter 6-Digit Code</label><input class="input" id="sa-step2-code" maxlength="6" placeholder="000000" value="' + escapeHtml(modalState.draft.enteredCode) + '"></div>' +
        '<div id="sa-step2-err" class="muted" style="font-size:12.5px;color:var(--danger);min-height:18px;"></div>' +
        '<div style="display:flex;justify-content:space-between;gap:10px;margin-top:10px;">' +
          '<button class="btn btn-secondary" id="sa-step2-back" type="button">← Back</button>' +
          '<button class="btn btn-primary" id="sa-step2-next" type="button">Verify & Continue →</button>' +
        '</div>';
    } else {
      const checks = PERMISSION_LABELS.map(item =>
        '<label class="check-row ok" style="cursor:pointer;">' +
          '<input type="checkbox" class="sa-perm-chk" data-key="' + item.key + '" ' + (modalState.draft.permissions[item.key] ? 'checked' : '') + '>' +
          '<span>' + escapeHtml(item.label) + '</span>' +
        '</label>'
      ).join('');
      bodyHtml =
        '<p class="muted" style="font-size:13.5px;margin-top:0;">Grant full agent access for <strong>' + escapeHtml(p.name) + '</strong>.</p>' +
        '<div class="list-stack" style="gap:8px;margin-bottom:18px;">' + checks + '</div>' +
        '<div style="display:flex;justify-content:space-between;gap:10px;">' +
          '<button class="btn btn-secondary" id="sa-step3-back" type="button">← Back</button>' +
          '<button class="btn btn-primary" id="sa-step3-finish" type="button">Grant Full Access & Connect</button>' +
        '</div>';
    }

    root.innerHTML =
      '<div class="modal-backdrop open" id="sa-backdrop">' +
        '<div class="modal-dialog" role="dialog" aria-modal="true">' +
          '<div class="modal-header">' +
            '<div><div class="eyebrow">Connect ' + escapeHtml(p.name) + '</div><h3 class="display-title" style="font-size:1.5rem;margin-top:4px;">Per-App Verification</h3></div>' +
            '<button class="btn btn-secondary btn-sm" id="sa-close-modal" type="button">Close</button>' +
          '</div>' +
          '<div class="step-bar">' +
            '<div class="step-pill ' + (step === 1 ? 'active' : '') + '">1. Enter Account</div>' +
            '<div class="step-pill ' + (step === 2 ? 'active' : '') + '">2. Verify Account</div>' +
            '<div class="step-pill ' + (step === 3 ? 'active' : '') + '">3. Full Access</div>' +
          '</div>' +
          bodyHtml +
        '</div>' +
      '</div>';

    document.getElementById('sa-close-modal').onclick = closeModal;
    if (step === 1) {
      document.getElementById('sa-cancel-modal').onclick = closeModal;
      document.getElementById('sa-step1-next').onclick = function () {
        modalState.draft.handle = document.getElementById('sa-step1-handle').value.trim() || p.placeholder;
        modalState.draft.displayName = document.getElementById('sa-step1-name').value.trim() || state.profile.displayName;
        modalState.draft.profileUrl = document.getElementById('sa-step1-url').value.trim() || p.prefix;
        modalState.step = 2;
        renderModal();
      };
    } else if (step === 2) {
      document.getElementById('sa-copy-code').onclick = function () {
        if (navigator.clipboard) navigator.clipboard.writeText(modalState.code).catch(function () {});
        document.getElementById('sa-step2-code').value = modalState.code;
        modalState.draft.enteredCode = modalState.code;
      };
      document.getElementById('sa-instant-verify').onclick = function () {
        modalState.draft.enteredCode = modalState.code;
        modalState.step = 3;
        renderModal();
      };
      document.getElementById('sa-step2-back').onclick = function () {
        modalState.step = 1;
        renderModal();
      };
      document.getElementById('sa-step2-next').onclick = function () {
        const val = document.getElementById('sa-step2-code').value.trim();
        if (val !== modalState.code) {
          document.getElementById('sa-step2-err').textContent = 'Code does not match. Use Instant Verify or enter ' + modalState.code + '.';
          return;
        }
        modalState.draft.enteredCode = val;
        modalState.step = 3;
        renderModal();
      };
    } else {
      document.getElementById('sa-step3-back').onclick = function () {
        modalState.step = 2;
        renderModal();
      };
      document.getElementById('sa-step3-finish').onclick = function () {
        document.querySelectorAll('.sa-perm-chk').forEach(function (chk) {
          modalState.draft.permissions[chk.dataset.key] = chk.checked;
        });
        state.accounts[modalState.platformId] = {
          connected: true,
          paused: false,
          handle: modalState.draft.handle,
          displayName: modalState.draft.displayName,
          profileUrl: modalState.draft.profileUrl,
          verified: true,
          permissions: modalState.draft.permissions
        };
        addAudit('Verified and connected ' + p.name + ' (' + modalState.draft.handle + ').');
        saveState();
        closeModal();
      };
    }
  }

  let accountsExpanded = true;
  let dropdownOpen = false;

  function renderTopbar(containerId, opts) {
    const el = document.getElementById(containerId);
    if (!el) return;
    opts = opts || {};
    const count = connectedCount();

    const accountsRows = PLATFORMS.map(p => {
      const acc = state.accounts[p.id];
      const isConn = acc && acc.connected;
      return (
        '<div class="menu-account-row ' + (isConn ? 'connected' : '') + '">' +
          '<div><strong>' + escapeHtml(p.name) + '</strong>' +
            (isConn ? '<div class="muted" style="font-size:11.5px;">' + escapeHtml(acc.handle) + (acc.paused ? ' · Paused' : '') + '</div>' : '') +
          '</div>' +
          '<button class="btn btn-sm ' + (isConn ? 'btn-accent' : 'btn-secondary') + ' sa-menu-acc-btn" data-pid="' + p.id + '" data-mode="' + (isConn ? 'manage' : 'setup') + '" type="button">' +
            (isConn ? 'Manage' : 'Setup') +
          '</button>' +
        '</div>'
      );
    }).join('');

    const statusHtml = opts.showStatus
      ? '<span class="status-pill ok">' + count + ' / 5 Connected</span>' +
        '<span class="status-pill ' + (state.globalPaused ? 'paused' : 'ok') + '">' + (state.globalPaused ? 'Global Pause: ON' : 'Agent Active') + '</span>'
      : '';

    el.innerHTML =
      '<header class="topbar">' +
        '<div class="topbar-inner">' +
          '<a href="' + (state.sessionActive ? 'workspace.html' : 'index.html') + '" class="wordmark">SOCIAL MEDIA AGENT</a>' +
          '<div class="topbar-right">' +
            statusHtml +
            '<button class="menu-icon-btn" id="sa-menu-btn" type="button" aria-label="Account and workspace settings" aria-expanded="' + (dropdownOpen ? 'true' : 'false') + '">' +
              '<svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" aria-hidden="true">' +
                '<line x1="2.5" y1="4.5" x2="15.5" y2="4.5"></line>' +
                '<line x1="2.5" y1="9" x2="15.5" y2="9"></line>' +
                '<line x1="2.5" y1="13.5" x2="15.5" y2="13.5"></line>' +
              '</svg>' +
            '</button>' +
            '<div class="menu-dropdown ' + (dropdownOpen ? 'open' : '') + '" id="sa-menu-dropdown">' +
              '<div class="menu-section">' +
                '<div style="font-weight:600;font-size:14px;">' + escapeHtml(state.profile.displayName) + '</div>' +
                '<div class="muted" style="font-size:12.5px;">' + escapeHtml(state.profile.primaryHandle) + '</div>' +
              '</div>' +
              '<div class="menu-divider"></div>' +
              '<button class="menu-row" id="sa-toggle-theme" type="button">' +
                '<span>Dark Mode</span>' +
                '<span class="switch-pill ' + (state.theme === 'dark' ? 'on' : '') + '">' + (state.theme === 'dark' ? 'ON' : 'OFF') + '</span>' +
              '</button>' +
              '<button class="menu-row" id="sa-open-profile" type="button">' +
                '<span>Profile Settings</span><span class="muted">Edit</span>' +
              '</button>' +
              '<button class="menu-row" id="sa-toggle-pause" type="button">' +
                '<span>Global Pause</span>' +
                '<span class="switch-pill ' + (state.globalPaused ? 'on' : '') + '">' + (state.globalPaused ? 'PAUSED' : 'ACTIVE') + '</span>' +
              '</button>' +
              '<div class="menu-divider"></div>' +
              '<button class="menu-row" id="sa-toggle-accounts" type="button">' +
                '<span style="font-weight:600;">My Accounts</span>' +
                '<span class="mono-label">' + count + '/5 ' + (accountsExpanded ? '▾' : '▸') + '</span>' +
              '</button>' +
              (accountsExpanded ? '<div class="menu-accordion-body">' + accountsRows + '</div>' : '') +
              '<div class="menu-divider"></div>' +
              '<button class="menu-row" id="sa-logout-btn" type="button" style="color:var(--danger);">' +
                '<span>Log out</span><span class="mono-label" style="color:var(--danger);">Exit</span>' +
              '</button>' +
            '</div>' +
          '</div>' +
        '</div>' +
      '</header>';

    const menuBtn = document.getElementById('sa-menu-btn');
    const dropdown = document.getElementById('sa-menu-dropdown');
    menuBtn.onclick = function (e) {
      e.stopPropagation();
      dropdownOpen = !dropdownOpen;
      dropdown.classList.toggle('open', dropdownOpen);
      menuBtn.setAttribute('aria-expanded', dropdownOpen ? 'true' : 'false');
    };
    document.getElementById('sa-toggle-theme').onclick = function (e) {
      e.stopPropagation();
      state.theme = state.theme === 'dark' ? 'light' : 'dark';
      saveState();
    };
    document.getElementById('sa-open-profile').onclick = function () {
      dropdownOpen = false;
      openProfileModal();
    };
    document.getElementById('sa-toggle-pause').onclick = function (e) {
      e.stopPropagation();
      state.globalPaused = !state.globalPaused;
      addAudit(state.globalPaused ? 'Enabled Global Pause.' : 'Disabled Global Pause.');
      saveState();
    };
    document.getElementById('sa-toggle-accounts').onclick = function (e) {
      e.stopPropagation();
      accountsExpanded = !accountsExpanded;
      renderTopbar(containerId, opts);
    };
    document.querySelectorAll('.sa-menu-acc-btn').forEach(function (btn) {
      btn.onclick = function () {
        dropdownOpen = false;
        const pid = btn.dataset.pid;
        if (btn.dataset.mode === 'manage') openManageModal(pid);
        else openSetupModal(pid);
      };
    });
    document.getElementById('sa-logout-btn').onclick = function () {
      state.sessionActive = false;
      addAudit('Logged out of workspace.');
      saveState();
      window.location.href = 'index.html';
    };
  }

  document.addEventListener('click', function (e) {
    if (!dropdownOpen) return;
    const dd = document.getElementById('sa-menu-dropdown');
    const btn = document.getElementById('sa-menu-btn');
    if (dd && btn && !dd.contains(e.target) && !btn.contains(e.target)) {
      dropdownOpen = false;
      dd.classList.remove('open');
      btn.setAttribute('aria-expanded', 'false');
    }
  });

  window.SocialAgent = {
    PLATFORMS,
    PERMISSION_LABELS,
    getState: function () { return state; },
    saveState,
    addAudit,
    connectedCount,
    escapeHtml,
    openSetupModal,
    openManageModal,
    renderTopbar,
    subscribe: function (fn) { onStateChange = fn; }
  };
})();
