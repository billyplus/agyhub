(() => {
  const ext = window.__AGYHUB_EXT__;
  if (!ext) return;

  const PRESETS = [
    { id: 'default', label: '原生默认', mode: 'auto' },
    { id: 'midnight', label: '深空蓝黑', mode: 'dark' },
    { id: 'catppuccin-mocha', label: 'Catppuccin Mocha', mode: 'dark' },
    { id: 'nord', label: 'Nord 极光', mode: 'dark' },
    { id: 'tokyo-night', label: 'Tokyo Night', mode: 'dark' },
    { id: 'soft-light', label: '柔光浅色', mode: 'light' },
  ];

  const PRESET_MAP = new Map(PRESETS.map((p) => [p.id, p]));

  ext.register({
    id: 'theme',
    name: '主题定制',
    onInit(ctx) {
      const serverPreset = (ctx.options && ctx.options.preset) || 'default';
      const fontScale = Number((ctx.options && ctx.options.fontScale) || 100);
      const savedLocal = ctx.storage.get('localPreset', null);
      let activePreset = savedLocal && PRESET_MAP.has(savedLocal) ? savedLocal : serverPreset;
      if (!PRESET_MAP.has(activePreset)) activePreset = 'default';

      let applying = false;

      function apply(presetId, persistLocal) {
        const meta = PRESET_MAP.get(presetId) || PRESET_MAP.get('default');
        activePreset = meta.id;

        if (persistLocal) {
          if (meta.id === serverPreset) {
            ctx.storage.remove('localPreset');
          } else {
            ctx.storage.set('localPreset', meta.id);
          }
        }

        const root = document.documentElement;
        applying = true;
        try {
          if (meta.id === 'default') {
            root.removeAttribute('data-agyhub-theme');
          } else {
            root.setAttribute('data-agyhub-theme', meta.id);
            if (meta.mode === 'dark') {
              root.style.colorScheme = 'dark';
              root.classList.add('dark');
              root.classList.remove('light');
            } else if (meta.mode === 'light') {
              root.style.colorScheme = 'light';
              root.classList.remove('dark');
              root.classList.add('light');
            }
          }

          if (Number.isFinite(fontScale) && fontScale !== 100) {
            root.style.setProperty('--agyhub-font-scale', `${fontScale}%`);
            root.setAttribute('data-agyhub-font-scale', String(fontScale));
          } else {
            root.style.removeProperty('--agyhub-font-scale');
            root.removeAttribute('data-agyhub-font-scale');
          }
        } finally {
          applying = false;
        }

        window.dispatchEvent(new CustomEvent('agyhub-ext:theme-changed', {
          detail: { preset: activePreset, mode: meta.mode },
        }));
      }

      apply(activePreset, false);

      // Re-assert dark/light class & colorScheme if main.js updates html class/style after boot.
      const observer = new MutationObserver(() => {
        if (applying || activePreset === 'default') return;
        const meta = PRESET_MAP.get(activePreset);
        if (!meta) return;
        const root = document.documentElement;
        const needsDark = meta.mode === 'dark' && (!root.classList.contains('dark') || root.style.colorScheme !== 'dark');
        const needsLight = meta.mode === 'light' && (root.classList.contains('dark') || root.style.colorScheme !== 'light');
        const missingAttr = root.getAttribute('data-agyhub-theme') !== activePreset;
        if (needsDark || needsLight || missingAttr) {
          apply(activePreset, false);
        }
      });

      observer.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ['class', 'style', 'data-agyhub-theme'],
      });

      window.__AGYHUB_THEME__ = {
        presets: PRESETS,
        getPreset: () => activePreset,
        getServerPreset: () => serverPreset,
        setPreset: (id) => apply(id, true),
        resetToServer: () => {
          ctx.storage.remove('localPreset');
          apply(serverPreset, false);
        },
      };

      return () => {
        observer.disconnect();
        delete window.__AGYHUB_THEME__;
      };
    },
  });
})();
