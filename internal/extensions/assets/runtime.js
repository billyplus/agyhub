(() => {
  if (window.__AGYHUB_EXT__) return;

  const STORAGE_PREFIX = 'agyhub_ext:';
  const DARK_THEMES = new Set(['liquid-glass', 'midnight', 'catppuccin-mocha', 'nord', 'tokyo-night']);
  const LIGHT_THEMES = new Set(['soft-light']);

  function readBootstrap() {
    try {
      const el = document.getElementById('agyhub-ext-bootstrap');
      if (el && el.textContent) {
        return JSON.parse(el.textContent);
      }
    } catch (err) {
      console.warn('[AgyHubExt] failed to parse bootstrap payload:', err);
    }
    return { config: { enabled: false, version: '', plugins: {} }, node: {} };
  }

  const bootstrap = readBootstrap();
  let currentConfig = bootstrap.config || { enabled: false, version: '', plugins: {} };
  let currentNode = bootstrap.node || {};

  const storage = {
    get(pluginId, key, fallback) {
      try {
        const raw = window.localStorage.getItem(`${STORAGE_PREFIX}${pluginId}:${key}`);
        return raw === null ? fallback : JSON.parse(raw);
      } catch {
        return fallback;
      }
    },
    set(pluginId, key, value) {
      try {
        if (value === undefined) {
          window.localStorage.removeItem(`${STORAGE_PREFIX}${pluginId}:${key}`);
        } else {
          window.localStorage.setItem(`${STORAGE_PREFIX}${pluginId}:${key}`, JSON.stringify(value));
        }
      } catch {
        // Ignore quota / private browsing errors.
      }
    },
    remove(pluginId, key) {
      try {
        window.localStorage.removeItem(`${STORAGE_PREFIX}${pluginId}:${key}`);
      } catch {
        // Ignore errors.
      }
    },
  };

  function getPluginConfig(id) {
    if (!currentConfig || !currentConfig.plugins) return null;
    return currentConfig.plugins[id] || null;
  }

  function isPluginEnabled(id) {
    if (!currentConfig || !currentConfig.enabled) return false;
    const p = getPluginConfig(id);
    if (!p || !p.enabled) return false;
    if (p.scope === 'nodes' && Array.isArray(p.nodeIds) && p.nodeIds.length > 0 && currentNode.id) {
      return p.nodeIds.includes(currentNode.id);
    }
    return true;
  }

  // Apply initial theme preset synchronously in <head> before /main.js boots (zero FOUC).
  function applyInitialThemeHint() {
    if (!isPluginEnabled('theme')) return;
    const p = getPluginConfig('theme');
    const opts = (p && p.options) || {};
    const localOverride = storage.get('theme', 'localPreset', null);
    const preset = typeof localOverride === 'string' && localOverride ? localOverride : (opts.preset || 'default');
    const fontScale = Number(opts.fontScale || 100);

    const root = document.documentElement;
    if (preset && preset !== 'default') {
      root.setAttribute('data-agyhub-theme', preset);
      if (DARK_THEMES.has(preset)) {
        root.style.colorScheme = 'dark';
        root.classList.add('dark');
        root.classList.remove('light');
      } else if (LIGHT_THEMES.has(preset)) {
        root.style.colorScheme = 'light';
        root.classList.remove('dark');
        root.classList.add('light');
      }
    }
    if (Number.isFinite(fontScale) && fontScale !== 100) {
      root.style.setProperty('--agyhub-font-scale', `${fontScale}%`);
      root.setAttribute('data-agyhub-font-scale', String(fontScale));
    }
  }

  applyInitialThemeHint();

  // Optional non-invasive fetch response tap (JSON only; binary/streaming untouched).
  const fetchListeners = new Set();
  let fetchPatched = false;

  function ensureFetchTap() {
    if (fetchPatched || typeof window.fetch !== 'function') return;
    fetchPatched = true;
    const nativeFetch = window.fetch.bind(window);
    window.fetch = async function agyhubFetchTap(input, init) {
      const response = await nativeFetch(input, init);
      if (fetchListeners.size === 0) return response;
      try {
        const ct = (response.headers && response.headers.get('content-type')) || '';
        const url = typeof input === 'string' ? input : (input && input.url) || '';
        if (
          response.ok &&
          !url.includes('/_agyhub/ext/') &&
          (ct.includes('application/json') || ct.includes('application/connect+json') || ct.includes('application/grpc-web+json'))
        ) {
          const clone = response.clone();
          clone.text().then((text) => {
            for (const fn of fetchListeners) {
              try {
                fn({ url, contentType: ct, text, status: response.status });
              } catch (err) {
                console.warn('[AgyHubExt] fetch listener error:', err);
              }
            }
          }).catch(() => {});
        }
      } catch {
        // Never disrupt native fetch.
      }
      return response;
    };
  }

  function onFetchResponse(handler) {
    if (typeof handler !== 'function') return () => {};
    ensureFetchTap();
    fetchListeners.add(handler);
    return () => fetchListeners.delete(handler);
  }

  // Shadow DOM overlay helper using <template> cloning + adoptedStyleSheets.
  const sheetCache = new Map();

  function mountShadow(id, opts = {}) {
    const hostId = `agyhub-ext-host-${id}`;
    const existing = document.getElementById(hostId);
    if (existing) existing.remove();

    const host = document.createElement('div');
    host.id = hostId;
    host.setAttribute('data-agyhub-ext-overlay', id);
    if (opts.hostStyle) {
      host.setAttribute('style', opts.hostStyle);
    }

    const shadow = host.attachShadow({
      mode: 'open',
      delegatesFocus: opts.delegatesFocus !== false,
    });

    if (opts.css) {
      let applied = false;
      try {
        if ('adoptedStyleSheets' in shadow && typeof CSSStyleSheet === 'function') {
          let sheet = sheetCache.get(opts.css);
          if (!sheet) {
            sheet = new CSSStyleSheet();
            sheet.replaceSync(opts.css);
            sheetCache.set(opts.css, sheet);
          }
          shadow.adoptedStyleSheets = [sheet];
          applied = true;
        }
      } catch {
        applied = false;
      }
      if (!applied) {
        const styleEl = document.createElement('style');
        styleEl.textContent = opts.css;
        shadow.appendChild(styleEl);
      }
    }

    if (opts.templateHTML) {
      const tpl = document.createElement('template');
      tpl.innerHTML = opts.templateHTML;
      shadow.appendChild(tpl.content.cloneNode(true));
    }

    const mountTarget = () => {
      const target = document.body || document.documentElement;
      if (target && !host.isConnected) {
        target.appendChild(host);
      }
    };

    if (document.body) {
      mountTarget();
    } else {
      document.addEventListener('DOMContentLoaded', mountTarget, { once: true });
    }

    return {
      host,
      root: shadow,
      destroy() {
        host.remove();
      },
    };
  }

  // Shared Docked Top Bar for docked-top plugins (node-badge + token-hud).
  const DOCKED_BAR_CSS = `
    :host {
      all: initial;
      font-family: ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
    }
    * { box-sizing: border-box; }
    .bar {
      position: fixed;
      top: 0;
      left: 0;
      right: 0;
      height: 30px;
      z-index: 2147483001;
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      padding: 0 8px 0 10px;
      background: var(--db-bg, #0f172a);
      color: var(--db-fg, #f1f5f9);
      border-bottom: 1px solid var(--db-border, rgba(148, 163, 184, 0.2));
      font-size: 12px;
      line-height: 1;
      user-select: none;
    }
    .bar.light {
      --db-bg: #ffffff;
      --db-fg: #0f172a;
      --db-muted: #64748b;
      --db-border: rgba(100, 116, 139, 0.22);
      --db-hover: rgba(15, 23, 42, 0.06);
    }
    .bar.dark {
      --db-bg: #0f172a;
      --db-fg: #f1f5f9;
      --db-muted: #94a3b8;
      --db-border: rgba(148, 163, 184, 0.2);
      --db-hover: rgba(255, 255, 255, 0.08);
    }
    .bar.liquid-glass {
      --db-bg: rgba(24, 25, 29, 0.92);
      --db-fg: #E3E2E7;
      --db-muted: #8B91A0;
      --db-border: rgba(255, 255, 255, 0.12);
      --db-hover: rgba(170, 199, 255, 0.12);
      font-family: "Instrument Sans", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", sans-serif;
      backdrop-filter: blur(20px) saturate(160%);
      -webkit-backdrop-filter: blur(20px) saturate(160%);
    }
    .bar[hidden] { display: none; }
    .accent-line {
      position: absolute;
      top: 0;
      left: 0;
      right: 0;
      height: 2px;
      background: var(--db-accent, #38bdf8);
      opacity: 0.9;
      pointer-events: none;
    }
    .accent-line[hidden] { display: none; }
    .slot-left {
      display: flex;
      align-items: center;
      gap: 6px;
      min-width: 0;
      flex: 1 1 auto;
      overflow: hidden;
    }
    .slot-right {
      display: flex;
      align-items: center;
      gap: 6px;
      min-width: 0;
      flex: 0 0 auto;
      margin-left: auto;
    }
    .collapse-btn {
      width: 20px;
      height: 20px;
      border: 0;
      border-radius: 5px;
      background: transparent;
      color: var(--db-muted, #94a3b8);
      display: inline-flex;
      align-items: center;
      justify-content: center;
      cursor: pointer;
      font-size: 12px;
      line-height: 1;
      padding: 0;
      flex-shrink: 0;
    }
    .collapse-btn:hover,
    .collapse-btn:focus-visible {
      background: var(--db-hover, rgba(255, 255, 255, 0.08));
      color: var(--db-fg, #f1f5f9);
      outline: none;
    }
    .collapsed-strip {
      position: fixed;
      top: 0;
      left: 0;
      right: 0;
      height: 4px;
      z-index: 2147483001;
      border: 0;
      padding: 0;
      background: var(--db-accent, #38bdf8);
      opacity: 0.85;
      cursor: pointer;
      transition: height 120ms ease, opacity 120ms ease;
    }
    .collapsed-strip:hover {
      height: 6px;
      opacity: 1;
    }
    .collapsed-strip[hidden] { display: none; }
  `;

  let dockedBarCtrl = null;

  function ensureDockedBar() {
    if (dockedBarCtrl) return dockedBarCtrl;

    const holders = new Set();
    const collapseListeners = new Set();
    let collapsed = Boolean(storage.get('dockedBar', 'collapsed', false));
    let destroyed = false;

    const styleEl = document.createElement('style');
    styleEl.id = 'agyhub-ext-docked-style';
    styleEl.textContent = `
      html {
        box-sizing: border-box !important;
        padding-top: var(--agyhub-docked-top-h, 0px) !important;
        height: 100% !important;
      }
      body {
        height: 100% !important;
        min-height: 0 !important;
        margin: 0 !important;
      }
      body > #root,
      body > #app {
        height: 100% !important;
        min-height: 0 !important;
      }
    `;

    const host = document.createElement('div');
    host.id = 'agyhub-ext-docked-bar';
    host.setAttribute('data-agyhub-ext-overlay', 'docked-bar');
    const shadow = host.attachShadow({ mode: 'open', delegatesFocus: true });

    const sheetEl = document.createElement('style');
    sheetEl.textContent = DOCKED_BAR_CSS;
    shadow.appendChild(sheetEl);

    const tpl = document.createElement('template');
    tpl.innerHTML = `
      <div class="bar dark" role="region" aria-label="AgyHub 顶部状态栏">
        <div class="accent-line" aria-hidden="true"></div>
        <div class="slot-left"></div>
        <div class="slot-right"></div>
        <button type="button" class="collapse-btn" title="收起顶部状态栏" aria-label="收起顶部状态栏">—</button>
      </div>
      <button type="button" class="collapsed-strip" title="点击展开顶部状态栏" aria-label="展开顶部状态栏" hidden></button>
    `;
    shadow.appendChild(tpl.content.cloneNode(true));

    const barEl = shadow.querySelector('.bar');
    const accentLineEl = shadow.querySelector('.accent-line');
    const leftSlot = shadow.querySelector('.slot-left');
    const rightSlot = shadow.querySelector('.slot-right');
    const collapseBtn = shadow.querySelector('.collapse-btn');
    const stripBtn = shadow.querySelector('.collapsed-strip');

    function applyHeight() {
      if (destroyed) return;
      const h = collapsed ? '4px' : '30px';
      document.documentElement.style.setProperty('--agyhub-docked-top-h', h);
      barEl.hidden = collapsed;
      stripBtn.hidden = !collapsed;
    }

    function syncTheme() {
      if (destroyed) return;
      const html = document.documentElement;
      const theme = html.getAttribute('data-agyhub-theme');
      const cs = html.style.colorScheme || window.getComputedStyle(html).colorScheme || '';
      const isLiquidGlass = theme === 'liquid-glass';
      const isLight = theme === 'soft-light' ||
        (!isLiquidGlass && cs.includes('light') && !cs.includes('dark') && !html.classList.contains('dark'));
      barEl.classList.toggle('light', isLight);
      barEl.classList.toggle('dark', !isLight);
      barEl.classList.toggle('liquid-glass', isLiquidGlass);
    }

    function setCollapsed(next) {
      collapsed = Boolean(next);
      storage.set('dockedBar', 'collapsed', collapsed);
      applyHeight();
      for (const fn of collapseListeners) {
        try { fn(collapsed); } catch {}
      }
    }

    collapseBtn.addEventListener('click', () => setCollapsed(true));
    stripBtn.addEventListener('click', () => setCollapsed(false));

    const themeObserver = new MutationObserver(syncTheme);
    const mount = () => {
      if (destroyed) return;
      if (document.head && !styleEl.isConnected) {
        document.head.appendChild(styleEl);
      } else if (document.documentElement && !styleEl.isConnected) {
        document.documentElement.appendChild(styleEl);
      }
      const target = document.body || document.documentElement;
      if (target && !host.isConnected) {
        target.appendChild(host);
      }
      applyHeight();
      syncTheme();
    };

    if (document.body) {
      mount();
    } else {
      document.addEventListener('DOMContentLoaded', mount, { once: true });
    }
    themeObserver.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['class', 'style', 'data-agyhub-theme'],
    });
    window.addEventListener('agyhub-ext:theme-changed', syncTheme);

    function teardown() {
      if (destroyed) return;
      destroyed = true;
      themeObserver.disconnect();
      window.removeEventListener('agyhub-ext:theme-changed', syncTheme);
      document.documentElement.style.removeProperty('--agyhub-docked-top-h');
      styleEl.remove();
      host.remove();
      dockedBarCtrl = null;
    }

    dockedBarCtrl = {
      leftSlot,
      rightSlot,
      barEl,
      setAccent(color) {
        if (color) {
          barEl.style.setProperty('--db-accent', color);
          stripBtn.style.setProperty('--db-accent', color);
        }
      },
      setAccentVisible(visible) {
        accentLineEl.hidden = !visible;
      },
      isCollapsed: () => collapsed,
      setCollapsed,
      onCollapseChange(fn) {
        if (typeof fn !== 'function') return () => {};
        collapseListeners.add(fn);
        return () => collapseListeners.delete(fn);
      },
      addHolder(token) {
        holders.add(token);
      },
      releaseHolder(token) {
        holders.delete(token);
        if (holders.size === 0) {
          teardown();
        }
      },
    };
    return dockedBarCtrl;
  }

  function acquireDockedBar(pluginId) {
    const ctrl = ensureDockedBar();
    const token = Symbol(pluginId || 'plugin');
    ctrl.addHolder(token);
    return {
      leftSlot: ctrl.leftSlot,
      rightSlot: ctrl.rightSlot,
      barEl: ctrl.barEl,
      setAccent: ctrl.setAccent,
      setAccentVisible: ctrl.setAccentVisible,
      isCollapsed: ctrl.isCollapsed,
      setCollapsed: ctrl.setCollapsed,
      onCollapseChange: ctrl.onCollapseChange,
      release() {
        ctrl.releaseHolder(token);
      },
    };
  }

  const registry = new Map();

  function runPlugin(plugin) {
    if (!plugin || !plugin.id) return;
    if (!isPluginEnabled(plugin.id)) return;

    const ctx = {
      id: plugin.id,
      node: currentNode,
      config: currentConfig,
      pluginConfig: getPluginConfig(plugin.id),
      options: (getPluginConfig(plugin.id) && getPluginConfig(plugin.id).options) || {},
      storage: {
        get: (k, fb) => storage.get(plugin.id, k, fb),
        set: (k, v) => storage.set(plugin.id, k, v),
        remove: (k) => storage.remove(plugin.id, k),
      },
      mountShadow: (opts) => mountShadow(plugin.id, opts),
      acquireDockedBar: () => acquireDockedBar(plugin.id),
      onFetchResponse,
      onReady(fn) {
        if (document.readyState === 'loading') {
          document.addEventListener('DOMContentLoaded', fn, { once: true });
        } else {
          fn();
        }
      },
    };

    try {
      if (typeof plugin.onInit === 'function') {
        const cleanup = plugin.onInit(ctx);
        if (typeof cleanup === 'function') {
          plugin._cleanup = cleanup;
        }
      }
    } catch (err) {
      console.error(`[AgyHubExt] plugin "${plugin.id}" init failed:`, err);
    }
  }

  function register(plugin) {
    if (!plugin || typeof plugin.id !== 'string' || !plugin.id) return;
    const prev = registry.get(plugin.id);
    if (prev && typeof prev._cleanup === 'function') {
      try { prev._cleanup(); } catch {}
    }
    registry.set(plugin.id, plugin);
    runPlugin(plugin);
  }

  async function refreshConfig() {
    try {
      const resp = await window.fetch('/_agyhub/ext/config.json', { cache: 'no-store' });
      if (!resp.ok) return null;
      const data = await resp.json();
      if (data && data.config) currentConfig = data.config;
      if (data && data.node) currentNode = data.node;
      return data;
    } catch {
      return null;
    }
  }

  window.__AGYHUB_EXT__ = Object.freeze({
    get version() { return currentConfig.version || ''; },
    get config() { return currentConfig; },
    get node() { return currentNode; },
    getPluginConfig,
    isPluginEnabled,
    register,
    mountShadow,
    acquireDockedBar,
    onFetchResponse,
    storage,
    refreshConfig,
  });
})();
