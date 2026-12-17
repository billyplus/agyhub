(() => {
  const ext = window.__AGYHUB_EXT__;
  if (!ext) return;

  const ACCENTS = [
    '#38bdf8', // sky
    '#34d399', // emerald
    '#a78bfa', // violet
    '#fbbf24', // amber
    '#fb7185', // rose
    '#22d3ee', // cyan
    '#818cf8', // indigo
    '#2dd4bf', // teal
  ];

  function pickAccent(seed) {
    let hash = 0;
    const str = String(seed || 'agyhub');
    for (let i = 0; i < str.length; i++) {
      hash = ((hash << 5) - hash + str.charCodeAt(i)) | 0;
    }
    return ACCENTS[Math.abs(hash) % ACCENTS.length];
  }

  const BADGE_CSS = `
    :host {
      all: initial;
      font-family: ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
    }
    * { box-sizing: border-box; }
    .accent-bar {
      position: fixed;
      top: 0;
      left: 0;
      right: 0;
      height: 2px;
      background: var(--node-accent, #38bdf8);
      z-index: 2147483000;
      pointer-events: none;
      opacity: 0.9;
    }
    .accent-bar[hidden] { display: none; }
    .pill {
      position: fixed;
      z-index: 2147483001;
      display: inline-flex;
      align-items: center;
      gap: 6px;
      padding: 4px 9px 4px 8px;
      border-radius: 999px;
      font-size: 11.5px;
      font-weight: 600;
      line-height: 1.2;
      background: color-mix(in srgb, var(--nb-bg, #0f172a) 84%, transparent);
      backdrop-filter: blur(10px);
      -webkit-backdrop-filter: blur(10px);
      border: 1px solid color-mix(in srgb, var(--node-accent, #38bdf8) 42%, var(--nb-border, rgba(148,163,184,0.2)));
      color: var(--nb-fg, #f1f5f9);
      box-shadow: 0 6px 20px -8px rgba(0, 0, 0, 0.45);
      cursor: pointer;
      appearance: none;
      transition: opacity 160ms ease, transform 160ms ease;
    }
    .pill:hover {
      opacity: 1;
    }
    .pill:focus-visible {
      outline: 2px solid var(--node-accent, #38bdf8);
      outline-offset: 2px;
    }
    .pill.light {
      --nb-bg: #ffffff;
      --nb-fg: #0f172a;
      --nb-muted: #64748b;
      --nb-border: rgba(100, 116, 139, 0.25);
      box-shadow: 0 6px 18px -8px rgba(15, 23, 42, 0.2);
    }
    .pill.dark {
      --nb-bg: #0f172a;
      --nb-fg: #f1f5f9;
      --nb-muted: #94a3b8;
      --nb-border: rgba(148, 163, 184, 0.2);
    }
    .pill.liquid-glass {
      --nb-fg: #E3E2E7;
      --nb-muted: #8B91A0;
      font-family: "Instrument Sans", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", sans-serif;
      background: rgba(41, 42, 46, 0.60);
      backdrop-filter: blur(24px) saturate(180%);
      -webkit-backdrop-filter: blur(24px) saturate(180%);
      border: 1px solid color-mix(in oklab, var(--node-accent, #AAC7FF) 36%, rgba(255, 255, 255, 0.14));
      box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.18), 0 8px 24px -8px rgba(0, 0, 0, 0.5);
      transition: opacity 120ms cubic-bezier(0.2, 0, 0, 1), transform 120ms cubic-bezier(0.2, 0, 0, 1), background-color 120ms cubic-bezier(0.2, 0, 0, 1), border-color 120ms cubic-bezier(0.2, 0, 0, 1);
    }
    .pill.liquid-glass:hover {
      background: rgba(52, 53, 57, 0.68);
      border-color: rgba(255, 255, 255, 0.22);
    }
    .pill.liquid-glass .os {
      font-family: "Spline Sans Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
    }
    @supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
      .pill.liquid-glass {
        background: #292A2E;
      }
    }
    .pill.minimized {
      padding: 5px;
      opacity: 0.72;
    }
    .pill.minimized .label,
    .pill.minimized .os {
      display: none;
    }
    .dot {
      width: 7px;
      height: 7px;
      border-radius: 999px;
      background: var(--node-accent, #38bdf8);
      box-shadow: 0 0 8px color-mix(in srgb, var(--node-accent, #38bdf8) 70%, transparent);
      flex-shrink: 0;
    }
    .label {
      max-width: 160px;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .os {
      font-size: 10px;
      font-weight: 500;
      color: var(--nb-muted, #94a3b8);
      text-transform: lowercase;
    }
  `;

  ext.register({
    id: 'node-badge',
    name: '节点标识条',
    onInit(ctx) {
      const node = ctx.node || {};
      const nodeName = node.name || node.hostname || node.id || 'AgyHub Node';
      const osText = node.os || '';
      const position = (ctx.options && ctx.options.position) || 'docked-top';
      const updateTitle = (ctx.options && ctx.options.updateTitle) !== false;
      const accentBar = (ctx.options && ctx.options.accentBar) !== false;
      const accent = pickAccent(node.id || nodeName);
      let minimized = Boolean(ctx.storage.get('minimized', false));

      const titlePrefix = `[${nodeName}] `;
      let settingTitle = false;

      function ensureTitlePrefix() {
        if (!updateTitle || settingTitle) return;
        const cur = document.title || 'Antigravity';
        if (!cur.startsWith(titlePrefix)) {
          settingTitle = true;
          try {
            document.title = titlePrefix + cur;
          } finally {
            settingTitle = false;
          }
        }
      }

      const metaDetails = [
        `节点: ${nodeName}`,
        node.hostname ? `主机: ${node.hostname}` : '',
        node.os ? `系统: ${node.os}${node.arch ? '/' + node.arch : ''}` : '',
        node.accessMode ? `模式: ${node.accessMode}` : '',
        '点击可折叠/展开徽章',
      ].filter(Boolean).join('\n');

      let titleObserver = null;
      const themeObserver = new MutationObserver(() => syncColorMode && syncColorMode());
      let syncColorMode = null;

      if (position === 'docked-top' && typeof ctx.acquireDockedBar === 'function') {
        const docked = ctx.acquireDockedBar();
        docked.setAccent(accent);
        docked.setAccentVisible(accentBar);

        const wrap = document.createElement('div');
        wrap.style.cssText = 'display:inline-flex;align-items:center;min-width:0;max-width:100%;';
        wrap.innerHTML = `
          <style>
            .nb-docked-btn {
              display: inline-flex;
              align-items: center;
              gap: 6px;
              padding: 2px 7px;
              border: 1px solid color-mix(in srgb, var(--node-accent, #38bdf8) 38%, transparent);
              border-radius: 999px;
              background: color-mix(in srgb, var(--node-accent, #38bdf8) 10%, transparent);
              color: inherit;
              font-family: inherit;
              font-size: 11.5px;
              font-weight: 600;
              line-height: 1.25;
              cursor: pointer;
              min-width: 0;
              max-width: 100%;
            }
            .nb-docked-btn:hover {
              background: color-mix(in srgb, var(--node-accent, #38bdf8) 18%, transparent);
            }
            .nb-docked-dot {
              width: 7px;
              height: 7px;
              border-radius: 999px;
              background: var(--node-accent, #38bdf8);
              box-shadow: 0 0 6px color-mix(in srgb, var(--node-accent, #38bdf8) 70%, transparent);
              flex-shrink: 0;
            }
            .nb-docked-label {
              overflow: hidden;
              text-overflow: ellipsis;
              white-space: nowrap;
              max-width: 140px;
            }
            .nb-docked-os {
              font-size: 10.5px;
              font-weight: 500;
              opacity: 0.72;
              text-transform: lowercase;
              flex-shrink: 0;
            }
            .nb-docked-btn.minimized .nb-docked-label,
            .nb-docked-btn.minimized .nb-docked-os {
              display: none;
            }
            .nb-docked-btn.minimized {
              padding: 4px;
            }
            @media (max-width: 520px) {
              .nb-docked-os { display: none; }
              .nb-docked-label { max-width: 96px; }
            }
          </style>
          <button type="button" class="nb-docked-btn">
            <span class="nb-docked-dot" aria-hidden="true"></span>
            <span class="nb-docked-label"></span>
            <span class="nb-docked-os"></span>
          </button>
        `;
        const btn = wrap.querySelector('.nb-docked-btn');
        const labelEl = wrap.querySelector('.nb-docked-label');
        const osEl = wrap.querySelector('.nb-docked-os');
        btn.style.setProperty('--node-accent', accent);
        labelEl.textContent = nodeName;
        osEl.textContent = osText;
        osEl.hidden = !osText;
        btn.title = metaDetails;
        btn.setAttribute('aria-label', `当前节点 ${nodeName}${osText ? ' ' + osText : ''}，点击折叠或展开`);
        btn.classList.toggle('minimized', minimized);
        btn.addEventListener('click', () => {
          minimized = !minimized;
          ctx.storage.set('minimized', minimized);
          btn.classList.toggle('minimized', minimized);
        });
        docked.leftSlot.appendChild(wrap);

        ensureTitlePrefix();
        ctx.onReady(() => {
          ensureTitlePrefix();
          const titleEl = document.querySelector('title');
          if (updateTitle && titleEl) {
            titleObserver = new MutationObserver(ensureTitlePrefix);
            titleObserver.observe(titleEl, { childList: true, characterData: true, subtree: true });
          }
        });

        return () => {
          if (titleObserver) titleObserver.disconnect();
          wrap.remove();
          docked.release();
        };
      }

      const overlay = ctx.mountShadow({
        css: BADGE_CSS,
        templateHTML: `
          <div class="accent-bar" aria-hidden="true"></div>
          <button type="button" class="pill dark" aria-label="当前节点标识">
            <span class="dot" aria-hidden="true"></span>
            <span class="label"></span>
            <span class="os"></span>
          </button>
        `,
        delegatesFocus: true,
      });

      const bar = overlay.root.querySelector('.accent-bar');
      const pill = overlay.root.querySelector('.pill');
      const labelEl = overlay.root.querySelector('.label');
      const osEl = overlay.root.querySelector('.os');

      bar.style.setProperty('--node-accent', accent);
      bar.hidden = !accentBar;
      pill.style.setProperty('--node-accent', accent);
      labelEl.textContent = nodeName;
      osEl.textContent = osText;
      osEl.hidden = !osText;

      pill.title = metaDetails;
      pill.setAttribute('aria-label', `当前节点 ${nodeName}${osText ? ' ' + osText : ''}，点击折叠或展开`);

      if (position === 'top-right') {
        pill.style.top = '10px';
        pill.style.right = '210px';
      } else if (position === 'bottom-left') {
        pill.style.bottom = '12px';
        pill.style.left = '12px';
      } else {
        pill.style.top = '10px';
        pill.style.left = '12px';
      }

      pill.classList.toggle('minimized', minimized);
      pill.addEventListener('click', () => {
        minimized = !minimized;
        ctx.storage.set('minimized', minimized);
        pill.classList.toggle('minimized', minimized);
      });

      syncColorMode = function syncColorModeImpl() {
        const html = document.documentElement;
        const theme = html.getAttribute('data-agyhub-theme');
        const cs = html.style.colorScheme || window.getComputedStyle(html).colorScheme || '';
        const isLiquidGlass = theme === 'liquid-glass';
        const isLight = theme === 'soft-light' ||
          (!isLiquidGlass && cs.includes('light') && !cs.includes('dark') && !html.classList.contains('dark'));
        pill.classList.toggle('light', isLight);
        pill.classList.toggle('dark', !isLight);
        pill.classList.toggle('liquid-glass', isLiquidGlass);
      };

      syncColorMode();
      ensureTitlePrefix();

      ctx.onReady(() => {
        ensureTitlePrefix();
        const titleEl = document.querySelector('title');
        if (updateTitle && titleEl) {
          titleObserver = new MutationObserver(ensureTitlePrefix);
          titleObserver.observe(titleEl, { childList: true, characterData: true, subtree: true });
        }
        themeObserver.observe(document.documentElement, {
          attributes: true,
          attributeFilter: ['class', 'style', 'data-agyhub-theme'],
        });
      });

      window.addEventListener('agyhub-ext:theme-changed', syncColorMode);

      return () => {
        if (titleObserver) titleObserver.disconnect();
        themeObserver.disconnect();
        window.removeEventListener('agyhub-ext:theme-changed', syncColorMode);
        overlay.destroy();
      };
    },
  });
})();
