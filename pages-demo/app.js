(function () {
  const STORAGE_KEY = 'social_media_agent_v2';
  const BACKEND_API_BASE = 'https://' + 'social-media-agent-api-4aur' + '.onrender.' + 'com/api/v1';
  
  const PLATFORMS = [
    { id: 'li', code: 'LI', name: 'LinkedIn', prefix: 'linkedin.com/in/', placeholder: '@yourhandle' },
    { id: 'x', code: 'X', name: 'X', prefix: 'x.com/', placeholder: '@yourhandle' },
    { id: 'ig', code: 'IG', name: 'Instagram', prefix: 'instagram.com/', placeholder: '@yourhandle' },
    { id: 'th', code: 'TH', name: 'Threads', prefix: 'threads.net/', placeholder: '@yourhandle' },
    { id: 'fb', code: 'FB', name: 'Facebook', prefix: 'facebook.com/', placeholder: '@yourhandle' }
  ];

  const PLATFORM_LIMITS = { li: 3000, x: 280, ig: 2200, th: 500, fb: 63206 };
  const PLATFORM_IMAGE_LIMITS = { x: 4, ig: 10, li: 9, th: 10, fb: 10 };
  const BACKEND_PLATFORM_MAP = { li: 'linkedin', x: 'x', ig: 'instagram', th: 'threads', fb: 'facebook' };
  const FRONTEND_PLATFORM_MAP = { linkedin: 'li', x: 'x', instagram: 'ig', threads: 'th', facebook: 'fb' };
  const AI_OPTIMAL_SLOTS = {
    li: { label: 'Tue & Thu · 9:30 AM · 48h interval', intervalHours: 48, hour: 9, minute: 30, days: [2, 4] },
    x:  { label: 'Daily · 1:00 PM · 12h interval', intervalHours: 12, hour: 13, minute: 0, days: [0, 1, 2, 3, 4, 5, 6] },
    ig: { label: 'Wed & Sat · 6:30 PM · 72h interval', intervalHours: 72, hour: 18, minute: 30, days: [3, 6] },
    th: { label: 'Daily · 8:00 PM · 24h interval', intervalHours: 24, hour: 20, minute: 0, days: [0, 1, 2, 3, 4, 5, 6] },
    fb: { label: 'Thu & Sun · 11:00 AM · 72h interval', intervalHours: 72, hour: 11, minute: 0, days: [0, 4] }
  };

  const PERMISSION_LABELS = [
    { key: 'create', label: 'Create & Publish posts' },
    { key: 'edit', label: 'Edit & Update captions' },
    { key: 'schedule', label: 'Schedule & Queue items' },
    { key: 'autoComment', label: 'Auto-Comment & Reply' },
    { key: 'insights', label: 'Read Insights & metrics' }
  ];

  const AUTONOMY_CATEGORIES = ['Achievement', 'Update', 'Milestone', 'Link'];

  function makeSampleImageDataUrl(label, bgHex) {
    const canvas = document.createElement('canvas');
    canvas.width = 640;
    canvas.height = 480;
    const context = canvas.getContext('2d');
    if (!context) throw new Error('Canvas is unavailable for sample image creation');
    context.fillStyle = bgHex;
    context.fillRect(0, 0, canvas.width, canvas.height);
    context.strokeStyle = 'rgba(255,255,255,0.35)';
    context.lineWidth = 4;
    context.strokeRect(36, 36, 568, 408);
    context.fillStyle = '#FFFFFF';
    context.font = '600 32px Inter, sans-serif';
    context.textAlign = 'center';
    context.textBaseline = 'middle';
    context.fillText(String(label || 'Sample image').slice(0, 48), 320, 240, 540);
    return canvas.toDataURL('image/png');
  }

  function defaultRulesFor(id) {
    return {
      cadence: id === 'x' || id === 'th' ? 'Daily' : '3x / week',
      windowStart: '09:00',
      windowEnd: '18:00',
      paused: false,
      textOnlySupported: id !== 'ig',
      autonomy: { Achievement: false, Update: false, Milestone: false, Link: false }
    };
  }

  function defaultAccounts() {
    const out = {};
    PLATFORMS.forEach(p => {
      out[p.id] = {
        connected: false,
        handle: '',
        displayName: '',
        permissions: { create: true, edit: true, schedule: true, autoComment: true, insights: true },
        rules: defaultRulesFor(p.id)
      };
    });
    return out;
  }

  function defaultAchievements() {
    return [];
  }

  function defaultTemplates() {
    return [
      {
        id: 'tpl-1',
        title: 'Engineering Achievement',
        category: 'Achievement',
        headline: 'Shipped [System / Feature] with [Key Metric]',
        body: 'Today we rolled out [System / Feature].\n\nWhat changed:\n- [Before vs After]\n- [Latency / Reliability win]\n\nNext up: [Next milestone].',
        hashtags: '#Engineering #BuildInPublic #Shipping'
      },
      {
        id: 'tpl-2',
        title: 'Weekly Product Update',
        category: 'Update',
        headline: 'This week in product: 3 focused improvements',
        body: '1. [Improvement one]\n2. [Improvement two]\n3. [Improvement three]\n\nFull changelog in the thread below.',
        hashtags: '#Product #Changelog #SaaS'
      },
      {
        id: 'tpl-3',
        title: 'Milestone Reflection',
        category: 'Milestone',
        headline: 'Crossed [Number] [Unit] — lessons from the journey',
        body: 'Three things that mattered most getting here:\n- Consistency over intensity\n- Tighter feedback loops\n- Saying no to scope creep',
        hashtags: '#Milestone #Founders #Craft'
      }
    ];
  }

  function defaultQueue() {
    return [];
  }

  function computeInitials(name, email) {
    const clean = String(name || '').trim();
    if (clean) {
      const parts = clean.split(/\s+/).filter(Boolean);
      if (parts.length >= 2) return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase();
      return clean.slice(0, 2).toUpperCase();
    }
    const mailPrefix = String(email || '').split('@')[0].replace(/[^a-zA-Z0-9]/g, '');
    if (mailPrefix) return mailPrefix.slice(0, 2).toUpperCase();
    return 'LX';
  }

  function defaultState() {
    return {
      sessionActive: false,
      theme: 'light',
      globalPause: false,
      aiAutoSchedule: true,
      verifyBeforeUpload: false,
      backendQueueSynced: false,
      lastQueueSyncAt: '',
      analytics: null,
      analyticsDays: 30,
      lastAnalyticsSyncAt: '',
      accountFeatures: {},
      postImports: {},
      historyPreferences: {},
      profile: {
        name: 'LiftX Member',
        initials: 'LX',
        username: '',
        email: '',
        avatarUrl: '',
        isAdmin: false,
        role: 'Creator',
        timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
      },
      accounts: defaultAccounts(),
      achievements: defaultAchievements(),
      templates: defaultTemplates(),
      autoCommentConfig: {
        niche: '',
        keywords: '',
        platform: 'li',
        tone: 'auto',
        dailyCap: 10,
        ownEnabled: false,
        ownAiAdapt: true,
        ownIgnoreNegative: true,
        ownExamples: ['', '', ''],
        otherAutopilot: false,
        otherTier: 'beta',
        otherNiches: []
      },
      autoCommentQueue: [],
      storyPresets: [],
      customHashtagGroups: [],
      queue: defaultQueue(),
      notifications: [
        {
          id: 'n-1',
          title: 'AI Auto-Scheduler active',
          body: 'Optimal posting windows and interval guards are enabled for connected platforms.',
          time: new Date().toISOString(),
          read: false
        }
      ],
      auditLog: [
        { id: 'a-1', time: new Date().toISOString(), action: 'Workspace initialized', detail: 'Monochrome Workspace ready' }
      ]
    };
  }

  let memState = null;
  let cloudStateHydrated = false;
  let cloudSaveTimer = null;
  let lastCloudStateHash = '';

  function extractCloudStatePayload(s) {
    return {
      theme: s.theme || 'light',
      globalPause: !!s.globalPause,
      aiAutoSchedule: s.aiAutoSchedule !== false,
      verifyBeforeUpload: !!s.verifyBeforeUpload,
      historyPreferences: s.historyPreferences || {},
      achievements: Array.isArray(s.achievements) ? s.achievements : [],
      templates: Array.isArray(s.templates) ? s.templates : [],
      autoCommentConfig: (s.autoCommentConfig && typeof s.autoCommentConfig === 'object') ? s.autoCommentConfig : { niche: '', keywords: '', platform: 'li', tone: 'auto', dailyCap: 10, ownEnabled: false, ownAiAdapt: true, ownIgnoreNegative: true, ownExamples: ['', '', ''], otherAutopilot: false, otherTier: 'beta', otherNiches: [] },
      autoCommentQueue: Array.isArray(s.autoCommentQueue) ? s.autoCommentQueue.slice(0, 120) : [],
      storyPresets: Array.isArray(s.storyPresets) ? s.storyPresets.slice(0, 20) : [],
      customHashtagGroups: Array.isArray(s.customHashtagGroups) ? s.customHashtagGroups.slice(0, 20) : [],
      dismissedNotifKeys: Array.isArray(s.dismissedNotifKeys) ? s.dismissedNotifKeys.slice(0, 80) : [],
      notifQuietHours: (s.notifQuietHours && typeof s.notifQuietHours === 'object') ? s.notifQuietHours : { enabled: false, start: 22, end: 7 },
      notifications: Array.isArray(s.notifications) ? s.notifications.slice(0, 30) : [],
      auditLog: Array.isArray(s.auditLog) ? s.auditLog.slice(0, 60) : []
    };
  }

  let lastMinimalSessionJSON = '';
  function persistMinimalAuthSession(s) {
    try {
      // Keep zero workspace data in browser localStorage; persist only minimal auth session pointer.
      const minimal = {
        sessionActive: !!s.sessionActive,
        onboardingDone: !!s.onboardingDone,
        theme: s.theme || 'light',
        auth: s.auth || null,
        backend: s.backend || null
      };
      const serialized = JSON.stringify(minimal);
      if (serialized === lastMinimalSessionJSON) return;
      lastMinimalSessionJSON = serialized;
      localStorage.setItem(STORAGE_KEY, serialized);
      if (typeof document !== 'undefined') {
        const isSignedInFlag = Boolean(s && (s.sessionActive || (s.auth && s.auth.signedIn)));
        document.cookie = isSignedInFlag
          ? 'liftx_signed_in=1; Path=/; Secure; SameSite=Lax; Max-Age=2592000'
          : 'liftx_signed_in=; Path=/; Secure; SameSite=Lax; Max-Age=0';
      }
    } catch (e) {}
  }

  function scheduleCloudWorkspaceSave(s) {
    if (!cloudStateHydrated || !s || !s.backend || !s.backend.token || !s.backend.workspaceId) return;
    if (cloudSaveTimer) clearTimeout(cloudSaveTimer);
    const wsId = s.backend.workspaceId;
    cloudSaveTimer = setTimeout(() => {
      cloudSaveTimer = null;
      const latest = loadState();
      if (!latest || !latest.backend || !latest.backend.token || latest.backend.workspaceId !== wsId) return;
      const payload = extractCloudStatePayload(latest);
      const hash = JSON.stringify(payload);
      if (hash === lastCloudStateHash) return;
      lastCloudStateHash = hash;
      apiFetch('/personal-os/workspace-state', {
        method: 'PUT',
        body: JSON.stringify({ workspace_id: wsId, state: payload })
      }).catch(() => {});
    }, 900);
  }

  let _syncStatePromise = null;
  function syncWorkspaceState() {
    if (_syncStatePromise) return _syncStatePromise;
    _syncStatePromise = _syncWorkspaceStateImpl().finally(() => { _syncStatePromise = null; });
    return _syncStatePromise;
  }
  function hasCustomAutoCommentConfig(cfg) {
    if (!cfg || typeof cfg !== 'object') return false;
    if (cfg.ownEnabled || cfg.otherAutopilot) return true;
    if (String(cfg.niche || '').trim() || String(cfg.keywords || '').trim()) return true;
    if (Array.isArray(cfg.otherNiches) && cfg.otherNiches.length > 0) return true;
    if (Array.isArray(cfg.ownExamples) && cfg.ownExamples.some(x => String(x || '').trim())) return true;
    if (cfg.tone && cfg.tone !== 'auto') return true;
    if (cfg.dailyCap && Number(cfg.dailyCap) !== 10) return true;
    return false;
  }

  async function _syncWorkspaceStateImpl() {
    const { workspaceId } = await ensureBackendSession();
    const [wsRes, acResp] = await Promise.all([
      apiFetch('/personal-os/workspace-state?workspace_id=' + encodeURIComponent(workspaceId)),
      apiFetch('/personal-os/auto-comment/settings?workspace_id=' + encodeURIComponent(workspaceId)).then(r => r.json()).catch(() => null)
    ]);
    const data = await wsRes.json();
    const remote = (data && data.state && typeof data.state === 'object') ? data.state : {};
    const st = loadState();
    const defaultAc = { niche: '', keywords: '', platform: 'li', tone: 'auto', dailyCap: 10, ownEnabled: false, ownAiAdapt: true, ownIgnoreNegative: true, ownExamples: ['', '', ''], otherAutopilot: false, otherTier: 'beta', otherNiches: [] };
    if (remote.theme) st.theme = remote.theme;
    if (typeof remote.globalPause === 'boolean') st.globalPause = remote.globalPause;
    if (typeof remote.aiAutoSchedule === 'boolean') st.aiAutoSchedule = remote.aiAutoSchedule;
    if (typeof remote.verifyBeforeUpload === 'boolean') st.verifyBeforeUpload = remote.verifyBeforeUpload;
    if (remote.historyPreferences && typeof remote.historyPreferences === 'object') {
      st.historyPreferences = Object.assign({}, st.historyPreferences || {}, remote.historyPreferences);
    }
    if (Array.isArray(remote.achievements)) st.achievements = remote.achievements;
    if (Array.isArray(remote.templates) && remote.templates.length) st.templates = remote.templates;
    if (acResp && acResp.exists && acResp.settings && typeof acResp.settings === 'object') {
      st.autoCommentConfig = Object.assign({}, defaultAc, acResp.settings);
      st.autoCommentUpdatedAt = acResp.updated_at || '';
      st.autoCommentSyncState = 'synced';
    } else if (remote.autoCommentConfig && typeof remote.autoCommentConfig === 'object') {
      st.autoCommentConfig = Object.assign({}, defaultAc, remote.autoCommentConfig);
      if (acResp && acResp.exists === false && hasCustomAutoCommentConfig(st.autoCommentConfig)) {
        // One-time transparent migration from legacy JSON blob into dedicated Postgres table.
        apiFetch('/personal-os/auto-comment/settings', {
          method: 'PUT',
          body: JSON.stringify({ workspace_id: workspaceId, settings: st.autoCommentConfig })
        }).then(r => r.json()).then(saved => {
          if (saved && saved.settings) {
            const cur = loadState();
            cur.autoCommentConfig = Object.assign({}, defaultAc, saved.settings);
            cur.autoCommentUpdatedAt = saved.updated_at || '';
            cur.autoCommentSyncState = 'synced';
            saveState(cur, { skipCloudSync: true });
          }
        }).catch(() => {});
      }
    }
    if (Array.isArray(remote.autoCommentQueue)) st.autoCommentQueue = remote.autoCommentQueue;
    if (Array.isArray(remote.storyPresets)) st.storyPresets = remote.storyPresets;
    if (Array.isArray(remote.customHashtagGroups)) st.customHashtagGroups = remote.customHashtagGroups;
    if (Array.isArray(remote.dismissedNotifKeys)) st.dismissedNotifKeys = remote.dismissedNotifKeys;
    if (remote.notifQuietHours && typeof remote.notifQuietHours === 'object') st.notifQuietHours = remote.notifQuietHours;
    if (Array.isArray(remote.notifications)) st.notifications = remote.notifications;
    if (Array.isArray(remote.auditLog)) st.auditLog = remote.auditLog;
    cloudStateHydrated = true;
    lastCloudStateHash = JSON.stringify(extractCloudStatePayload(st));
    saveState(st, { skipCloudSync: true });
    return remote;
  }

  function loadState() {
    if (memState) return memState;
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      const parsed = raw ? JSON.parse(raw) : {};
      const base = defaultState();
      const merged = Object.assign({}, base, {
        sessionActive: !!parsed.sessionActive,
        onboardingDone: !!parsed.onboardingDone,
        theme: parsed.theme || base.theme,
        auth: parsed.auth || undefined,
        backend: parsed.backend || undefined
      });
      if (merged.auth && merged.auth.signedIn) {
        if (merged.auth.name) merged.profile.name = merged.auth.name;
        if (merged.auth.username) merged.profile.username = merged.auth.username;
        if (merged.auth.email) merged.profile.email = merged.auth.email;
        if (merged.auth.picture) merged.profile.avatarUrl = merged.auth.picture;
        merged.profile.initials = computeInitials(merged.profile.name, merged.profile.email);
      }
      memState = merged;
      persistMinimalAuthSession(merged);
      return memState;
    } catch (e) {
      memState = defaultState();
      return memState;
    }
  }

 const listeners = []; function subscribe(fn) { listeners.push(fn); return () => { const i = listeners.indexOf(fn); if (i >= 0) listeners.splice(i, 1); }; } function escapeHtml(str) { return String(str || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;'); }
  function saveState(s, opts) {
    memState = s;
    persistMinimalAuthSession(s);
    if (!opts || !opts.skipCloudSync) {
      scheduleCloudWorkspaceSave(s);
    }
    applyTheme(s.theme); listeners.forEach(fn => { try { fn(s); } catch (e) {} });
    return s;
  }

  function applyTheme(theme) {
    const isDark = theme === 'dark';
    const curDark = document.documentElement.dataset.theme === 'dark';
    if (isDark === curDark) return;
    if (isDark) {
      document.documentElement.dataset.theme = 'dark';
    } else {
      delete document.documentElement.dataset.theme;
    }
  }

  function connectedCount(s) {
    const state = s || loadState();
    return PLATFORMS.filter(p => state.accounts[p.id] && state.accounts[p.id].connected).length;
  }

  function toast(msg, isError) {
    let container = document.getElementById('toast-container');
    if (!container) {
      container = document.createElement('div');
      container.id = 'toast-container';
      container.className = 'toast-container';
      document.body.appendChild(container);
    }
    const el = document.createElement('div');
    el.className = 'toast' + (isError ? ' error' : '');
    el.textContent = msg;
    container.appendChild(el);
    setTimeout(() => {
      el.classList.add('toast-exit');
      setTimeout(() => { el.remove(); }, 200);
    }, isError ? 7500 : 3200);
  }

  function addAudit(action, detail) {
    const s = loadState();
    s.auditLog.unshift({ id: 'a-' + Date.now(), time: new Date().toISOString(), action, detail });
    s.auditLog = s.auditLog.slice(0, 60);
    saveState(s);
  }

  function addNotification(title, body) {
    const s = loadState();
    s.notifications.unshift({ id: 'n-' + Date.now(), title, body, time: new Date().toISOString(), read: false });
    s.notifications = s.notifications.slice(0, 30);
    saveState(s);
  }

  function computeEffectiveImageLimit(selectedPlatforms) {
    const active = (selectedPlatforms || []).filter(id => PLATFORM_IMAGE_LIMITS[id]);
    if (!active.length) return { max: 0, limitingIds: [], limitingNames: [] };
    const max = Math.min(...active.map(id => PLATFORM_IMAGE_LIMITS[id]));
    const limitingIds = active.filter(id => PLATFORM_IMAGE_LIMITS[id] === max);
    const limitingNames = limitingIds.map(id => {
      const p = PLATFORMS.find(x => x.id === id);
      return p ? p.name : id.toUpperCase();
    });
    return { max, limitingIds, limitingNames };
  }

  function getNextOptimalSlotISO(platformId, afterISO) {
    const cfg = AI_OPTIMAL_SLOTS[platformId] || AI_OPTIMAL_SLOTS.li;
    const base = afterISO ? new Date(afterISO) : new Date();
    const candidate = new Date(base.getTime() + cfg.intervalHours * 3600 * 1000);
    candidate.setHours(cfg.hour, cfg.minute, 0, 0);
    for (let i = 0; i < 14; i++) {
      if (cfg.days.includes(candidate.getDay()) && candidate.getTime() > Date.now() + 1800000) {
        return candidate.toISOString();
      }
      candidate.setDate(candidate.getDate() + 1);
      candidate.setHours(cfg.hour, cfg.minute, 0, 0);
    }
    return candidate.toISOString();
  }

  function trimToCleanBoundary(text, maxLen) {
    const s = String(text || '').trim();
    if (s.length <= maxLen) return s;
    const slice = s.slice(0, maxLen);
    const lastSent = Math.max(slice.lastIndexOf('. '), slice.lastIndexOf('! '), slice.lastIndexOf('? '), slice.lastIndexOf('\n'));
    if (lastSent >= Math.floor(maxLen * 0.55)) return slice.slice(0, lastSent + 1).trim();
    const lastSpace = slice.lastIndexOf(' ');
    return (lastSpace > 0 ? slice.slice(0, lastSpace) : slice).replace(/[,;:\-—]+$/, '').trim();
  }

  function adaptWithAI(headline, body, category, platformId) {
    const h = (headline || '').trim();
    const b = (body || '').trim();
    const hLow = h.toLowerCase();
    const bLow = b.toLowerCase();
    // Avoid repeating the headline verbatim when the body already opens with it.
    const cleanBody = (h && b && bLow.startsWith(hLow)) ? b : b;
    const deduped = (h && b && !bLow.startsWith(hLow)) ? `${h}\n\n${cleanBody}` : (cleanBody || h);
    if (!deduped) return '';
    const firstSentence = (cleanBody || h).replace(/\s+/g, ' ').split(/(?<=[.!?])\s+/)[0] || h || cleanBody;
    const cat = String(category || '').toLowerCase();
    const liTags = cat === 'achievement' ? '#Growth #Journey #Learning' : (cat === 'milestone' ? '#Milestone #Building #Community' : '#BuildInPublic #Journey #Connect');
    const igTags = cat === 'achievement' ? '#milestone #journey #creator #growth #keepgoing' : '#dailyjourney #buildinpublic #story #connect #lifeupdate';
    const fbTags = '#Community #Update';
    if (platformId === 'x') {
      const flat = (cleanBody || h).replace(/\s+/g, ' ').trim();
      const punchy = flat.length <= 260 ? flat : firstSentence;
      return trimToCleanBoundary(punchy, 260);
    }
    if (platformId === 'li') {
      return trimToCleanBoundary(`${deduped}\n\nAlways excited to learn and connect with people on a similar path — what are you working on lately?\n\n${liTags}`, 2900);
    }
    if (platformId === 'ig') {
      const spaced = deduped.replace(/\. (?=[A-Z])/g, '.\n\n');
      return trimToCleanBoundary(`${spaced}\n\nDrop a hello in the comments.\n\n${igTags}`, 2150);
    }
    if (platformId === 'th') {
      const casual = (cleanBody || h).replace(/Let's connect!?/gi, '').replace(/\s+/g, ' ').trim();
      const threadLine = casual ? `${casual}\n\nAnyone else into the same thing?` : '';
      return trimToCleanBoundary(threadLine, 490);
    }
    if (platformId === 'fb') {
      return trimToCleanBoundary(`${deduped}\n\nSay hi in the comments — would love to catch up!\n\n${fbTags}`, 4000);
    }
    return deduped;
  }

  function buildAIPortfolioContext(state, ids) {
    const st = state || loadState();
    const seenIds = new Set();
    const byPlatform = {};
    ids.forEach(id => { byPlatform[id] = []; });

    const contentList = (st.analytics && Array.isArray(st.analytics.content)) ? st.analytics.content : [];
    contentList.forEach(item => {
      if (!item) return;
      const pid = normalizeAnalyticsPlatform(item.platformId || item.platform);
      const key = String(item.external_id || item.publication_id || item.id || item.title || '').trim();
      if (key) seenIds.add(pid + ':' + key);
      if (byPlatform[pid]) {
        const eng = Number(item.engagements || item.engagement || ((item.likes || 0) + (item.comments || 0) + (item.shares || 0))) || 0;
        const text = String(item.title || item.caption || item.body || '').replace(/\s+/g, ' ').trim();
        if (text) byPlatform[pid].push({ text: text.slice(0, 120), eng });
      }
    });

    const imports = st.postImports || {};
    Object.keys(imports).forEach(pid => {
      const posts = imports[pid] && Array.isArray(imports[pid].posts) ? imports[pid].posts : [];
      posts.forEach(post => {
        if (!post) return;
        const key = String(post.external_id || post.id || post.permalink || '').trim();
        if (key) seenIds.add(pid + ':' + key);
        if (byPlatform[pid]) {
          const eng = Number(post.engagement || ((post.likes || 0) + (post.comments || 0) + (post.shares || 0))) || 0;
          const text = String(post.caption || post.text || post.title || '').replace(/\s+/g, ' ').trim();
          if (text) byPlatform[pid].push({ text: text.slice(0, 120), eng });
        }
      });
    });

    (Array.isArray(st.queue) ? st.queue : []).forEach(q => {
      if (!q || q.dryRun) return;
      if (String(q.status || '').toLowerCase() === 'published') {
        seenIds.add('q:' + String(q.id || q.headline || ''));
      }
    });

    const publishedPostCount = seenIds.size;
    const portfolioSignals = {};
    if (publishedPostCount >= 5) {
      ids.forEach(pid => {
        const backendKey = BACKEND_PLATFORM_MAP[pid];
        const rows = (byPlatform[pid] || []).sort((a, b) => b.eng - a.eng).slice(0, 2);
        if (backendKey && rows.length) {
          portfolioSignals[backendKey] = rows
            .map(r => `"${r.text}" (${r.eng} engagements)`)
            .join(' | ');
        }
      });
    }
    return { publishedPostCount, portfolioSignals };
  }

  async function adaptWithBackendAI(headline, body, category, platformIds, hasAuthenticMedia) {
    const ids = (Array.isArray(platformIds) && platformIds.length ? platformIds : PLATFORMS.map(p => p.id))
      .filter(id => BACKEND_PLATFORM_MAP[id]);
    const fallbackCaptions = {};
    ids.forEach(id => { fallbackCaptions[id] = adaptWithAI(headline, body, category, id); });
    const title = String(headline || '').trim();
    const notes = String(body || '').trim();
    if (!title && !notes) {
      return { captions: fallbackCaptions, usage: null, live: false, mode: 'niche_100_cold_start' };
    }
    const { publishedPostCount, portfolioSignals } = buildAIPortfolioContext(loadState(), ids);
    const mode = (publishedPostCount >= 5 && Object.keys(portfolioSignals).length > 0)
      ? 'niche_75_portfolio_25'
      : 'niche_100_cold_start';
    try {
      const { workspaceId } = await ensureBackendSession();
      const backendPlatforms = ids.map(id => BACKEND_PLATFORM_MAP[id]);
      const res = await apiFetch('/personal-os/ai/variants', {
        method: 'POST',
        body: JSON.stringify({
          workspace_id: workspaceId,
          source_title: title || notes.slice(0, 120),
          source_notes: notes,
          category: String(category || 'Update'),
          platforms: backendPlatforms,
          has_authentic_media: !!hasAuthenticMedia,
          published_post_count: publishedPostCount,
          portfolio_signals: portfolioSignals
        })
      });
      const data = await res.json();
      const variants = (data && data.variants) || {};
      const captions = Object.assign({}, fallbackCaptions);
      Object.keys(variants).forEach(k => {
        const pid = FRONTEND_PLATFORM_MAP[String(k).toLowerCase()] || k;
        if (typeof variants[k] === 'string' && variants[k].trim()) {
          captions[pid] = variants[k].trim();
        }
      });
      const usage = (data && data.usage) || null;
      const live = !!(usage && usage.execution_mode === 'live');
      return { captions, usage, live, mode, publishedPostCount };
    } catch (err) {
      return {
        captions: fallbackCaptions,
        usage: null,
        live: false,
        mode,
        rateLimited: !!(err && err.status === 429),
        error: (err && err.message) || ''
      };
    }
  }

  function ensureModalRoot() {
    let root = document.getElementById('sa-modal-root');
    if (!root) {
      root = document.createElement('div');
      root.id = 'sa-modal-root';
      document.body.appendChild(root);
    }
    return root;
  }

  let _modalEscHandler = null;

  function closeModal() {
    if (_modalEscHandler) {
      document.removeEventListener('keydown', _modalEscHandler);
      _modalEscHandler = null;
    }
    const root = document.getElementById('sa-modal-root');
    if (root) root.innerHTML = '';
  }

  function openModal({ title, bodyHtml, footerHtml, isDrawer }) {
    closeModal();
    const pop = document.getElementById('profile-popover');
    if (pop) pop.classList.remove('open');
    const pBtn = document.getElementById('profile-menu-btn');
    if (pBtn) pBtn.setAttribute('aria-expanded', 'false');
    const root = ensureModalRoot();
    const backdropCls = isDrawer ? 'drawer-backdrop open' : 'modal-backdrop open';
    const boxCls = isDrawer ? 'drawer' : 'modal';
    root.innerHTML = `
      <div class="${backdropCls}" id="sa-modal-backdrop">
        <div class="${boxCls}" role="dialog" aria-modal="true" aria-labelledby="sa-modal-title" tabindex="-1">
          <div class="modal-header">
            <h3 id="sa-modal-title">${title}</h3>
            <button type="button" class="btn btn-ghost btn-icon" id="sa-modal-close" aria-label="Close dialog">✕</button>
          </div>
          <div class="modal-body">${bodyHtml}</div>
          ${footerHtml ? `<div class="modal-footer">${footerHtml}</div>` : ''}
        </div>
      </div>
    `;
    document.getElementById('sa-modal-close').onclick = closeModal;
    document.getElementById('sa-modal-backdrop').onclick = (e) => {
      if (e.target.id === 'sa-modal-backdrop') closeModal();
    };
    const dlg = root.querySelector('[role="dialog"]');
    _modalEscHandler = (e) => {
      if (e.key === 'Escape') { closeModal(); return; }
      if (e.key === 'Tab' && dlg) {
        const focusables = Array.from(dlg.querySelectorAll('a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])')).filter(el => el.offsetParent !== null);
        if (!focusables.length) { e.preventDefault(); dlg.focus(); return; }
        const first = focusables[0], last = focusables[focusables.length - 1];
        if (e.shiftKey && (document.activeElement === first || document.activeElement === dlg)) { e.preventDefault(); last.focus(); }
        else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
      }
    };
    document.addEventListener('keydown', _modalEscHandler);
    if (dlg) dlg.focus();
  }

  function expireFrontendSession() {
    const state = loadState();
    state.sessionActive = false;
    delete state.backend;
    delete state.googleCredential;
    if (state.auth) {
      delete state.auth.credential;
      delete state.auth.idToken;
    }
    saveState(state);
    toast('Session expired — please sign in again.', true);
    window.location.replace('signin.html');
  }

  let _ensureSessionPromise = null;

  async function ensureBackendSession() {
    const state = loadState();
    if (state.backend && state.backend.token && state.backend.workspaceId) {
      if (state.auth && state.auth.signedIn && state.sessionActive !== true) {
        state.sessionActive = true;
        saveState(state);
      }
      return { token: state.backend.token, workspaceId: state.backend.workspaceId };
    }
    if (_ensureSessionPromise) return _ensureSessionPromise;
    _ensureSessionPromise = _ensureBackendSessionImpl().finally(() => { _ensureSessionPromise = null; });
    return _ensureSessionPromise;
  }

  async function _exchangeBackendSession(path, payload) {
    const res = await fetch(BACKEND_API_BASE + path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    if (res.status === 401) {
      expireFrontendSession();
      const errBody = await res.json().catch(() => ({}));
      const expired = new Error(errBody.detail || errBody.error || 'Session expired — please sign in again with Google.');
      expired.sessionExpired = true;
      expired.status = 401;
      throw expired;
    }
    if (!res.ok) {
      const errBody = await res.json().catch(() => ({}));
      const err = new Error(res.status === 429
        ? 'Too many sign-in requests — please wait 60 seconds and try again.'
        : (errBody.detail || errBody.error || errBody.message || ('Google sign-in verification failed (' + res.status + ')')));
      err.status = res.status;
      throw err;
    }
    return await res.json();
  }

  async function _finalizeBackendSession(state, authData) {
    const token = authData.access_token || authData.token || (authData.data && (authData.data.access_token || authData.data.token));
    if (!token) {
      throw new Error('No access token returned from backend');
    }
    let workspaceId = authData.workspace_id || (authData.workspace && authData.workspace.id) || null;
    if (!workspaceId) {
      const wsRes = await fetch(BACKEND_API_BASE + '/workspaces', {
        headers: { 'Authorization': 'Bearer ' + token }
      });
      if (!wsRes.ok) {
        const errBody = await wsRes.json().catch(() => ({}));
        throw new Error(errBody.detail || errBody.error || errBody.message || ('Failed to load workspaces (' + wsRes.status + ')'));
      }
      const wsData = await wsRes.json();
      const workspaces = Array.isArray(wsData) ? wsData : (wsData.workspaces || wsData.items || wsData.data || []);
      workspaceId = workspaces.length > 0 ? workspaces[0].id : null;
    }
    if (!workspaceId) {
      const createWsRes = await fetch(BACKEND_API_BASE + '/workspaces', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Authorization': 'Bearer ' + token
        },
        body: JSON.stringify({ name: 'Personal Workspace' })
      });
      if (!createWsRes.ok) {
        const errBody = await createWsRes.json().catch(() => ({}));
        throw new Error(errBody.detail || errBody.error || errBody.message || ('Failed to create workspace (' + createWsRes.status + ')'));
      }
      const createdWs = await createWsRes.json();
      workspaceId = createdWs.id || (createdWs.workspace && createdWs.workspace.id) || (createdWs.data && createdWs.data.id);
    }
    if (!workspaceId) {
      throw new Error('Could not determine workspaceId');
    }
    // Strip transient OAuth artifacts after session exchange.
    delete state.googleCredential;
    if (state.auth) {
      delete state.auth.idToken;
      delete state.auth.credential;
      delete state.auth.nonce;
      delete state.auth.authCode;
      delete state.auth.codeVerifier;
      delete state.auth.redirectUri;
    }
    state.backend = { token, workspaceId };
    if (state.auth && state.auth.signedIn) state.sessionActive = true;
    saveState(state);
    return { token, workspaceId };
  }

  async function _ensureBackendSessionImpl() {
    const state = loadState();
    if (state.backend && state.backend.token && state.backend.workspaceId) {
      return { token: state.backend.token, workspaceId: state.backend.workspaceId };
    }

    const authCode = state.auth && state.auth.authCode;
    const codeVerifier = state.auth && state.auth.codeVerifier;
    const redirectUri = state.auth && state.auth.redirectUri;
    const nonce = (state.auth && state.auth.nonce) || undefined;
    if (authCode && codeVerifier && redirectUri) {
      const payload = { code: authCode, code_verifier: codeVerifier, redirect_uri: redirectUri };
      if (nonce) payload.nonce = nonce;
      const authData = await _exchangeBackendSession('/auth/google/code', payload);
      return await _finalizeBackendSession(state, authData);
    }

    const googleCredential = (state.auth && (state.auth.idToken || state.auth.credential)) || state.googleCredential;
    if (googleCredential) {
      const payload = { credential: googleCredential };
      if (nonce) payload.nonce = nonce;
      const authData = await _exchangeBackendSession('/auth/google', payload);
      return await _finalizeBackendSession(state, authData);
    }

    toast('Please sign in with Google to continue.', true);
    const err = new Error('Please sign in with Google to continue.');
    err.sessionExpired = true;
    throw err;
  }
  
  let _lastWakeToastMs = 0;
  function maybeToastWaking(attemptNum, maxTries) {
    const now = Date.now();
    if (now - _lastWakeToastMs < 8000) return;
    _lastWakeToastMs = now;
    toast(`Waking up server… retrying (${attemptNum}/${maxTries})`, false);
  }

  async function apiFetch(path, options, attempt) {
    const opts = Object.assign({}, options || {});
    opts.headers = Object.assign({ 'Content-Type': 'application/json' }, opts.headers || {});
    const method = String(opts.method || 'GET').toUpperCase();
    const isIdempotent = method === 'GET' || method === 'HEAD' || method === 'OPTIONS';
    const state = loadState();
    if (state.backend && state.backend.token && !opts.headers.Authorization) {
      opts.headers.Authorization = 'Bearer ' + state.backend.token;
    }
    const tries = attempt || 0;
    const maxColdStartTries = isIdempotent ? 5 : 1;
    const retryDelay = () => Math.min(8000, Math.round(1200 * Math.pow(1.6, tries) + Math.random() * 600));
    let res;
    try {
      res = await fetch(BACKEND_API_BASE + path, opts);
    } catch (err) {
      if (isIdempotent && tries < maxColdStartTries) {
        maybeToastWaking(tries + 1, maxColdStartTries);
        await new Promise(resolve => setTimeout(resolve, retryDelay()));
        return apiFetch(path, options, tries + 1);
      }
      throw new Error('Server is temporarily unreachable — please try again in a few seconds.');
    }
    const ct = (res.headers.get('content-type') || '').toLowerCase();
    const isJsonError = ct.includes('json');
    if ((res.status === 502 || res.status === 503 || res.status === 504) && !isJsonError && isIdempotent && tries < maxColdStartTries) {
      maybeToastWaking(tries + 1, maxColdStartTries);
      await new Promise(resolve => setTimeout(resolve, retryDelay()));
      return apiFetch(path, options, tries + 1);
    }
    if (res.status === 401 && tries === 0) {
      const fresh = loadState();
      if (fresh.backend) { delete fresh.backend.token; saveState(fresh); }
      try {
        await ensureBackendSession();
      } catch (err) {
        // Never wipe the user's session on transient 429 rate-limit or 5xx errors.
        const stCode = err && err.status;
        if (stCode === 429 || (stCode >= 500 && stCode < 600)) {
          toast((err && err.message) || 'Server is busy — please try again in a moment.', true);
          throw err;
        }
        if (!err || !err.sessionExpired) expireFrontendSession();
        throw err;
      }
      return apiFetch(path, options, 1);
    }
    if (!res.ok) {
      const body = await res.clone().json().catch(() => ({}));
      const error = new Error(body.detail || body.message || ('Request failed (' + res.status + ')'));
      error.status = res.status;
      throw error;
    }
    return res;
  }

  let _lastWakePingMs = 0;
  function wakeBackend() {
    try {
      const now = Date.now();
      if (now - _lastWakePingMs < 30000) return;
      _lastWakePingMs = now;
      fetch(BACKEND_API_BASE + '/health', { method: 'GET', cache: 'no-store' }).catch(() => {});
    } catch (e) {}
  }

  let _directUploadBypassedForSession = false;

  async function uploadMediaViaProxy(file, workspaceId, token, opts, retriedAuth) {
    const fd = new FormData();
    fd.append('workspace_id', workspaceId);
    fd.append('file', file, file.name || 'upload');
    fd.append('source', 'upload');
    fd.append('retention_class', (opts && opts.retention_class) || 'temporary');
    if (opts && opts.alt_text) fd.append('alt_text', opts.alt_text);
    const res = await fetch(BACKEND_API_BASE + '/media/upload', {
      method: 'POST',
      headers: token ? { Authorization: 'Bearer ' + token } : {},
      body: fd
    });
    if (res.status === 401 && !retriedAuth) {
      const fresh = loadState();
      if (fresh.backend) { delete fresh.backend.token; saveState(fresh); }
      const refreshed = await ensureBackendSession();
      return uploadMediaViaProxy(file, refreshed.workspaceId, refreshed.token, opts, true);
    }
    if (!res.ok) {
      const body = await res.json().catch(() => ({}));
      throw new Error(body.detail || body.message || ('Media upload failed (' + res.status + ')'));
    }
    return res.json();
  }

  const PLATFORM_IMAGE_LIMITS_BYTES = {
    x: 5 * 1024 * 1024,
    ig: 8 * 1024 * 1024,
    th: 8 * 1024 * 1024,
    li: 8 * 1024 * 1024,
    fb: 10 * 1024 * 1024
  };
  const PLATFORM_VIDEO_LIMITS_BYTES = {
    ig: 300 * 1024 * 1024,
    li: 200 * 1024 * 1024,
    x: 512 * 1024 * 1024,
    th: 1024 * 1024 * 1024,
    fb: 1024 * 1024 * 1024
  };

  function fmtMB(bytes) {
    return (Math.max(0, Number(bytes) || 0) / (1024 * 1024)).toFixed(1) + ' MB';
  }

  function strictestLimitForPlatforms(platformIds, limitsMap) {
    const ids = Array.isArray(platformIds) && platformIds.length
      ? platformIds.map(x => String(x || '').toLowerCase()).filter(id => limitsMap[id])
      : Object.keys(limitsMap);
    let bestId = '';
    let bestLimit = 0;
    for (const id of ids) {
      const lim = limitsMap[id];
      if (!bestLimit || lim < bestLimit) { bestId = id; bestLimit = lim; }
    }
    const plat = PLATFORMS.find(p => p.id === bestId);
    return { id: bestId, name: plat ? plat.name : bestId.toUpperCase(), limitBytes: bestLimit };
  }

  function showCompressionNotice(title, message) {
    toast(message);
    try {
      if (typeof openModal === 'function') {
        openModal({
          title: title || 'Media adjusted for platform policy',
          bodyHtml: '<p style="margin:0;line-height:1.55;font-size:13.5px;">' + escapeHtml(message) + '</p>',
          confirmLabel: 'Got it',
          onConfirm: () => { if (typeof closeModal === 'function') closeModal(); }
        });
      }
    } catch (e) {}
  }

  async function fitImageToPlatformLimit(file, targetPlatforms) {
    if (!file || !file.type || !file.type.startsWith('image/')) return file;
    const type = file.type.toLowerCase();
    if (type === 'image/gif' || type === 'image/svg+xml') return file;
    const strictest = strictestLimitForPlatforms(targetPlatforms, PLATFORM_IMAGE_LIMITS_BYTES);
    // Keep 100% original untouched quality whenever the file already fits the platform limit.
    if (!strictest.limitBytes || file.size <= strictest.limitBytes) return file;
    // Target ~96% of limit so provider encoding overhead never trips a policy rejection.
    const targetBytes = Math.floor(strictest.limitBytes * 0.96);
    if (typeof document === 'undefined' || !document.createElement) return file;

    let img = null;
    let revokeUrl = '';
    try {
      if (typeof createImageBitmap === 'function') {
        img = await createImageBitmap(file);
      } else {
        revokeUrl = URL.createObjectURL(file);
        img = await new Promise((resolve, reject) => {
          const el = new Image();
          el.onload = () => resolve(el);
          el.onerror = reject;
          el.src = revokeUrl;
        });
      }
      const origW = img.width || img.naturalWidth || 0;
      const origH = img.height || img.naturalHeight || 0;
      if (!origW || !origH) return file;

      const scaleSteps = [1, 0.85, 0.7, 0.55, 0.4];
      const qualitySteps = [0.94, 0.88, 0.82, 0.76, 0.68, 0.6];
      let bestBlob = null;

      for (const scale of scaleSteps) {
        const tw = Math.max(1, Math.round(origW * scale));
        const th = Math.max(1, Math.round(origH * scale));
        const canvas = document.createElement('canvas');
        canvas.width = tw;
        canvas.height = th;
        const ctx = canvas.getContext('2d');
        if (!ctx) break;
        ctx.drawImage(img, 0, 0, tw, th);
        for (const q of qualitySteps) {
          const blob = await new Promise(resolve => canvas.toBlob(resolve, 'image/jpeg', q));
          if (!blob || !blob.size) continue;
          if (!bestBlob || blob.size < bestBlob.size) bestBlob = blob;
          if (blob.size <= targetBytes) {
            bestBlob = blob;
            const baseName = String(file.name || 'image').replace(/\.[^.]+$/, '');
            const outFile = new File([blob], baseName + '.jpg', { type: 'image/jpeg', lastModified: Date.now() });
            showCompressionNotice(
              'Compressed to fit ' + strictest.name + ' policy',
              strictest.name + ' limits images to ' + fmtMB(strictest.limitBytes) + '. Due to ' + strictest.name + '\'s policy, your image was smoothly compressed from ' + fmtMB(file.size) + ' to ' + fmtMB(outFile.size) + ' so it uploads cleanly.'
            );
            return outFile;
          }
        }
      }
      if (bestBlob && bestBlob.size < file.size) {
        const baseName = String(file.name || 'image').replace(/\.[^.]+$/, '');
        const outFile = new File([bestBlob], baseName + '.jpg', { type: 'image/jpeg', lastModified: Date.now() });
        showCompressionNotice(
          'Compressed to fit ' + strictest.name + ' policy',
          strictest.name + ' limits images to ' + fmtMB(strictest.limitBytes) + '. Due to ' + strictest.name + '\'s policy, your image was compressed from ' + fmtMB(file.size) + ' to ' + fmtMB(outFile.size) + '.'
        );
        return outFile;
      }
      return file;
    } catch (e) {
      return file;
    } finally {
      if (img && typeof img.close === 'function') { try { img.close(); } catch (e) {} }
      if (revokeUrl) { try { URL.revokeObjectURL(revokeUrl); } catch (e) {} }
    }
  }

  async function uploadMedia(file, options) {
    const { token, workspaceId } = await ensureBackendSession();
    const opts = options || {};
    const targetPlats = Array.isArray(opts.platforms) ? opts.platforms : null;
    if (file && file.type && file.type.startsWith('image/')) {
      file = await fitImageToPlatformLimit(file, targetPlats);
    } else if (file && file.type && file.type.startsWith('video/')) {
      const strictestV = strictestLimitForPlatforms(targetPlats, PLATFORM_VIDEO_LIMITS_BYTES);
      if (strictestV.limitBytes && file.size > strictestV.limitBytes) {
        toast(strictestV.name + ' limits videos to ' + fmtMB(strictestV.limitBytes) + ' (your video is ' + fmtMB(file.size) + '). Consider trimming or exporting smaller.', true);
      }
    }
    if (_directUploadBypassedForSession) {
      const done = await uploadMediaViaProxy(file, workspaceId, token, opts);
      return await waitForVideoAnalysis(done, workspaceId, file);
    }
    try {
      const session = await apiFetch('/media/upload-session', {
        method: 'POST',
        body: JSON.stringify({
          workspace_id: workspaceId,
          filename: file.name,
          size: file.size,
          mime_type: file.type || 'application/octet-stream',
          source: 'upload',
          retention_class: opts.retention_class || 'temporary',
          alt_text: opts.alt_text || ''
        })
      }).then(r => r.json());
      if (!session.deduped) {
        const upload = session.upload || {};
        const backendOrigin = new URL(BACKEND_API_BASE).origin;
        const uploadUrl = new URL(upload.url, backendOrigin).toString();
        const uploadHeaders = Object.assign({}, upload.headers || {});
        if (new URL(uploadUrl).origin === backendOrigin && token && !uploadHeaders.Authorization) {
          uploadHeaders.Authorization = 'Bearer ' + token;
        }
        const uploadResponse = await fetch(uploadUrl, {
          method: upload.method || 'PUT',
          headers: uploadHeaders,
          body: file
        });
        if (!uploadResponse.ok) throw new Error('Media upload failed (' + uploadResponse.status + ')');
      }
      const done = await apiFetch('/media/upload-session/' + encodeURIComponent(session.media_id) + '/complete', {
        method: 'POST',
        body: JSON.stringify({ workspace_id: workspaceId })
      }).then(r => r.json());
      return await waitForVideoAnalysis(done, workspaceId, file);
    } catch (directErr) {
      // Remember CORS/network failures for this session so subsequent photos skip the wasted round-trip.
      _directUploadBypassedForSession = true;
      const done = await uploadMediaViaProxy(file, workspaceId, token, opts);
      return await waitForVideoAnalysis(done, workspaceId, file);
    }
  }

  async function waitForVideoAnalysis(uploaded, workspaceId, file) {
    const isVideo = Boolean((file && file.type && file.type.startsWith('video/')) || /\.(mp4|mov|m4v|webm)$/i.test((file && file.name) || ''));
    const mediaId = uploaded && (uploaded.id || uploaded.media_id);
    if (!isVideo || !mediaId) return uploaded;
    const initStatus = String((uploaded && uploaded.analysis_status) || '').toLowerCase();
    if (initStatus === 'ready') return uploaded;
    toast('Analyzing video before publishing…');
    for (let i = 0; i < 24; i++) {
      const waitMs = Math.min(4000, 1500 + i * 200) + Math.floor(Math.random() * 250);
      await new Promise(r => setTimeout(r, waitMs));
      try {
        const res = await apiFetch('/media/' + encodeURIComponent(mediaId) + '?workspace_id=' + encodeURIComponent(workspaceId), { method: 'GET' });
        const item = await res.json();
        const st = String((item && item.analysis_status) || '').toLowerCase();
        if (st === 'ready') return item;
        if (st === 'failed') throw new Error((item && item.analysis_error) || 'Video analysis failed');
      } catch (err) {
        if (err && /analysis failed/i.test(String(err.message || ''))) throw err;
      }
    }
    return uploaded;
  }

  async function createPublication(payload) {
    const { token } = await ensureBackendSession();
    const response = await apiFetch('/publications', {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + token },
      body: JSON.stringify(payload)
    });
    return response.json();
  }

  async function upsertPublicationRenditions(publicationId, expectedRevision, renditions) {
    const response = await apiFetch('/publications/' + encodeURIComponent(publicationId) + '/renditions', {
      method: 'PUT',
      body: JSON.stringify({ expected_revision: expectedRevision, renditions })
    });
    return response.json();
  }

  async function approvePublication(publicationId, reason) {
    const { workspaceId } = await ensureBackendSession();
    const state = loadState();
    const userId = (state.auth && (state.auth.sub || state.auth.email)) || (state.profile && state.profile.email) || 'liftx-workspace-user';
    const response = await apiFetch('/personal-os/posts/' + encodeURIComponent(publicationId) + '/approve', {
      method: 'POST',
      body: JSON.stringify({
        workspace_id: workspaceId,
        user_id: String(userId),
        reason: reason || 'Approved by user in LiftX workspace',
        caller: 'human_web'
      })
    });
    return response.json();
  }

  async function getPublication(publicationId) {
    const response = await apiFetch('/publications/' + encodeURIComponent(publicationId), {
      method: 'GET'
    });
    return response.json();
  }

  async function publishPublication(publicationId, expectedRevision, scheduledAtISO) {
    // The API stores scheduled_at on the Publication (sent during create/update); its schedule action only enqueues that saved time.
    const action = typeof scheduledAtISO === 'string' && scheduledAtISO.trim() ? 'schedule' : 'publish-now';
    const response = await apiFetch('/publications/' + encodeURIComponent(publicationId) + '/' + action, {
      method: 'POST',
      body: JSON.stringify({ expected_revision: expectedRevision, execution_intent: 'production' })
    });
    return response.json();
  }

  let _syncAccountsPromise = null;
  function syncBackendAccounts() {
    if (_syncAccountsPromise) return _syncAccountsPromise;
    _syncAccountsPromise = _syncBackendAccountsImpl().finally(() => { _syncAccountsPromise = null; });
    return _syncAccountsPromise;
  }
  async function _syncBackendAccountsImpl() {
    const { workspaceId } = await ensureBackendSession();
    const res = await apiFetch('/accounts?workspace_id=' + encodeURIComponent(workspaceId));
    const data = await res.json();
    const accounts = Array.isArray(data) ? data : (data.accounts || data.items || data.data || []);
    const state = loadState();
    PLATFORMS.forEach(function (platform) {
      state.accounts[platform.id].connected = false;
      state.accounts[platform.id].backendAccountId = null;
    });
    accounts.forEach(function (acc) {
      if (!acc) return;
      const platformName = acc.platform || acc.provider;
      if (!platformName) return;
      const localPid = FRONTEND_PLATFORM_MAP[platformName] || platformName;
      if (!state.accounts[localPid]) return;
      const existing = state.accounts[localPid] || {};
      const uname = String(acc.account_username || acc.username || '').replace(/^@/, '');
      state.accounts[localPid] = Object.assign({}, existing, {
        connected: acc.is_active !== false,
        handle: uname ? ('@' + uname) : '',
        displayName: acc.alias || acc.display_name || acc.displayName || uname || '',
        backendAccountId: acc.id,
        tokenExpiresAt: acc.token_expires_at || existing.tokenExpiresAt || '',
        grantedScopes: Array.isArray(acc.granted_scopes) ? acc.granted_scopes : (existing.grantedScopes || [])
      });
    });
    saveState(state);
    return accounts;
  }

  let _syncProfilePromise = null;
  function syncBackendProfile() {
    if (_syncProfilePromise) return _syncProfilePromise;
    _syncProfilePromise = _syncBackendProfileImpl().finally(() => { _syncProfilePromise = null; });
    return _syncProfilePromise;
  }
  async function _syncBackendProfileImpl() {
    await ensureBackendSession();
    const res = await apiFetch('/auth/me');
    const data = await res.json();
    const state = loadState();
    const displayName = (data && data.display_name) || (state.auth && state.auth.name) || (data && data.username) || (data && data.email) || state.profile.name;
    const email = (data && data.email) || (state.auth && state.auth.email) || state.profile.email || '';
    const avatarUrl = (data && data.avatar_url) || (state.auth && state.auth.picture) || state.profile.avatarUrl || '';
    state.profile = Object.assign({}, state.profile, {
      id: (data && data.id) || state.profile.id || '',
      name: displayName,
      username: (data && data.username) || state.profile.username || '',
      email: email,
      avatarUrl: avatarUrl,
      isAdmin: !!(data && data.is_admin),
      initials: computeInitials(displayName, email)
    });
    if (state.auth && state.auth.signedIn) {
      if (data && data.display_name) state.auth.name = data.display_name;
      if (data && data.username) state.auth.username = data.username;
    }
    saveState(state);
    return data;
  }

  async function exportLedgerHistory(days) {
    const { workspaceId } = await ensureBackendSession();
    const safeDays = Math.max(1, Math.min(366, Number(days) || 365));
    const res = await apiFetch('/analytics/ledger/export?workspace_id=' + encodeURIComponent(workspaceId) + '&days=' + encodeURIComponent(String(safeDays)), {
      method: 'GET'
    });
    return await res.json();
  }

  async function deleteAccountPermanently(confirmEmail, manualPassword, googleTokenOrCredential, reauthGrant) {
    await ensureBackendSession();
    const body = {
      confirm_email: String(confirmEmail || '').trim()
    };
    const grant = String(reauthGrant || '').trim();
    const gTok = String(googleTokenOrCredential || '').trim();
    if (grant) {
      body.reauth_grant = grant;
    } else if (gTok) {
      // JWT-shaped strings are Google ID tokens; otherwise treat as OAuth2 access token.
      if (gTok.split('.').length === 3) {
        body.google_credential = gTok;
      } else {
        body.google_access_token = gTok;
      }
    } else if (manualPassword) {
      body.current_password = String(manualPassword);
    }
    const res = await apiFetch('/auth/account', {
      method: 'DELETE',
      body: JSON.stringify(body)
    });
    const data = await res.json();
    memState = null;
    try {
      localStorage.removeItem(STORAGE_KEY);
      localStorage.removeItem('liftx_draft_v1');
      sessionStorage.clear();
      document.cookie = 'liftx_signed_in=; Path=/; Secure; SameSite=Lax; Max-Age=0';
    } catch (_) {}
    return data;
  }

  async function fetchLinkPreview(url) {
    const { workspaceId } = await ensureBackendSession();
    const res = await apiFetch('/link-preview', {
      method: 'POST',
      body: JSON.stringify({ workspace_id: workspaceId, url: String(url || '').trim() })
    });
    return res.json();
  }

  async function submitDataDeletionRequest(payload) {
    const s = loadState();
    const hasToken = Boolean(s.backend && s.backend.token);
    const body = JSON.stringify({
      email: String((payload && payload.email) || (s.profile && s.profile.email) || '').trim(),
      want_copy: Boolean(payload && payload.want_copy),
      note: String((payload && payload.note) || '').trim()
    });
    if (hasToken) {
      const res = await apiFetch('/data-deletion-requests', { method: 'POST', body });
      return res.json();
    }
    const res = await fetch(BACKEND_API_BASE + '/data-deletion-requests', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      const err = new Error((data && (data.detail || data.message || data.title)) || ('Request failed (' + res.status + ')'));
      err.status = res.status;
      throw err;
    }
    return data;
  }

  async function listMyDataDeletionRequests() {
    await ensureBackendSession();
    const res = await apiFetch('/data-deletion-requests/mine', { method: 'GET' });
    return res.json();
  }

  async function fetchAdminDataDeletionRequests(status) {
    await ensureBackendSession();
    const qs = status ? ('?status=' + encodeURIComponent(status)) : '';
    const res = await apiFetch('/admin/data-deletion-requests' + qs, { method: 'GET' });
    return res.json();
  }

  async function exportAdminDataDeletionCopy(id) {
    await ensureBackendSession();
    const res = await apiFetch('/admin/data-deletion-requests/' + encodeURIComponent(id) + '/export-copy', { method: 'POST' });
    return res.json();
  }

  async function resolveAdminDataDeletionRequest(id, action, resolutionNote) {
    await ensureBackendSession();
    const res = await apiFetch('/admin/data-deletion-requests/' + encodeURIComponent(id) + '/resolve', {
      method: 'POST',
      body: JSON.stringify({ action: String(action || ''), resolution_note: String(resolutionNote || '').trim() })
    });
    return res.json();
  }

  async function deactivateBackendAccount(confirmEmail) {
    await ensureBackendSession();
    const res = await apiFetch('/auth/account/deactivate', {
      method: 'POST',
      body: JSON.stringify({ confirm_email: String(confirmEmail || '').trim() })
    });
    const data = await res.json();
    const s = loadState();
    s.sessionActive = false;
    s.onboardingDone = false;
    s.auth = { signedIn: false };
    delete s.backend;
    saveState(s);
    try {
      document.cookie = 'liftx_signed_in=; Path=/; Secure; SameSite=Lax; Max-Age=0';
    } catch (_) {}
    return data;
  }

  async function updateBackendProfile(patch) {
    await ensureBackendSession();
    const payload = {};
    if (patch && typeof patch.display_name === 'string') payload.display_name = patch.display_name;
    if (patch && typeof patch.username === 'string' && patch.username.trim()) payload.username = patch.username.trim();
    if (patch && typeof patch.avatar_url === 'string') payload.avatar_url = patch.avatar_url;
    const res = await apiFetch('/auth/profile', {
      method: 'PATCH',
      body: JSON.stringify(payload)
    });
    const data = await res.json();
    const state = loadState();
    const displayName = (data && data.display_name) || payload.display_name || state.profile.name;
    state.profile = Object.assign({}, state.profile, {
      name: displayName,
      username: (data && data.username) || state.profile.username || '',
      email: (data && data.email) || state.profile.email || '',
      avatarUrl: (data && data.avatar_url) || state.profile.avatarUrl || '',
      initials: computeInitials(displayName, (data && data.email) || state.profile.email)
    });
    if (state.auth && state.auth.signedIn) {
      if (displayName) state.auth.name = displayName;
      if (state.profile.username) state.auth.username = state.profile.username;
    }
    saveState(state);
    return data;
  }

  function mapBackendPublication(pub) {
    if (!pub) return null;
    const renditions = Array.isArray(pub.renditions) ? pub.renditions : [];
    const mediaCount = Array.isArray(pub.media) && pub.media.length
      ? pub.media.length
      : renditions.reduce((max, r) => Math.max(max, Array.isArray(r.media) ? r.media.length : 0), 0);
    const firstLine = String(pub.source_text || '').split('\n').map(l => l.trim()).find(Boolean) || '';
    const headline = String(pub.title || firstLine || 'Untitled Post').slice(0, 120);
    return {
      id: pub.id,
      backend: true,
      revision: pub.revision || 1,
      status: pub.status || 'draft',
      sourcePostId: pub.id,
      headline: headline,
      sourceText: pub.source_text || '',
      category: (pub.metadata && pub.metadata.category) || 'Post',
      scheduledFor: pub.scheduled_at || pub.actual_run_at || pub.created_at || new Date().toISOString(),
      createdAt: pub.created_at || new Date().toISOString(),
      dryRun: false,
      photosCount: mediaCount,
      destinations: renditions.map(function (r) {
        const platKey = String(r.platform || '').toLowerCase();
        const extUrl = r.external_url || (platKey === 'linkedin' && r.external_id && String(r.external_id).startsWith('urn:li:') ? ('https://www.linkedin.com/feed/update/' + encodeURIComponent(r.external_id)) : '');
        return {
          id: r.id || '',
          socialAccountId: r.social_account_id || '',
          platformId: FRONTEND_PLATFORM_MAP[platKey] || platKey,
          status: r.status || pub.status || 'queued',
          caption: r.body || '',
          externalUrl: extUrl,
          error: r.error_message || '',
          retryable: r.error_retryable !== false,
          checkedStatus: false
        };
      })
    };
  }

  let _syncPubsPromise = null;
  function syncBackendPublications(limit) {
    if (!limit && _syncPubsPromise) return _syncPubsPromise;
    const p = _syncBackendPublicationsImpl(limit);
    if (!limit) _syncPubsPromise = p.finally(() => { _syncPubsPromise = null; });
    return p;
  }
  async function _syncBackendPublicationsImpl(limit) {
    const { workspaceId } = await ensureBackendSession();
    const res = await apiFetch('/publications?workspace_id=' + encodeURIComponent(workspaceId) + '&limit=' + encodeURIComponent(limit || 50));
    const data = await res.json();
    const list = Array.isArray(data) ? data : (data.publications || data.items || data.data || []);
    const mapped = list.map(mapBackendPublication).filter(Boolean);
    const state = loadState();
    const localDryRuns = (Array.isArray(state.queue) ? state.queue : []).filter(item => item && item.dryRun === true);
    state.queue = mapped.concat(localDryRuns).sort(function (a, b) {
      return new Date(b.createdAt || b.scheduledFor || 0).getTime() - new Date(a.createdAt || a.scheduledFor || 0).getTime();
    });
    state.backendQueueSynced = true;
    state.lastQueueSyncAt = new Date().toISOString();
    saveState(state);
    return mapped;
  }

  function normalizeAnalyticsPlatform(rawPlatform) {
    const key = String(rawPlatform || '').toLowerCase();
    return FRONTEND_PLATFORM_MAP[key] || key;
  }

  function normalizeAnalyticsOverview(data) {
    if (!data || typeof data !== 'object') return null;
    const out = Object.assign({}, data);
    if (Array.isArray(out.accounts)) {
      out.accounts = out.accounts.map(acc => acc ? Object.assign({}, acc, { platformId: normalizeAnalyticsPlatform(acc.platform) }) : acc);
    } else {
      out.accounts = [];
    }
    if (Array.isArray(out.content)) {
      out.content = out.content.map(c => c ? Object.assign({}, c, { platformId: normalizeAnalyticsPlatform(c.platform) }) : c);
    } else {
      out.content = [];
    }
    if (out.trends && typeof out.trends === 'object') {
      const normTrends = {};
      Object.keys(out.trends).forEach(k => {
        const series = out.trends[k];
        if (Array.isArray(series)) {
          normTrends[k] = series.map(pt => {
            if (!pt || typeof pt !== 'object') return pt;
            const items = Array.isArray(pt.items)
              ? pt.items.map(it => it ? Object.assign({}, it, { platformId: normalizeAnalyticsPlatform(it.platform) }) : it)
              : [];
            return Object.assign({}, pt, { items });
          });
        }
      });
      out.trends = normTrends;
    }
    return out;
  }

  const _syncAnalyticsInFlight = {};
  function syncBackendAnalytics(days) {
    const rangeDays = Number.isFinite(Number(days)) ? Number(days) : 30;
    if (_syncAnalyticsInFlight[rangeDays]) return _syncAnalyticsInFlight[rangeDays];
    _syncAnalyticsInFlight[rangeDays] = _syncBackendAnalyticsImpl(rangeDays).finally(() => { delete _syncAnalyticsInFlight[rangeDays]; });
    return _syncAnalyticsInFlight[rangeDays];
  }
  async function _syncBackendAnalyticsImpl(rangeDays) {
    const { workspaceId } = await ensureBackendSession();
    const res = await apiFetch(
      '/analytics?workspace_id=' + encodeURIComponent(workspaceId) +
      '&days=' + encodeURIComponent(rangeDays) +
      '&limit=100&sort=engagement'
    );
    const raw = await res.json();
    const normalized = normalizeAnalyticsOverview(raw);
    const state = loadState();
    state.analytics = normalized;
    state.analyticsDays = rangeDays;
    state.lastAnalyticsSyncAt = new Date().toISOString();
    saveState(state);
    return normalized;
  }

  async function refreshBackendAnalytics() {
    const { workspaceId } = await ensureBackendSession();
    const res = await apiFetch('/analytics/refresh', {
      method: 'POST',
      body: JSON.stringify({ workspace_id: workspaceId })
    });
    return res.json();
  }

  function getConnectedBackendAccountIds(state) {
    const st = state || loadState();
    return PLATFORMS
      .map(p => st.accounts && st.accounts[p.id] && st.accounts[p.id].connected ? st.accounts[p.id].backendAccountId : null)
      .filter(Boolean);
  }

  let _syncFeaturesPromise = null;
  function syncAccountFeatures(accountIds) {
    if (!accountIds && _syncFeaturesPromise) return _syncFeaturesPromise;
    const p = _syncAccountFeaturesImpl(accountIds);
    if (!accountIds) _syncFeaturesPromise = p.finally(() => { _syncFeaturesPromise = null; });
    return p;
  }
  async function _syncAccountFeaturesImpl(accountIds) {
    const { workspaceId } = await ensureBackendSession();
    const ids = Array.isArray(accountIds) && accountIds.length ? accountIds : getConnectedBackendAccountIds();
    if (!ids.length) return [];
    const res = await apiFetch(
      '/account-features?workspace_id=' + encodeURIComponent(workspaceId) +
      '&account_ids=' + encodeURIComponent(ids.join(','))
    );
    const raw = await res.json();
    const list = Array.isArray(raw) ? raw : (Array.isArray(raw && raw.features) ? raw.features : []);
    const state = loadState();
    const byPlat = Object.assign({}, state.accountFeatures || {});
    list.forEach(item => {
      if (!item) return;
      const pid = normalizeAnalyticsPlatform(item.platform);
      if (!byPlat[pid]) byPlat[pid] = {};
      byPlat[pid][item.feature] = item;
    });
    state.accountFeatures = byPlat;
    saveState(state);
    return list;
  }

  async function enableAccountAnalytics(accountIds) {
    const { workspaceId } = await ensureBackendSession();
    const ids = Array.isArray(accountIds) && accountIds.length ? accountIds : getConnectedBackendAccountIds();
    if (!ids.length) return [];
    const choices = ids.map(id => ({
      account_id: id,
      feature: 'analytics',
      enabled: true,
      source: 'liftx_dashboard'
    }));
    const res = await apiFetch('/account-features', {
      method: 'POST',
      body: JSON.stringify({ workspace_id: workspaceId, choices })
    });
    const raw = await res.json();
    const list = Array.isArray(raw) ? raw : (Array.isArray(raw && raw.features) ? raw.features : []);
    const state = loadState();
    const byPlat = Object.assign({}, state.accountFeatures || {});
    list.forEach(item => {
      if (!item) return;
      const pid = normalizeAnalyticsPlatform(item.platform);
      if (!byPlat[pid]) byPlat[pid] = {};
      byPlat[pid][item.feature] = item;
    });
    state.accountFeatures = byPlat;
    saveState(state);
    return list;
  }

  async function enableAccountEngagement(accountIds) {
    const { workspaceId } = await ensureBackendSession();
    const ids = Array.isArray(accountIds) && accountIds.length ? accountIds : getConnectedBackendAccountIds();
    if (!ids.length) return [];
    const choices = ids.map(id => ({
      account_id: id,
      feature: 'engagement',
      enabled: true,
      source: 'liftx_dashboard'
    }));
    const res = await apiFetch('/account-features', {
      method: 'POST',
      body: JSON.stringify({ workspace_id: workspaceId, choices })
    });
    const raw = await res.json();
    const list = Array.isArray(raw) ? raw : (Array.isArray(raw && raw.features) ? raw.features : []);
    await syncAccountFeatures(ids).catch(() => {});
    return list;
  }

  async function fetchPostComments(target) {
    await ensureBackendSession();
    const path = target && target.renditionId
      ? '/renditions/' + encodeURIComponent(target.renditionId) + '/comments'
      : (target && target.importedPostId ? '/imported-posts/' + encodeURIComponent(target.importedPostId) + '/comments' : '');
    if (!path) return [];
    const res = await apiFetch(path);
    const data = await res.json();
    return (data && Array.isArray(data.comments)) ? data.comments : [];
  }

  async function replyToComment(commentId, body) {
    await ensureBackendSession();
    const res = await apiFetch('/comments/' + encodeURIComponent(commentId) + '/reply', {
      method: 'POST',
      body: JSON.stringify({ body: String(body || '').trim() })
    });
    return res.json();
  }

  async function hideComment(commentId) {
    await ensureBackendSession();
    const res = await apiFetch('/comments/' + encodeURIComponent(commentId) + '/hide', {
      method: 'POST',
      body: JSON.stringify({})
    });
    return res.json();
  }

  async function deleteComment(commentId) {
    await ensureBackendSession();
    const res = await apiFetch('/comments/' + encodeURIComponent(commentId), {
      method: 'DELETE'
    });
    return res.json();
  }

  async function fetchAccountStories(accountId, pidHint) {
    if (!accountId) return [];
    await ensureBackendSession();
    const res = await apiFetch('/accounts/' + encodeURIComponent(accountId) + '/stories');
    const data = await res.json();
    const stories = (data && Array.isArray(data.stories)) ? data.stories : [];
    const state = loadState();
    const pid = pidHint || 'ig';
    state.accountStories = Object.assign({}, state.accountStories || {});
    state.accountStories[pid] = { stories, loadedAt: new Date().toISOString() };
    saveState(state);
    return stories;
  }

  async function fetchAccountAudience(accountId, pidHint) {
    if (!accountId) return null;
    await ensureBackendSession();
    const res = await apiFetch('/accounts/' + encodeURIComponent(accountId) + '/audience');
    const data = await res.json();
    const state = loadState();
    const pid = pidHint || 'ig';
    state.accountAudience = Object.assign({}, state.accountAudience || {});
    state.accountAudience[pid] = Object.assign({ loadedAt: new Date().toISOString() }, data || {});
    saveState(state);
    return state.accountAudience[pid];
  }

  async function ensureAnalyticsEnabledForConnected() {
    const ids = getConnectedBackendAccountIds();
    if (!ids.length) return { enabledCount: 0, features: [] };
    const features = await syncAccountFeatures(ids);
    const toEnable = features
      .filter(f => f && f.feature === 'analytics' && f.supported && !f.stored_enabled)
      .map(f => f.social_account_id)
      .filter(Boolean);
    const toEnableEngagement = features
      .filter(f => f && f.feature === 'engagement' && f.supported && !f.stored_enabled)
      .map(f => f.social_account_id)
      .filter(Boolean);
    if (toEnable.length) {
      await enableAccountAnalytics(toEnable);
      await refreshBackendAnalytics().catch(() => {});
    }
    if (toEnableEngagement.length) {
      await enableAccountEngagement(toEnableEngagement).catch(() => {});
    }
    return { enabledCount: toEnable.length, features };
  }

  async function syncAccountPostImports(accountId, pidHint) {
    if (!accountId) return null;
    const { workspaceId } = await ensureBackendSession();
    const res = await apiFetch(
      '/accounts/' + encodeURIComponent(accountId) +
      '/post-imports?workspace_id=' + encodeURIComponent(workspaceId) +
      '&limit=50'
    );
    const data = await res.json();
    const pid = pidHint || normalizeAnalyticsPlatform(data && data.platform);
    if (pid) {
      const state = loadState();
      state.postImports = Object.assign({}, state.postImports || {});
      state.postImports[pid] = data;
      saveState(state);
    }
    return data;
  }

  async function setAccountPostImports(accountId, enabled, pidHint, backfillDays) {
    if (!accountId) return null;
    const { workspaceId } = await ensureBackendSession();
    const basePayload = { workspace_id: workspaceId, enabled: !!enabled };
    const payload = Object.assign({}, basePayload);
    if (enabled) {
      const days = Number.isFinite(Number(backfillDays)) ? Number(backfillDays) : 3650;
      if (days > 0) payload.backfill_days = days;
    }
    let res;
    try {
      res = await apiFetch('/accounts/' + encodeURIComponent(accountId) + '/post-imports', {
        method: 'PUT',
        body: JSON.stringify(payload)
      });
    } catch (err) {
      if (payload.backfill_days && err && (err.status === 422 || err.status === 400)) {
        res = await apiFetch('/accounts/' + encodeURIComponent(accountId) + '/post-imports', {
          method: 'PUT',
          body: JSON.stringify(basePayload)
        });
      } else {
        throw err;
      }
    }
    const data = await res.json();
    const pid = pidHint || normalizeAnalyticsPlatform(data && data.platform);
    if (pid) {
      const state = loadState();
      state.postImports = Object.assign({}, state.postImports || {});
      state.postImports[pid] = data;
      saveState(state);
    }
    return data;
  }

  let _syncImportsPromise = null;
  function syncAllPostImports() {
    if (_syncImportsPromise) return _syncImportsPromise;
    _syncImportsPromise = _syncAllPostImportsImpl().finally(() => { _syncImportsPromise = null; });
    return _syncImportsPromise;
  }
  async function _syncAllPostImportsImpl() {
    const state = loadState();
    const pairs = PLATFORMS
      .map(p => ({ pid: p.id, id: state.accounts && state.accounts[p.id] && state.accounts[p.id].connected ? state.accounts[p.id].backendAccountId : null }))
      .filter(x => x.id);
    if (!pairs.length) return {};
    const { workspaceId } = await ensureBackendSession();
    const results = await Promise.allSettled(pairs.map(async x => {
      const res = await apiFetch(
        '/accounts/' + encodeURIComponent(x.id) +
        '/post-imports?workspace_id=' + encodeURIComponent(workspaceId) +
        '&limit=50'
      );
      const data = await res.json();
      return { pid: x.pid, data };
    }));
    const latest = loadState();
    latest.postImports = Object.assign({}, latest.postImports || {});
    let changed = false;
    results.forEach(r => {
      if (r.status === 'fulfilled' && r.value && r.value.pid) {
        latest.postImports[r.value.pid] = r.value.data;
        changed = true;
      }
    });
    if (changed) saveState(latest);
    return latest.postImports;
  }

  function getAccountsPendingHistoryChoice(state) {
    const st = state || loadState();
    const prefs = Object.assign({}, (st && st.historyPreferences) || {});
    const imports = (st && st.postImports) || {};
    const features = (st && st.accountFeatures) || {};
    let hydrated = false;
    const pending = PLATFORMS
      .map(p => {
        const acc = st.accounts && st.accounts[p.id];
        if (!acc || !acc.connected || !acc.backendAccountId) return null;
        if (prefs[acc.backendAccountId]) return null;
        const imp = imports[p.id];
        const feat = features[p.id];
        const alreadyConfiguredInCloud = !!(
          (imp && (imp.enabled === true || (Array.isArray(imp.posts) && imp.posts.length > 0))) ||
          (feat && feat.analytics && feat.analytics.stored_enabled === true)
        );
        if (alreadyConfiguredInCloud) {
          prefs[acc.backendAccountId] = {
            mode: (imp && imp.enabled) ? 'past' : 'fresh',
            decidedAt: new Date().toISOString(),
            platformId: p.id,
            hydratedFromCloud: true
          };
          hydrated = true;
          return null;
        }
        return {
          pid: p.id,
          name: p.name,
          id: acc.backendAccountId,
          handle: acc.handle || '',
          displayName: acc.displayName || p.name
        };
      })
      .filter(Boolean);
    if (hydrated && !state) {
      st.historyPreferences = prefs;
      saveState(st);
    }
    return pending;
  }

  function openSyncPreferenceModal(pendingList, onDone) {
    const list = Array.isArray(pendingList) && pendingList.length ? pendingList : getAccountsPendingHistoryChoice();
    if (!list.length) return;
    const ids = list.map(x => x.id).filter(Boolean);
    enableAccountAnalytics(ids).then(() => refreshBackendAnalytics().catch(() => {})).catch(() => {});

    const namesHtml = list.map(x =>
      `<span class="status-pill ready" style="display:inline-flex;align-items:center;gap:6px;"><strong>${escapeHtml(x.name)}</strong>${x.handle ? ' · ' + escapeHtml(x.handle) : ''}</span>`
    ).join(' ');

    openModal({
      title: list.length === 1 ? `Account Connected — ${list[0].name}` : `${list.length} Accounts Connected`,
      bodyHtml: `
        <div style="display:grid;gap:12px;">
          <div style="display:flex;flex-wrap:wrap;gap:6px;">${namesHtml}</div>
          <div class="small" style="line-height:1.5;">
            <strong>Live profile &amp; follower tracking is already ON.</strong> Choose whether LIFTX should also pull your past posts or start fresh from today:
          </div>
          <div style="display:grid;gap:8px;">
            <div class="card" style="padding:12px;border:1px solid var(--border);">
              <div style="font-weight:600;font-size:13.5px;margin-bottom:3px;">Import Past History</div>
              <div class="small muted">Pull existing posts and historical activity alongside your live followers, profile details, and ongoing performance.</div>
            </div>
            <div class="card" style="padding:12px;border:1px solid var(--border);">
              <div style="font-weight:600;font-size:13.5px;margin-bottom:3px;">Start Fresh from Today</div>
              <div class="small muted">Skip older posts. Still tracks your current followers, profile details, and all new growth &amp; posts starting right now.</div>
            </div>
          </div>
        </div>
      `,
      footerHtml: `
        <button type="button" class="btn" id="sa-sync-pref-fresh">Start Fresh from Today</button>
        <button type="button" class="btn btn-primary" id="sa-sync-pref-past">Import Past History</button>
      `
    });

    async function applyChoice(mode) {
      const freshBtn = document.getElementById('sa-sync-pref-fresh');
      const pastBtn = document.getElementById('sa-sync-pref-past');
      if (freshBtn) freshBtn.disabled = true;
      if (pastBtn) pastBtn.disabled = true;
      if (mode === 'past' && pastBtn) pastBtn.textContent = 'Importing…';
      if (mode === 'fresh' && freshBtn) freshBtn.textContent = 'Saving…';
      try {
        const st = loadState();
        st.historyPreferences = Object.assign({}, st.historyPreferences || {});
        const nowIso = new Date().toISOString();
        list.forEach(x => {
          st.historyPreferences[x.id] = { mode, decidedAt: nowIso, platformId: x.pid };
        });
        saveState(st);
        await enableAccountAnalytics(ids).catch(() => {});
        if (mode === 'past') {
          await Promise.allSettled(list.map(x => setAccountPostImports(x.id, true, x.pid, 3650)));
        } else {
          await Promise.allSettled(list.map(x => setAccountPostImports(x.id, false, x.pid)));
        }
        await refreshBackendAnalytics().catch(() => {});
        await Promise.allSettled([
          syncBackendAnalytics(st.analyticsDays || 30),
          syncAllPostImports()
        ]);
        closeModal();
        toast(mode === 'past'
          ? 'Capturing live followers & importing past history'
          : 'Tracking live followers & channel growth from today');
        if (onDone) onDone();
      } catch (err) {
        closeModal();
        toast((err && err.message) || 'Saved preference', false);
        if (onDone) onDone();
      }
    }

    const freshBtn = document.getElementById('sa-sync-pref-fresh');
    const pastBtn = document.getElementById('sa-sync-pref-past');
    if (freshBtn) freshBtn.onclick = () => applyChoice('fresh');
    if (pastBtn) pastBtn.onclick = () => applyChoice('past');
  }

  async function enableAllSupportedPostImports(backfillDays) {
    const current = await syncAllPostImports();
    const state = loadState();
    const prefs = state.historyPreferences || {};
    const days = Number.isFinite(Number(backfillDays)) ? Number(backfillDays) : 3650;
    const toEnable = PLATFORMS
      .map(p => {
        const acc = state.accounts && state.accounts[p.id];
        const imp = current && current[p.id];
        const pref = acc && acc.backendAccountId ? prefs[acc.backendAccountId] : null;
        if (pref && pref.mode === 'fresh') return null;
        if (acc && acc.connected && acc.backendAccountId && pref && pref.mode === 'past' && imp && imp.supported && (!imp.enabled || !Array.isArray(imp.posts) || imp.posts.length === 0)) {
          return { pid: p.id, id: acc.backendAccountId };
        }
        return null;
      })
      .filter(Boolean);
    if (!toEnable.length) return { enabledCount: 0 };
    await Promise.allSettled(toEnable.map(x => setAccountPostImports(x.id, true, x.pid, days)));
    return { enabledCount: toEnable.length };
  }

  async function retryFailedPublication(publicationId) {
    await ensureBackendSession();
    const res = await apiFetch('/publications/' + encodeURIComponent(publicationId) + '/retry-failed', {
      method: 'POST',
      body: JSON.stringify({})
    });
    return res.json();
  }

  async function cancelPublication(publicationId, expectedRevision) {
    await ensureBackendSession();
    const res = await apiFetch('/publications/' + encodeURIComponent(publicationId) + '/cancel', {
      method: 'POST',
      body: JSON.stringify({ expected_revision: Number(expectedRevision) || 1 })
    });
    return res.json();
  }

  async function deletePublication(publicationId, expectedRevision) {
    await ensureBackendSession();
    const rev = Number(expectedRevision) || 1;
    const res = await apiFetch('/publications/' + encodeURIComponent(publicationId) + '?confirm=true&expected_revision=' + encodeURIComponent(rev), {
      method: 'DELETE'
    });
    return res.json();
  }

  async function openSetupModal(platformId, onDone) {
    const p = PLATFORMS.find(x => x.id === platformId);
    if (!p) return;
    try {
      const { workspaceId } = await ensureBackendSession();
      const backendPlatform = BACKEND_PLATFORM_MAP[platformId] || platformId;
      const res = await apiFetch('/accounts/' + encodeURIComponent(backendPlatform) + '/auth-url?workspace_id=' + encodeURIComponent(workspaceId));
      const data = await res.json();
      if (data && data.url) {
        try { sessionStorage.setItem('lx_oauth_pending', '1'); } catch (e) {}
        window.location.href = data.url;
        return;
      }
      toast(p.name + ' OAuth URL was not returned by the server.', true);
    } catch (err) {
      if (err && err.status === 404) {
        toast(p.name + ' OAuth is not configured on the server.', true);
      } else if (err && err.message !== 'Not signed in' && err.message !== 'Session expired') {
        toast((err && err.message) ? err.message : ('Failed to start ' + p.name + ' OAuth'), true);
      }
    }
  }
  

  function formatTokenExpiryNote(acc) {
    if (!acc || !acc.connected) return { label: 'Connect via official OAuth 2.0', expired: false, expiringSoon: false };
    const scopesCount = Array.isArray(acc.grantedScopes) ? acc.grantedScopes.length : 0;
    const scopePart = scopesCount > 0 ? (scopesCount + ' scopes') : '';
    if (!acc.tokenExpiresAt) {
      return { label: scopePart ? ('OAuth 2.0 active · ' + scopePart) : 'OAuth 2.0 encrypted · Live sync active', expired: false, expiringSoon: false };
    }
    const msLeft = new Date(acc.tokenExpiresAt).getTime() - Date.now();
    if (isNaN(msLeft)) return { label: 'OAuth 2.0 encrypted', expired: false, expiringSoon: false };
    if (msLeft <= 0) return { label: 'Token expired · Click Re-authorize', expired: true, expiringSoon: false };
    const daysLeft = Math.floor(msLeft / 86400000);
    const hrsLeft = Math.max(1, Math.floor(msLeft / 3600000));
    const timeStr = daysLeft >= 1 ? (daysLeft + 'd left') : (hrsLeft + 'h left');
    const expiringSoon = daysLeft < 7;
    return {
      label: (expiringSoon ? 'Expires soon (' + timeStr + ') · Reconnect' : ('Token healthy · ' + timeStr)) + (scopePart ? ' · ' + scopePart : ''),
      expired: false,
      expiringSoon
    };
  }

  function openManageModal(platformId, onDone, opts) {
    const p = PLATFORMS.find(x => x.id === platformId);
    if (!p) return;
    const fromAccounts = !!(opts && opts.fromAccounts);
    const s = loadState();
    const acc = s.accounts[platformId];
    const tokenHealth = formatTokenExpiryNote(acc);
    const scopeList = Array.isArray(acc.grantedScopes) ? acc.grantedScopes : [];
    openModal({
      title: `Manage ${p.name}`,
      bodyHtml: `
        <div class="check-row">
          <div>
            <div style="font-weight:600;">${escapeHtml(acc.displayName || p.name)}</div>
            <div class="small muted">${escapeHtml(acc.handle || p.placeholder)}</div>
          </div>
          <span class="status-pill ${tokenHealth.expired ? 'warn' : 'ready'}">${tokenHealth.expired ? 'Reconnect Needed' : 'Connected'}</span>
        </div>
        <div style="padding:8px 11px;border-radius:10px;border:1px solid var(--border);background:var(--surface-subtle);font-size:12px;">
          <div style="font-weight:600;color:${(tokenHealth.expired || tokenHealth.expiringSoon) ? 'var(--warn, #D97706)' : 'var(--text)'};">${escapeHtml(tokenHealth.label)}</div>
          ${scopeList.length ? `<div class="small muted" style="margin-top:4px;word-break:break-word;">Granted scopes: ${escapeHtml(scopeList.join(', '))}</div>` : ''}
        </div>
        <div>
          <label class="field-label">Update Handle</label>
          <input class="input" id="sa-mgr-handle" value="${acc.handle || ''}">
        </div>
        <label class="check-row">
          <span class="small">Pause publishing to ${p.name}</span>
          <input type="checkbox" id="sa-mgr-paused" ${acc.rules.paused ? 'checked' : ''}>
        </label>
        ${acc.backendAccountId ? `
        <label class="check-row">
          <span class="small">Import past ${p.name} posts (followers &amp; live metrics always ON)</span>
          <input type="checkbox" id="sa-mgr-import-past" ${((s.historyPreferences && s.historyPreferences[acc.backendAccountId] && s.historyPreferences[acc.backendAccountId].mode) === 'past') ? 'checked' : ''}>
        </label>` : ''}
      `,
      footerHtml: `
        ${fromAccounts ? '<button type="button" class="btn" id="sa-mgr-back">← Back</button>' : ''}
        <button type="button" class="btn btn-danger" id="sa-mgr-disconnect">Disconnect</button>
        <button type="button" class="btn" id="sa-mgr-reauth" title="Re-authorize OAuth permissions for ${p.name}">Re-authorize</button>
        <button type="button" class="btn btn-primary" id="sa-mgr-save">Save Changes</button>
      `
    });
    const backBtn = document.getElementById('sa-mgr-back');
    if (backBtn) backBtn.onclick = () => openAccountsModal(onDone);
    const reauthBtn = document.getElementById('sa-mgr-reauth');
    if (reauthBtn) reauthBtn.onclick = () => { closeModal(); openSetupModal(platformId, onDone); };
    document.getElementById('sa-mgr-disconnect').onclick = async () => {
      const discBtn = document.getElementById('sa-mgr-disconnect');
      if (discBtn) { discBtn.disabled = true; discBtn.textContent = 'Revoking…'; }
      const st = loadState();
      const backendId = st.accounts[platformId] && st.accounts[platformId].backendAccountId;
      let revokedOnServer = false;
      if (backendId) {
        try {
          await apiFetch('/accounts/' + encodeURIComponent(backendId) + '/grant', { method: 'DELETE' });
          revokedOnServer = true;
        } catch (err) {
          try {
            await apiFetch('/accounts/' + encodeURIComponent(backendId), { method: 'DELETE' });
            revokedOnServer = true;
          } catch (err2) {
            if (discBtn) { discBtn.disabled = false; discBtn.textContent = 'Disconnect'; }
            toast('Failed to revoke token on server: ' + ((err2 && err2.message) || (err && err.message) || 'error'), true);
            return;
          }
        }
      }
      st.accounts[platformId].connected = false;
      st.accounts[platformId].backendAccountId = null;
      st.accounts[platformId].handle = '';
      st.accounts[platformId].displayName = '';
      if (backendId && st.historyPreferences && st.historyPreferences[backendId]) {
        delete st.historyPreferences[backendId];
      }
      // Clear cached platform data immediately so disconnected accounts never leave ghost numbers behind.
      if (st.postImports && st.postImports[platformId]) delete st.postImports[platformId];
      if (st.accountFeatures && st.accountFeatures[platformId]) delete st.accountFeatures[platformId];
      if (st.accountStories && st.accountStories[platformId]) delete st.accountStories[platformId];
      if (st.accountAudience && st.accountAudience[platformId]) delete st.accountAudience[platformId];
      if (st.analytics && typeof st.analytics === 'object') {
        if (Array.isArray(st.analytics.accounts)) {
          st.analytics.accounts = st.analytics.accounts.filter(a => a && normalizeAnalyticsPlatform(a.platform || a.platformId) !== platformId);
        }
        if (Array.isArray(st.analytics.content)) {
          st.analytics.content = st.analytics.content.filter(c => c && normalizeAnalyticsPlatform(c.platform || c.platformId) !== platformId);
        }
        const anyLeft = PLATFORMS.some(pl => st.accounts[pl.id] && st.accounts[pl.id].connected);
        if (!anyLeft) {
          st.analytics = null;
        }
      }
      saveState(st);
      if (revokedOnServer) {
        await syncBackendAccounts().catch(() => {});
      }
      addAudit(`Disconnected ${p.name}`, revokedOnServer ? 'Revoked OAuth grant & wiped server token' : 'Removed active session');
      closeModal();
      toast(revokedOnServer ? `${p.name} disconnected & OAuth token revoked` : `${p.name} disconnected`);
      if (onDone) onDone();
    };
    document.getElementById('sa-mgr-save').onclick = async () => {
      const st = loadState();
      const h = document.getElementById('sa-mgr-handle').value.trim();
      if (h) st.accounts[platformId].handle = h;
      st.accounts[platformId].rules.paused = document.getElementById('sa-mgr-paused').checked;
      const pastEl = document.getElementById('sa-mgr-import-past');
      if (pastEl && acc.backendAccountId) {
        const wantPast = pastEl.checked;
        st.historyPreferences = Object.assign({}, st.historyPreferences || {});
        st.historyPreferences[acc.backendAccountId] = { mode: wantPast ? 'past' : 'fresh', decidedAt: new Date().toISOString(), platformId };
        saveState(st);
        await setAccountPostImports(acc.backendAccountId, wantPast, platformId, 3650).catch(() => {});
      } else {
        saveState(st);
      }
      addAudit(`Updated ${p.name}`, `Paused: ${st.accounts[platformId].rules.paused}`);
      closeModal();
      toast(`${p.name} updated`);
      if (onDone) onDone();
    };
  }

  function openProfileModal(onDone) {
    const s = loadState();
    const tz = (Intl.DateTimeFormat && Intl.DateTimeFormat().resolvedOptions().timeZone) || s.profile.timezone || 'UTC';
    openModal({
      title: 'Profile Settings',
      bodyHtml: `
        <div>
          <label class="field-label">Display Name</label>
          <input class="input" id="sa-prof-name" value="${escapeHtml(s.profile.name || '')}">
        </div>
        <div>
          <label class="field-label">Username</label>
          <input class="input" id="sa-prof-username" value="${escapeHtml(s.profile.username || '')}" placeholder="e.g. mandeep">
        </div>
        ${s.profile.email ? `<div><label class="field-label">Email</label><input class="input" value="${escapeHtml(s.profile.email)}" disabled></div>` : ''}
        <div>
          <label class="field-label">Bio / Title (shown in post previews)</label>
          <input class="input" id="sa-prof-role" value="${escapeHtml(s.profile.role || '')}" placeholder="e.g. Creator & Builder">
        </div>
        <div>
          <label class="field-label">Local Timezone</label>
          <input class="input" value="${escapeHtml(tz)}" disabled>
        </div>
        <div style="display:grid;gap:8px;padding-top:10px;border-top:1px solid var(--border);margin-top:4px;">
          <div style="font-size:11px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;color:var(--muted);">Data &amp; Account Lifecycle</div>
          <div style="display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap;">
            <button type="button" class="btn btn-sm" id="sa-prof-export">Export 1-Yr History (JSON)</button>
            <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap;">
              <button type="button" class="btn btn-sm" id="sa-prof-req-delete" title="Submit a request for admin/developer review with optional emailed data copy">Request Data Deletion…</button>
              ${(s.backend && s.backend.token && s.profile.email) ? '<button type="button" class="btn btn-sm" id="sa-prof-deactivate" title="Pause channels and keep up to 1 year of history">Deactivate…</button>' : ''}
              ${(s.backend && s.backend.token && s.profile.email) ? '<button type="button" class="btn btn-sm btn-danger" id="sa-prof-delete">Delete Permanently…</button>' : '<a href="data-deletion.html" class="btn btn-sm btn-danger" style="text-decoration:none;">Delete Permanently…</a>'}
            </div>
          </div>
          <div style="font-size:11.5px;color:var(--muted);line-height:1.45;">Request Data Deletion queues your request for admin review (with an optional copy emailed first). Deactivating pauses channels and retains up to 1 year of history. Permanent deletion erases everything immediately.</div>
        </div>
      `,
      footerHtml: `
        <button type="button" class="btn" id="sa-prof-cancel">Cancel</button>
        <button type="button" class="btn btn-primary" id="sa-prof-save">Save Profile</button>
      `
    });
    const expBtn = document.getElementById('sa-prof-export');
    if (expBtn) expBtn.onclick = async () => {
      const st = loadState();
      let payload = {
        exported_at: new Date().toISOString(),
        profile: st.profile,
        achievements: st.achievements,
        templates: st.templates,
        auditLog: st.auditLog
      };
      let filename = 'liftx-workspace-export.json';
      if (st.backend && st.backend.token && st.backend.workspaceId) {
        expBtn.disabled = true;
        expBtn.textContent = 'Exporting…';
        try {
          const ledger = await exportLedgerHistory(365);
          payload = Object.assign({ ledger }, payload);
          filename = 'liftx-history-export-' + new Date().toISOString().slice(0, 10) + '.json';
        } catch (err) {
          toast('Exported local workspace snapshot (history sync unavailable)', true);
        } finally {
          expBtn.disabled = false;
          expBtn.textContent = 'Export 1-Yr History (JSON)';
        }
      }
      const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' });
      const a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = filename;
      a.click();
      URL.revokeObjectURL(a.href);
      toast('History exported');
    };
    const deactBtn = document.getElementById('sa-prof-deactivate');
    if (deactBtn) deactBtn.onclick = () => {
      const st = loadState();
      const acctEmail = String((st.profile && st.profile.email) || '').trim();
      openModal({
        title: 'Deactivate Account',
        bodyHtml: `
          <div style="display:grid;gap:10px;font-size:13px;line-height:1.5;">
            <p style="margin:0;">Deactivating signs you out and pauses all connected channels immediately so no background polling runs.</p>
            <p style="margin:0;color:var(--muted);">Up to <strong>1 year (365 days)</strong> of your analytics history ledger is retained so signing back in restores your charts. Data auto-purges after 365 days. Want immediate permanent erasure instead? Use <a href="data-deletion.html">Delete Permanently</a>.</p>
            <div>
              <label class="field-label" for="sa-deact-email">Type your email to confirm (${escapeHtml(acctEmail)})</label>
              <input class="input" id="sa-deact-email" type="email" autocomplete="off" placeholder="${escapeHtml(acctEmail)}">
            </div>
            <div id="sa-deact-err" style="color:var(--danger, #DC2626);font-size:12px;display:none;"></div>
          </div>
        `,
        footerHtml: `
          <button type="button" class="btn" id="sa-deact-cancel">Cancel</button>
          <button type="button" class="btn btn-danger" id="sa-deact-confirm">Deactivate Account</button>
        `
      });
      document.getElementById('sa-deact-cancel').onclick = () => openProfileModal(onDone);
      document.getElementById('sa-deact-confirm').onclick = async () => {
        const inputEl = document.getElementById('sa-deact-email');
        const errEl = document.getElementById('sa-deact-err');
        const confirmBtn = document.getElementById('sa-deact-confirm');
        const entered = String((inputEl && inputEl.value) || '').trim();
        if (entered.toLowerCase() !== acctEmail.toLowerCase()) {
          if (errEl) { errEl.textContent = 'Please type your exact account email to confirm.'; errEl.style.display = 'block'; }
          return;
        }
        try {
          if (errEl) errEl.style.display = 'none';
          if (confirmBtn) { confirmBtn.disabled = true; confirmBtn.textContent = 'Deactivating…'; }
          await deactivateBackendAccount(entered);
          closeModal();
          toast('Account deactivated — channels paused');
          setTimeout(() => { window.location.replace('index.html'); }, 300);
        } catch (err) {
          if (confirmBtn) { confirmBtn.disabled = false; confirmBtn.textContent = 'Deactivate Account'; }
          if (errEl) { errEl.textContent = (err && err.message) || 'Could not deactivate account right now.'; errEl.style.display = 'block'; }
        }
      };
    };
    const reqDelBtn = document.getElementById('sa-prof-req-delete');
    if (reqDelBtn) reqDelBtn.onclick = () => openDataDeletionRequestModal(() => openProfileModal(onDone));
    const delBtn = document.getElementById('sa-prof-delete');
    if (delBtn) delBtn.onclick = () => openPermanentDeleteModal(() => openProfileModal(onDone));
    document.getElementById('sa-prof-cancel').onclick = closeModal;
    document.getElementById('sa-prof-save').onclick = async () => {
      const saveBtn = document.getElementById('sa-prof-save');
      const newName = document.getElementById('sa-prof-name').value.trim();
      const newUsername = document.getElementById('sa-prof-username').value.trim();
      const newRole = document.getElementById('sa-prof-role').value.trim();
      const st = loadState();
      if (newName) st.profile.name = newName;
      if (newUsername) st.profile.username = newUsername;
      if (newRole) st.profile.role = newRole;
      st.profile.initials = computeInitials(st.profile.name, st.profile.email);
      saveState(st);
      if (st.backend && st.backend.token) {
        try {
          if (saveBtn) { saveBtn.disabled = true; saveBtn.textContent = 'Saving…'; }
          await updateBackendProfile({ display_name: st.profile.name, username: newUsername || undefined });
          closeModal();
          toast('Profile synced to account');
        } catch (err) {
          closeModal();
          toast('Saved locally (server sync failed: ' + (err && err.message ? err.message : 'error') + ')', true);
        }
      } else {
        closeModal();
        toast('Profile saved');
      }
      if (onDone) onDone();
    };
  }

  function openDataDeletionRequestModal(onCancel) {
    const s = loadState();
    const isSignedIn = Boolean(s.backend && s.backend.token && s.profile && s.profile.email);
    const acctEmail = isSignedIn ? String(s.profile.email).trim() : '';
    openModal({
      title: 'Request Data Deletion',
      bodyHtml: `
        <div style="display:grid;gap:11px;font-size:13px;line-height:1.5;">
          <div id="sa-ddr-existing" style="display:none;padding:9px 11px;border-radius:10px;border:1px solid rgba(37,99,235,0.28);background:var(--accent-bg, rgba(37,99,235,0.08));font-size:12px;"></div>
          <p style="margin:0;">Submit a request to have your LIFTX account and data deleted. Once an admin or developer reviews and approves it, all workspace records, OAuth tokens, history ledger rows, and uploaded media will be permanently erased.</p>
          <div>
            <label class="field-label" for="sa-ddr-email">Account Email</label>
            <input class="input" id="sa-ddr-email" type="email" autocomplete="email" placeholder="you@example.com" value="${escapeHtml(acctEmail)}" ${isSignedIn ? 'readonly' : ''}>
          </div>
          <label style="display:flex;align-items:flex-start;gap:9px;padding:9px 11px;border:1px solid var(--border);border-radius:10px;background:var(--surface-subtle);cursor:pointer;">
            <input type="checkbox" id="sa-ddr-copy" style="margin-top:2px;">
            <span style="font-size:12.5px;"><strong>Send me a copy of my data by email before deleting</strong><br><span class="muted">We'll prepare your export and email it to the address above prior to completing deletion.</span></span>
          </label>
          <div>
            <label class="field-label" for="sa-ddr-note">Optional Note</label>
            <textarea class="textarea" id="sa-ddr-note" rows="2" maxlength="1000" placeholder="Anything you'd like the team to know (optional)…"></textarea>
          </div>
          <div id="sa-ddr-err" style="color:var(--danger, #DC2626);font-size:12px;display:none;"></div>
          <div id="sa-ddr-success" style="display:none;padding:10px 12px;border-radius:10px;border:1px solid rgba(16,185,129,0.35);background:rgba(16,185,129,0.09);font-size:12.5px;"></div>
        </div>
      `,
      footerHtml: `
        <button type="button" class="btn" id="sa-ddr-cancel">${onCancel ? 'Back' : 'Close'}</button>
        <button type="button" class="btn btn-danger" id="sa-ddr-submit">Submit Deletion Request</button>
      `
    });
    const cancelBtn = document.getElementById('sa-ddr-cancel');
    if (cancelBtn) cancelBtn.onclick = () => { if (onCancel) onCancel(); else closeModal(); };
    if (isSignedIn) {
      listMyDataDeletionRequests().then(res => {
        const list = (res && Array.isArray(res.requests)) ? res.requests : [];
        const openReq = list.find(r => r.status === 'pending' || r.status === 'copy_sent');
        const box = document.getElementById('sa-ddr-existing');
        if (openReq && box) {
          box.style.display = 'block';
          const statusLbl = openReq.status === 'copy_sent' ? 'Copy Sent · Awaiting Deletion Approval' : 'Pending Admin Review';
          box.innerHTML = '<strong>Existing Request (' + escapeHtml(openReq.id) + '):</strong> ' + escapeHtml(statusLbl) + (openReq.want_copy ? ' · Copy requested' : '');
        }
      }).catch(() => {});
    }
    const submitBtn = document.getElementById('sa-ddr-submit');
    if (submitBtn) submitBtn.onclick = async () => {
      const emailEl = document.getElementById('sa-ddr-email');
      const copyEl = document.getElementById('sa-ddr-copy');
      const noteEl = document.getElementById('sa-ddr-note');
      const errEl = document.getElementById('sa-ddr-err');
      const okEl = document.getElementById('sa-ddr-success');
      const emailVal = String((emailEl && emailEl.value) || '').trim();
      const wantCopy = Boolean(copyEl && copyEl.checked);
      const noteVal = String((noteEl && noteEl.value) || '').trim();
      if (!emailVal || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(emailVal)) {
        if (errEl) { errEl.textContent = 'Please enter a valid email address.'; errEl.style.display = 'block'; }
        return;
      }
      if (errEl) errEl.style.display = 'none';
      submitBtn.disabled = true;
      submitBtn.textContent = 'Submitting…';
      try {
        const res = await submitDataDeletionRequest({ email: emailVal, want_copy: wantCopy, note: noteVal });
        if (okEl) {
          okEl.style.display = 'block';
          okEl.innerHTML = '<strong>Request submitted (' + escapeHtml(res.id || 'queued') + ')</strong><br>'
            + escapeHtml(res.message || 'An admin or developer will review your request.')
            + (isSignedIn && wantCopy ? '<div style="margin-top:8px;"><button type="button" class="btn btn-sm" id="sa-ddr-dl-now">Download Copy Now (JSON)</button></div>' : '');
          const dlNow = document.getElementById('sa-ddr-dl-now');
          if (dlNow) dlNow.onclick = async () => {
            dlNow.disabled = true;
            dlNow.textContent = 'Preparing…';
            try {
              const ledger = await exportLedgerHistory(365);
              const blob = new Blob([JSON.stringify({ exported_at: new Date().toISOString(), profile: loadState().profile, ledger }, null, 2)], { type: 'application/json' });
              const a = document.createElement('a');
              a.href = URL.createObjectURL(blob);
              a.download = 'liftx-data-copy-' + new Date().toISOString().slice(0, 10) + '.json';
              a.click();
              URL.revokeObjectURL(a.href);
              toast('Data copy downloaded');
            } catch (_) {
              toast('Could not prepare download right now — admin will email it before deleting.', true);
            } finally {
              dlNow.disabled = false;
              dlNow.textContent = 'Download Copy Now (JSON)';
            }
          };
        }
        submitBtn.textContent = 'Submitted ✓';
        toast('Data deletion request submitted');
      } catch (err) {
        submitBtn.disabled = false;
        submitBtn.textContent = 'Submit Deletion Request';
        if (errEl) { errEl.textContent = (err && err.message) || 'Could not submit request right now.'; errEl.style.display = 'block'; }
      }
    };
  }

  const GOOGLE_OAUTH_CLIENT_ID = '972969872640-toqhenvjh95940m3i73s48li2v0gb3i0.apps.googleusercontent.com';
  const DELETE_REAUTH_GRANT_KEY = 'liftx_delete_reauth_grant_v1';
  const DELETE_REAUTH_GRANT_TTL_MS = 5 * 60 * 1000;

  function _randomDeleteNonce(byteLen) {
    const buf = new Uint8Array(byteLen || 24);
    crypto.getRandomValues(buf);
    let bin = '';
    for (let i = 0; i < buf.length; i++) bin += String.fromCharCode(buf[i]);
    return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  }

  function _consumeDeleteReauthGrant(expectedEmail) {
    try {
      const raw = sessionStorage.getItem(DELETE_REAUTH_GRANT_KEY);
      sessionStorage.removeItem(DELETE_REAUTH_GRANT_KEY);
      if (!raw) return '';
      const parsed = JSON.parse(raw);
      if (!parsed || !parsed.grant || !parsed.createdAt) return '';
      if ((Date.now() - parsed.createdAt) > DELETE_REAUTH_GRANT_TTL_MS) return '';
      if (expectedEmail && parsed.email && String(parsed.email).toLowerCase() !== String(expectedEmail).toLowerCase()) return '';
      return String(parsed.grant);
    } catch (_) {
      return '';
    }
  }

  function _isMobileDeleteBrowser() {
    try {
      return /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini|Mobile/i.test(navigator.userAgent || '')
        || (navigator.maxTouchPoints > 1 && window.innerWidth <= 1024);
    } catch (_) {
      return false;
    }
  }

  function _loadGoogleIdentityScript(onReady, onTimeout) {
    if (window.google && window.google.accounts && window.google.accounts.id) {
      onReady();
      return;
    }
    const existing = document.querySelector('script[src="https://accounts.google.com/gsi/client"]');
    if (!existing) {
      const script = document.createElement('script');
      script.src = 'https://accounts.google.com/gsi/client';
      script.async = true;
      script.defer = true;
      document.head.appendChild(script);
    }
    let tries = 0;
    const timer = setInterval(() => {
      tries += 1;
      if (window.google && window.google.accounts && window.google.accounts.id) {
        clearInterval(timer);
        onReady();
      } else if (tries >= 9) {
        clearInterval(timer);
        if (onTimeout) onTimeout();
      }
    }, 200);
  }

  function openPermanentDeleteModal(onCancel) {
    const st = loadState();
    const acctEmail = String((st.profile && st.profile.email) || (st.auth && st.auth.email) || '').trim();
    const isGoogleAuth = Boolean(st.auth && String(st.auth.method || '').toLowerCase() === 'google');
    let pendingReauthGrant = _consumeDeleteReauthGrant(acctEmail);

    openModal({
      title: 'Permanently Delete Account',
      bodyHtml: `
        <div style="display:grid;gap:10px;font-size:13px;line-height:1.5;">
          <p style="margin:0;color:var(--danger, #DC2626);font-weight:600;">This permanently erases your account, connected channel tokens, scheduled posts, uploaded media, and 1-year history ledger immediately. It cannot be undone.</p>
          <p style="margin:0;color:var(--muted);">If you might return later, use <strong>Deactivate</strong> in Profile Settings instead to keep up to 1 year of analytics history.</p>
          <div>
            <label class="field-label" for="sa-del-email">Type your email to confirm (${escapeHtml(acctEmail)})</label>
            <input class="input" id="sa-del-email" type="email" autocomplete="off" placeholder="${escapeHtml(acctEmail)}">
          </div>
          <div id="sa-del-google-wrap" style="display:${isGoogleAuth ? 'grid' : 'none'};gap:8px;">
            <span class="field-label">Fresh Google verification required</span>
            <div id="sa-del-google-status" style="display:${pendingReauthGrant ? 'block' : 'none'};color:var(--success, #16A34A);font-size:12.5px;font-weight:600;">Google identity verified &#10003; — click Permanently Delete Everything below.</div>
            <div id="sa-del-g-btn" style="display:${pendingReauthGrant ? 'none' : 'flex'};justify-content:center;min-height:42px;"></div>
            <button type="button" class="btn" id="sa-del-google-redirect" style="display:none;">Verify with Google</button>
            <button type="button" id="sa-del-google-redirect-link" style="display:${pendingReauthGrant ? 'none' : 'inline'};background:none;border:0;color:var(--muted);font-size:12px;text-decoration:underline;cursor:pointer;padding:0;justify-self:start;">Having trouble with the popup? Verify via redirect &rarr;</button>
          </div>
          <div id="sa-del-pass-wrap" style="display:${isGoogleAuth ? 'none' : 'block'};">
            <label class="field-label" for="sa-del-pass">Current Account Password</label>
            <input class="input" id="sa-del-pass" type="password" autocomplete="current-password" placeholder="Enter your password">
          </div>
          ${isGoogleAuth ? '' : '<button type="button" id="sa-del-use-google" style="background:none;border:0;color:var(--muted);font-size:12px;text-decoration:underline;cursor:pointer;padding:0;justify-self:start;">Use Google verification instead</button>'}
          <div id="sa-del-err" style="color:var(--danger, #DC2626);font-size:12px;display:none;"></div>
        </div>
      `,
      footerHtml: `
        <button type="button" class="btn" id="sa-del-cancel">Cancel</button>
        <button type="button" class="btn btn-danger" id="sa-del-confirm">Permanently Delete Everything</button>
      `
    });

    const errEl = document.getElementById('sa-del-err');
    const googleWrap = document.getElementById('sa-del-google-wrap');
    const googleStatus = document.getElementById('sa-del-google-status');
    const googleBtnWrap = document.getElementById('sa-del-g-btn');
    const googleRedirectBtn = document.getElementById('sa-del-google-redirect');
    const googleRedirectLink = document.getElementById('sa-del-google-redirect-link');
    const passWrap = document.getElementById('sa-del-pass-wrap');
    const useGoogleBtn = document.getElementById('sa-del-use-google');

    function showDeleteErr(msg) {
      if (!errEl) return;
      errEl.textContent = msg;
      errEl.style.display = msg ? 'block' : 'none';
    }

    function markGoogleVerified(grant) {
      pendingReauthGrant = grant;
      showDeleteErr('');
      if (googleBtnWrap) googleBtnWrap.style.display = 'none';
      if (googleRedirectBtn) googleRedirectBtn.style.display = 'none';
      if (googleRedirectLink) googleRedirectLink.style.display = 'none';
      if (googleStatus) googleStatus.style.display = 'block';
    }

    function startRedirectReauth() {
      window.location.assign('signin.html?reauth=delete');
    }

    function setupGoogleReauthUI() {
      if (pendingReauthGrant || !googleWrap) return;
      if (_isMobileDeleteBrowser()) {
        if (googleBtnWrap) googleBtnWrap.style.display = 'none';
        if (googleRedirectLink) googleRedirectLink.style.display = 'none';
        if (googleRedirectBtn) googleRedirectBtn.style.display = '';
        return;
      }
      _loadGoogleIdentityScript(
        () => {
          try {
            const nonce = _randomDeleteNonce(24);
            window.google.accounts.id.initialize({
              client_id: GOOGLE_OAUTH_CLIENT_ID,
              nonce,
              auto_select: false,
              cancel_on_tap_outside: true,
              callback: async (resp) => {
                if (!resp || !resp.credential) {
                  showDeleteErr('Google did not return a verifiable ID token. Please try again.');
                  return;
                }
                try {
                  showDeleteErr('');
                  const reauthRes = await apiFetch('/auth/reauth/google', {
                    method: 'POST',
                    body: JSON.stringify({
                      action: 'account.delete',
                      credential: resp.credential,
                      nonce
                    })
                  });
                  const data = await reauthRes.json().catch(() => ({}));
                  if (!reauthRes.ok || !data.grant) {
                    throw new Error(data.detail || data.error || 'Google reauthentication failed.');
                  }
                  markGoogleVerified(data.grant);
                } catch (e) {
                  showDeleteErr((e && e.message) || 'Google verification failed. Please try again.');
                }
              }
            });
            if (googleBtnWrap && !googleBtnWrap.hasChildNodes()) {
              window.google.accounts.id.renderButton(googleBtnWrap, {
                theme: 'outline',
                size: 'large',
                width: 280,
                text: 'continue_with',
                shape: 'pill'
              });
            }
          } catch (_) {
            if (googleBtnWrap) googleBtnWrap.style.display = 'none';
            if (googleRedirectLink) googleRedirectLink.style.display = 'none';
            if (googleRedirectBtn) googleRedirectBtn.style.display = '';
          }
        },
        () => {
          if (googleBtnWrap) googleBtnWrap.style.display = 'none';
          if (googleRedirectLink) googleRedirectLink.style.display = 'none';
          if (googleRedirectBtn) googleRedirectBtn.style.display = '';
        }
      );
    }

    if (googleRedirectBtn) googleRedirectBtn.onclick = startRedirectReauth;
    if (googleRedirectLink) googleRedirectLink.onclick = startRedirectReauth;
    if (useGoogleBtn) {
      useGoogleBtn.onclick = () => {
        if (passWrap) passWrap.style.display = 'none';
        if (googleWrap) googleWrap.style.display = 'grid';
        useGoogleBtn.style.display = 'none';
        setupGoogleReauthUI();
      };
    }
    if (isGoogleAuth && !pendingReauthGrant) {
      setupGoogleReauthUI();
    }

    document.getElementById('sa-del-cancel').onclick = onCancel || closeModal;
    document.getElementById('sa-del-confirm').onclick = async () => {
      const emailEl = document.getElementById('sa-del-email');
      const passEl = document.getElementById('sa-del-pass');
      const confirmBtn = document.getElementById('sa-del-confirm');
      const entered = String((emailEl && emailEl.value) || '').trim();
      if (entered.toLowerCase() !== acctEmail.toLowerCase()) {
        showDeleteErr('Please type your exact account email to confirm.');
        return;
      }
      const password = passEl ? passEl.value : '';
      if (!pendingReauthGrant && !password) {
        if (isGoogleAuth || (googleWrap && googleWrap.style.display !== 'none')) {
          showDeleteErr('Please verify your Google account first to confirm permanent deletion.');
        } else {
          showDeleteErr('Please enter your password or use Google verification to confirm permanent deletion.');
        }
        return;
      }
      try {
        showDeleteErr('');
        if (confirmBtn) { confirmBtn.disabled = true; confirmBtn.textContent = 'Deleting permanently…'; }
        await deleteAccountPermanently(entered, password, '', pendingReauthGrant);
        pendingReauthGrant = '';
        closeModal();
        toast('Account and all data permanently deleted');
        setTimeout(() => { window.location.replace('index.html'); }, 350);
      } catch (err) {
        pendingReauthGrant = '';
        if (confirmBtn) { confirmBtn.disabled = false; confirmBtn.textContent = 'Permanently Delete Everything'; }
        if (err && err.status === 401 && isGoogleAuth && googleWrap) {
          if (googleStatus) googleStatus.style.display = 'none';
          if (googleBtnWrap) googleBtnWrap.style.display = 'flex';
          if (googleRedirectLink) googleRedirectLink.style.display = 'inline';
          setupGoogleReauthUI();
        }
        showDeleteErr((err && err.status === 401)
          ? 'Fresh verification required — complete Google verification above (or enter your password if you have a password account) and try again.'
          : ((err && err.message) || 'Could not delete account right now.'));
      }
    };
  }

  function openAccountsModal(onDone) {
    const s = loadState();
    const connTotal = PLATFORMS.filter(p => s.accounts[p.id] && s.accounts[p.id].connected).length;
    const rows = PLATFORMS.map(p => {
      const acc = s.accounts[p.id] || {};
      const isConn = !!acc.connected;
      const feat = (s.accountFeatures && s.accountFeatures[p.id] && s.accountFeatures[p.id].analytics) || null;
      const tokenInfo = formatTokenExpiryNote(acc);
      const apiNote = !isConn
        ? 'Connect via official OAuth 2.0'
        : (tokenInfo.expired || tokenInfo.expiringSoon
            ? tokenInfo.label
            : (feat && feat.availability === 'unsupported'
                ? (p.id === 'li' ? 'Posting live · Analytics pending LI review' : (p.id === 'x' ? 'Connected · Analytics needs X Basic tier' : 'Connected · Elevated API tier needed'))
                : (feat && feat.availability === 'missing_scope'
                    ? 'Connected · Reconnect to grant insights scope'
                    : tokenInfo.label)));
      return `
        <div class="check-row" style="padding:10px 12px;">
          <div style="display:flex;align-items:center;gap:10px;min-width:0;">
            <span class="status-dot ${isConn ? 'connected' : ''}" aria-hidden="true"></span>
            <div style="min-width:0;">
              <div style="display:flex;align-items:center;gap:7px;flex-wrap:wrap;">
                <span style="font-weight:600;font-size:13.5px;">${escapeHtml(p.name)}</span>
                <span class="status-pill ${isConn ? (tokenInfo.expired ? 'warn' : 'ok') : ''}">${isConn ? (tokenInfo.expired ? 'Token Expired' : 'Connected') : 'Not connected'}</span>
              </div>
              <div class="small muted" style="margin-top:2px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">${isConn ? (escapeHtml(acc.handle || acc.displayName || 'Verified') + ' · ' + escapeHtml(apiNote)) : apiNote}</div>
            </div>
          </div>
          <button type="button" class="btn ${isConn ? '' : 'btn-primary'} btn-sm" data-acc-btn="${p.id}">${isConn ? 'Manage' : 'Connect'}</button>
        </div>
      `;
    }).join('');
    const trustHtml = `
      <div style="padding:10px 12px;border-radius:10px;background:var(--accent-bg);border:1px solid rgba(37,99,235,0.22);font-size:12px;line-height:1.45;margin-bottom:4px;">
        <strong>Official OAuth 2.0 (${connTotal}/${PLATFORMS.length} connected):</strong> Tokens are encrypted at rest with AES-256-GCM. LIFTX never sees your password.
      </div>`;
    openModal({
      title: 'Connected Accounts',
      bodyHtml: `<div style="display:grid;gap:8px;">${trustHtml}${rows}</div>`,
      footerHtml: `<button type="button" class="btn btn-primary" id="sa-acc-done">Done</button>`
    });
    document.getElementById('sa-acc-done').onclick = closeModal;
    document.querySelectorAll('[data-acc-btn]').forEach(btn => {
      btn.onclick = () => {
        const id = btn.dataset.accBtn;
        if (loadState().accounts[id].connected) openManageModal(id, onDone, { fromAccounts: true });
        else openSetupModal(id, onDone);
      };
    });
  }

  function openRulesDrawer(onDone) {
    const s = loadState();
    const tz = (Intl.DateTimeFormat && Intl.DateTimeFormat().resolvedOptions().timeZone) || 'UTC';
    const globalCard = `
      <div class="card" style="padding:12px;display:grid;gap:8px;">
        <div style="font-weight:700;font-size:13px;">Global Guardrails</div>
        <label class="check-row">
          <span class="small"><strong>Global Pause</strong> (halt all scheduled publishing)</span>
          <input type="checkbox" id="sa-rule-global-pause" ${s.globalPause ? 'checked' : ''}>
        </label>
        <div style="display:grid;grid-template-columns:1fr 1fr;gap:8px;margin-top:4px;">
          <div>
            <label class="field-label" for="sa-rule-cadence-days" style="font-size:11px;">Posting Cadence</label>
            <select id="sa-rule-cadence-days" class="input" style="font-size:12px;padding:6px 8px;">
              <option value="weekdays" ${(s.cadenceDays || 'weekdays') === 'weekdays' ? 'selected' : ''}>Mon–Fri (Weekdays)</option>
              <option value="tue_thu" ${s.cadenceDays === 'tue_thu' ? 'selected' : ''}>Tue &amp; Thu (Light)</option>
              <option value="daily" ${s.cadenceDays === 'daily' ? 'selected' : ''}>Daily (7 days)</option>
              <option value="manual" ${s.cadenceDays === 'manual' ? 'selected' : ''}>Manual / Ad-hoc</option>
            </select>
          </div>
          <div>
            <label class="field-label" for="sa-rule-cadence-win" style="font-size:11px;">Preferred Window</label>
            <select id="sa-rule-cadence-win" class="input" style="font-size:12px;padding:6px 8px;">
              <option value="morning" ${(s.cadenceWindow || 'morning') === 'morning' ? 'selected' : ''}>Morning (09:00–11:30)</option>
              <option value="midday" ${s.cadenceWindow === 'midday' ? 'selected' : ''}>Midday (12:00–15:00)</option>
              <option value="evening" ${s.cadenceWindow === 'evening' ? 'selected' : ''}>Evening (18:00–21:00)</option>
            </select>
          </div>
        </div>
        <div class="small muted" style="line-height:1.45;">• <strong>Approval Gate:</strong> Human approval required by default before any post publishes.<br>• <strong>Retry Policy:</strong> Uncertain timeouts pause for human reconciliation to prevent duplicates.<br>• <strong>Timezone:</strong> ${escapeHtml(tz)}</div>
      </div>`;
    const rows = PLATFORMS.map(p => {
      const r = s.accounts[p.id].rules;
      const slot = AI_OPTIMAL_SLOTS[p.id];
      return `
        <div class="card" style="padding:12px;">
          <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:6px;">
            <strong>${p.name}</strong>
            <span class="small muted">Max ${PLATFORM_IMAGE_LIMITS[p.id]} photos · ${PLATFORM_LIMITS[p.id]} chars</span>
          </div>
          <div class="small muted" style="margin-bottom:8px;">AI Optimal: ${slot.label}</div>
          <label class="check-row">
            <span class="small">Pause ${p.name}</span>
            <input type="checkbox" data-rule-pause="${p.id}" ${r.paused ? 'checked' : ''}>
          </label>
        </div>
      `;
    }).join('');
    openModal({
      title: 'Workspace Rules',
      isDrawer: true,
      bodyHtml: `<div style="display:grid;gap:10px;">${globalCard}${rows}</div>`,
      footerHtml: `<button type="button" class="btn btn-primary" id="sa-rules-save">Save Rules</button>`
    });
    document.getElementById('sa-rules-save').onclick = () => {
      const st = loadState();
      const gp = document.getElementById('sa-rule-global-pause');
      if (gp) st.globalPause = gp.checked;
      const cd = document.getElementById('sa-rule-cadence-days');
      if (cd) st.cadenceDays = cd.value;
      const cw = document.getElementById('sa-rule-cadence-win');
      if (cw) st.cadenceWindow = cw.value;
      document.querySelectorAll('[data-rule-pause]').forEach(cb => {
        st.accounts[cb.dataset.rulePause].rules.paused = cb.checked;
      });
      saveState(st);
      addAudit('Updated workspace rules', 'Global pause: ' + (st.globalPause ? 'On' : 'Off') + ' · Per-platform rules saved');
      closeModal();
      toast('Workspace rules updated');
      if (onDone) onDone();
    };
  }

  function openAuditDrawer() {
    const s = loadState();
    const derived = (Array.isArray(s.queue) ? s.queue.slice(0, 15) : []).map(q => {
      const failedPlats = (q.destinations || []).filter(d => d.status === 'failed' || d.status === 'uncertain_timeout').map(d => (PLATFORMS.find(p => p.id === d.platformId) || {}).name || d.platformId);
      const pubPlats = (q.destinations || []).filter(d => d.status === 'published').map(d => (PLATFORMS.find(p => p.id === d.platformId) || {}).name || d.platformId);
      const action = failedPlats.length ? ('Delivery issue · ' + failedPlats.join(', ')) : (pubPlats.length ? ('Published · ' + pubPlats.join(', ')) : ('Post ' + String(q.status || 'saved')));
      return { action, detail: String(q.headline || 'Untitled').slice(0, 80), time: q.createdAt || q.scheduledFor || new Date().toISOString() };
    });
    const merged = derived.concat(Array.isArray(s.auditLog) ? s.auditLog : []).sort((a, b) => new Date(b.time) - new Date(a.time)).slice(0, 30);
    const items = merged.map(a => `
      <div class="check-row" style="flex-direction:column;align-items:flex-start;gap:2px;">
        <div style="font-weight:600;font-size:12.5px;">${escapeHtml(a.action)}</div>
        <div class="small muted">${escapeHtml(a.detail)} · ${new Date(a.time).toLocaleString()}</div>
      </div>
    `).join('') || '<div class="small muted">No audit entries yet.</div>';
    openModal({
      title: 'Audit Log',
      isDrawer: true,
      bodyHtml: `<div style="display:grid;gap:8px;">${items}</div>`
    });
  }

  function getExpiringTokenAccounts(state, thresholdDays) {
    const s = state || loadState();
    const limitDays = Number.isFinite(Number(thresholdDays)) ? Number(thresholdDays) : 5;
    const now = Date.now();
    const out = [];
    PLATFORMS.forEach(p => {
      const acc = s.accounts && s.accounts[p.id];
      if (!acc || !acc.connected || !acc.tokenExpiresAt) return;
      const expMs = new Date(acc.tokenExpiresAt).getTime();
      if (!Number.isFinite(expMs)) return;
      const msLeft = expMs - now;
      const daysLeft = msLeft / 86400000;
      if (daysLeft <= limitDays) {
        out.push({
          platformId: p.id,
          name: p.name,
          handle: acc.handle || '',
          expired: msLeft <= 0,
          daysLeft: Math.max(0, Math.ceil(daysLeft)),
          hoursLeft: Math.max(1, Math.ceil(msLeft / 3600000)),
          expiresAt: acc.tokenExpiresAt
        });
      }
    });
    return out.sort((a, b) => Number(b.expired) - Number(a.expired) || a.daysLeft - b.daysLeft);
  }

  function openNotificationsModal(onDone) {
    const s = loadState();
    const hydrationReady = cloudStateHydrated || !(s.backend && s.backend.token);
    const dismissed = new Set(Array.isArray(s.dismissedNotifKeys) ? s.dismissedNotifKeys : []);
    const tokenAlerts = getExpiringTokenAccounts(s, 5).map(t => ({
      key: 'tok:' + t.platformId + ':' + String(t.expiresAt).slice(0, 10),
      title: t.expired ? `${t.name} token expired` : `${t.name} token expires in ${t.daysLeft}d`,
      body: `Reconnect ${t.name}${t.handle ? ' (' + t.handle + ')' : ''} in Connected Accounts so scheduled posts never fail.`,
      time: new Date().toISOString(),
      isAlert: true
    }));
    const failureAlerts = (Array.isArray(s.queue) ? s.queue : []).filter(q => (q.destinations || []).some(d => d.status === 'failed' || d.status === 'uncertain_timeout')).slice(0, 6).map(q => {
      const bad = (q.destinations || []).filter(d => d.status === 'failed' || d.status === 'uncertain_timeout').map(d => (PLATFORMS.find(p => p.id === d.platformId) || {}).name || d.platformId);
      return {
        key: 'fail:' + String(q.id || q.headline),
        title: 'Action needed: ' + bad.join(', ') + ' delivery',
        body: String(q.headline || 'Post').slice(0, 90) + ' — inspect in Schedule to reconcile or retry.',
        time: q.scheduledFor || q.createdAt || new Date().toISOString(),
        isAlert: true
      };
    });
    const approvalAlerts = (Array.isArray(s.queue) ? s.queue : []).filter(q => String(q.status || '').toLowerCase() === 'pending_approval').slice(0, 4).map(q => ({
      key: 'appr:' + String(q.id || q.headline),
      title: 'Approval needed: ' + String(q.headline || 'Scheduled post').slice(0, 60),
      body: 'Review and approve or reject in Schedule → Needs Approval.',
      time: q.scheduledFor || new Date().toISOString(),
      isAlert: true
    }));
    const disconnectedAlerts = hydrationReady ? PLATFORMS.filter(p => !(s.accounts && s.accounts[p.id] && s.accounts[p.id].connected)).map(p => ({
      key: 'disc:' + p.id,
      title: p.name + ' not connected',
      body: 'Connect ' + p.name + ' in Connected Accounts to enable multi-platform publishing.',
      time: new Date().toISOString(),
      isAlert: false
    })) : [];
    const derivedAll = tokenAlerts.concat(failureAlerts, approvalAlerts, disconnectedAlerts);
    const activeDerived = hydrationReady ? derivedAll.filter(n => !dismissed.has(n.key)) : [];
    const allNotifs = activeDerived.concat(hydrationReady ? (Array.isArray(s.notifications) ? s.notifications : []).filter(n => !n.read) : []);
    const items = !hydrationReady
      ? '<div class="small muted">Syncing workspace notifications…</div>'
      : (allNotifs.map(n => `
      <div class="check-row" style="flex-direction:column;align-items:flex-start;gap:3px;${n.isAlert ? 'border-color:rgba(217,119,6,0.45);background:rgba(254,243,199,0.22);' : ''}">
        <div style="display:flex;width:100%;justify-content:space-between;gap:8px;">
          <strong class="small">${escapeHtml(n.title)}</strong>
          <span class="small muted">${new Date(n.time).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })}</span>
        </div>
        <div class="small secondary">${escapeHtml(n.body)}</div>
      </div>
    `).join('') || '<div class="small muted">All caught up — no unread notifications.</div>');
    const qh = s.notifQuietHours || { enabled: false, start: 22, end: 7 };
    const quietCard = `
      <div class="card" style="padding:10px 12px;margin-bottom:8px;display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;">
        <label style="display:inline-flex;align-items:center;gap:8px;font-size:12.5px;font-weight:600;cursor:pointer;">
          <input type="checkbox" id="sa-notif-qh-on" ${qh.enabled ? 'checked' : ''}>
          <span>Quiet Hours (${String(qh.start ?? 22).padStart(2, '0')}:00–${String(qh.end ?? 7).padStart(2, '0')}:00)</span>
        </label>
        <span class="small muted">Suppress non-urgent alerts overnight</span>
      </div>`;
    openModal({
      title: 'Notifications',
      bodyHtml: `${quietCard}<div style="display:grid;gap:8px;">${items}</div>`,
      footerHtml: `<button type="button" class="btn btn-primary" id="sa-notif-read">Mark all read</button>`
    });
    const qhToggle = document.getElementById('sa-notif-qh-on');
    if (qhToggle) qhToggle.onchange = () => {
      const st = loadState();
      st.notifQuietHours = Object.assign({ start: 22, end: 7 }, st.notifQuietHours || {}, { enabled: qhToggle.checked });
      saveState(st);
      toast(qhToggle.checked ? 'Quiet Hours enabled (22:00–07:00)' : 'Quiet Hours disabled');
    };
    document.getElementById('sa-notif-read').onclick = () => {
      const st = loadState();
      const prevKeys = new Set(Array.isArray(st.dismissedNotifKeys) ? st.dismissedNotifKeys : []);
      derivedAll.forEach(n => { if (n.key) prevKeys.add(n.key); });
      st.dismissedNotifKeys = Array.from(prevKeys);
      st.notifications = (st.notifications || []).map(n => ({ ...n, read: true }));
      saveState(st);
      toast('All notifications marked read');
      closeModal();
      if (onDone) onDone();
    };
  }
  function toggleTheme(onDone) {
    const s = loadState();
    s.theme = s.theme === 'dark' ? 'light' : 'dark';
    saveState(s);
    if (onDone) onDone();
  }

  function toggleGlobalPause(onDone) {
    const s = loadState();
    s.globalPause = !s.globalPause;
    saveState(s);
    addAudit(s.globalPause ? 'Global Pause enabled' : 'Global Pause disabled', 'Workspace publishing state updated');
    toast(s.globalPause ? 'Global Pause enabled' : 'Workspace resumed');
    if (onDone) onDone();
  }

  function logOut() {
    const s = loadState();
    s.sessionActive = false;
    s.onboardingDone = false;
    s.auth = { signedIn: false };
    delete s.backend;
    saveState(s);
    window.location.replace('index.html');
  }

  function renderTopbar(rootId) {
    const root = document.getElementById(rootId);
    if (!root) return;
    const s = loadState();
    applyTheme(s.theme);
    root.innerHTML = `
      <header class="topbar">
        <a href="index.html" class="topbar-brand brand-home-link" aria-label="LIFTX Home"><img src="liftx-logo.png" alt="LIFTX" class="brand-logo brand-logo-light topbar-logo-img" draggable="false"><img src="liftx-logo-dark.png" alt="LIFTX" class="brand-logo brand-logo-dark topbar-logo-img" draggable="false"></a>
        <div class="topbar-actions">
          <button type="button" class="btn btn-sm" id="tb-theme">${s.theme === 'dark' ? 'Light Mode' : 'Dark Mode'}</button>
        <a href="workspace.html?app=1" class="btn btn-sm btn-primary" id="tb-open-workspace">Open Workspace</a>
        </div>
      </header>
    `;
    const tbTheme = document.getElementById('tb-theme');
    if (tbTheme) tbTheme.onclick = () => toggleTheme(() => renderTopbar(rootId));
    const openWorkspace = document.getElementById('tb-open-workspace');
    if (openWorkspace) openWorkspace.onclick = () => {
      const state = loadState();
      if (state.auth && state.auth.signedIn && state.backend && state.backend.token) {
        state.sessionActive = true;
        saveState(state);
      }
    };
  }

  applyTheme(loadState().theme);

  const API = {
    PLATFORMS,
    PLATFORM_LIMITS,
    PLATFORM_IMAGE_LIMITS,
    AI_OPTIMAL_SLOTS,
    PERMISSION_LABELS,
    AUTONOMY_CATEGORIES,
    getState: loadState,
    loadState,
    saveState, subscribe, escapeHtml,
    applyTheme,
    connectedCount,
    toast,
    addAudit,
    addNotification,
    computeEffectiveImageLimit,
    getNextOptimalSlotISO,
    adaptWithAI,
    adaptWithBackendAI,
    makeSampleImageDataUrl,
    openModal,
    closeModal,
    openSetupModal,
    openManageModal,
    openProfileModal,
    openDataDeletionRequestModal,
    openPermanentDeleteModal,
    openAccountsModal,
    openRulesDrawer,
    openAuditDrawer,
    openNotificationsModal,
    getExpiringTokenAccounts,
    toggleTheme,
    toggleGlobalPause,
    logOut,
    renderTopbar,
    ensureBackendSession,
    computeInitials, syncWorkspaceState, syncBackendAccounts, syncBackendProfile, updateBackendProfile, exportLedgerHistory, deactivateBackendAccount, deleteAccountPermanently, submitDataDeletionRequest, listMyDataDeletionRequests, fetchAdminDataDeletionRequests, exportAdminDataDeletionCopy, resolveAdminDataDeletionRequest, fetchLinkPreview, syncBackendPublications, syncBackendAnalytics, refreshBackendAnalytics, syncAccountFeatures, enableAccountAnalytics, enableAccountEngagement, ensureAnalyticsEnabledForConnected, fetchPostComments, replyToComment, hideComment, deleteComment, fetchAccountStories, fetchAccountAudience, syncAccountPostImports, setAccountPostImports, syncAllPostImports, enableAllSupportedPostImports, getAccountsPendingHistoryChoice, openSyncPreferenceModal, mapBackendPublication, retryFailedPublication, cancelPublication, deletePublication, apiFetch, wakeBackend, createPublication, upsertPublicationRenditions, approvePublication, getPublication, publishPublication, uploadMedia,
    fetchAdminOverview: async function () {
      await ensureBackendSession();
      const res = await apiFetch('/personal-os/admin/overview', { method: 'GET' });
      return res.json();
    },
    fetchAdminFeedback: async function (status) {
      await ensureBackendSession();
      const qs = status ? ('?status=' + encodeURIComponent(status)) : '';
      const res = await apiFetch('/admin/feedback' + qs, { method: 'GET' });
      return res.json();
    },
    resolveAdminFeedback: async function (id, status) {
      await ensureBackendSession();
      const res = await apiFetch('/admin/feedback/' + encodeURIComponent(id) + '/resolve', {
        method: 'POST',
        body: JSON.stringify({ status: status || 'resolved' })
      });
      return res.json();
    },
    fetchAdminNotes: async function (status) {
      await ensureBackendSession();
      const qs = status ? ('?status=' + encodeURIComponent(status)) : '';
      const res = await apiFetch('/admin/notes' + qs, { method: 'GET' });
      return res.json();
    },
    createAdminNote: async function (payload) {
      await ensureBackendSession();
      const res = await apiFetch('/admin/notes', {
        method: 'POST',
        body: JSON.stringify(payload || {})
      });
      return res.json();
    },
    updateAdminNote: async function (id, payload) {
      await ensureBackendSession();
      const res = await apiFetch('/admin/notes/' + encodeURIComponent(id), {
        method: 'PATCH',
        body: JSON.stringify(payload || {})
      });
      return res.json();
    },
    deleteAdminNote: async function (id) {
      await ensureBackendSession();
      const res = await apiFetch('/admin/notes/' + encodeURIComponent(id), { method: 'DELETE' });
      return res.json();
    },
    chatWithAlex: async function (payload) {
      await ensureBackendSession();
      const res = await apiFetch('/personal-os/bot/chat', {
        method: 'POST',
        body: JSON.stringify(payload || {})
      });
      return res.json();
    },
    draftCommentReplies: async function (payload) {
      const { workspaceId } = await ensureBackendSession();
      const body = Object.assign({}, payload || {});
      if (!body.workspace_id && workspaceId) body.workspace_id = workspaceId;
      const res = await apiFetch('/personal-os/ai/comment-replies', {
        method: 'POST',
        body: JSON.stringify(body)
      });
      return res.json();
    },
    getAutoCommentSettings: async function (explicitWorkspaceId) {
      const { workspaceId } = await ensureBackendSession();
      const ws = explicitWorkspaceId || workspaceId;
      const res = await apiFetch('/personal-os/auto-comment/settings?workspace_id=' + encodeURIComponent(ws));
      return res.json();
    },
    saveAutoCommentSettings: async function (settings, explicitWorkspaceId) {
      const { workspaceId } = await ensureBackendSession();
      const ws = explicitWorkspaceId || workspaceId;
      const res = await apiFetch('/personal-os/auto-comment/settings', {
        method: 'PUT',
        body: JSON.stringify({ workspace_id: ws, settings: settings || {} })
      });
      const data = await res.json();
      if (data && data.settings) {
        const cur = loadState();
        cur.autoCommentConfig = Object.assign({ niche: '', keywords: '', platform: 'li', tone: 'auto', dailyCap: 10, ownEnabled: false, ownAiAdapt: true, ownIgnoreNegative: true, ownExamples: ['', '', ''], otherAutopilot: false, otherTier: 'beta', otherNiches: [] }, data.settings);
        cur.autoCommentUpdatedAt = data.updated_at || '';
        cur.autoCommentSyncState = 'synced';
        saveState(cur, { skipCloudSync: true });
      }
      return data;
    },
    draftNicheComments: async function (payload) {
      await ensureBackendSession();
      const res = await apiFetch('/personal-os/ai/niche-comments', {
        method: 'POST',
        body: JSON.stringify(payload || {})
      });
      return res.json();
    },
    discoverNichePosts: async function (payload) {
      await ensureBackendSession();
      const res = await apiFetch('/personal-os/ai/niche-discover', {
        method: 'POST',
        body: JSON.stringify(payload || {})
      });
      return res.json();
    },
    submitFeedback: async function (payload) {
      await ensureBackendSession();
      const res = await apiFetch('/personal-os/feedback', {
        method: 'POST',
        body: JSON.stringify(payload || {})
      });
      return res.json();
    }
  };

  window.SocialAgent = window.SA = window.App = API;

})();
