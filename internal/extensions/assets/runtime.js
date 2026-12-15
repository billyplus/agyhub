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
    onFetchResponse,
    storage,
    refreshConfig,
  });
})();
