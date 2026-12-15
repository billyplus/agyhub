(() => {
  const ext = window.__AGYHUB_EXT__;
  if (!ext) return;

  const INDICATOR_SELECTOR = '[data-testid="context-usage-indicator"]';
  const PANEL_SELECTOR = '[data-testid="context-usage-panel"]';
  const CONVERSATION_VIEW_SELECTOR = '[data-testid="conversation-view"]';
  const ALT_CONVERSATION_SELECTORS = '[data-testid="conversation-view"], [data-testid="subagent-tab-conversation"], [data-testid="side-question-tab-conversation"]';

  function formatTokens(n) {
    if (!Number.isFinite(n) || n < 0) return '—';
    if (n < 1000) return String(Math.round(n));
    if (n < 1e6) {
      const s = (n / 1000).toFixed(1);
      return `${s.endsWith('.0') ? s.slice(0, -2) : s}K`;
    }
    const s = (n / 1e6).toFixed(2);
    return `${s.replace(/\.?0+$/, '')}M`;
  }

  function toPositiveNumber(v) {
    if (typeof v === 'number') return Number.isFinite(v) && v > 0 ? v : null;
    if (typeof v === 'string') {
      const trimmed = v.trim();
      if (!trimmed) return null;
      const n = Number(trimmed);
      return Number.isFinite(n) && n > 0 ? n : null;
    }
    return null;
  }

  function toNonNegativeNumber(v) {
    if (typeof v === 'number') return Number.isFinite(v) && v >= 0 ? v : null;
    if (typeof v === 'string') {
      const trimmed = v.trim();
      if (!trimmed) return null;
      const n = Number(trimmed);
      return Number.isFinite(n) && n >= 0 ? n : null;
    }
    return null;
  }

  function isContextSummaryShape(obj) {
    return (
      obj &&
      typeof obj === 'object' &&
      typeof obj.usedTokens === 'number' &&
      typeof obj.maxTokens === 'number' &&
      obj.maxTokens > 0 &&
      typeof obj.usedFraction === 'number'
    );
  }

  function isRawContextWindowUsageShape(obj) {
    if (!obj || typeof obj !== 'object') return false;
    const estUsed = toPositiveNumber(obj.estimatedTokensUsed ?? obj.estimated_tokens_used);
    const maxCtx = toPositiveNumber(obj.maxContextTokens ?? obj.max_context_tokens);
    if (estUsed !== null && maxCtx !== null) return true;
    return toPositiveNumber(obj.usedTokens) !== null && toPositiveNumber(obj.maxTokens) !== null;
  }

  function isChatMessagesTokenGroup(group) {
    return (
      group &&
      typeof group === 'object' &&
      (group.type === 7 || group.type === 'CHAT_MESSAGES' || group.type === 'TOKEN_TYPE_CHAT_MESSAGES')
    );
  }

  function detectCompactedFromState(state, cwu) {
    if (cwu && (cwu.estimatedAfterCompaction || cwu.estimated_after_compaction)) return true;
    const steps = state && state.trajectorySlice && state.trajectorySlice.stepsInSlice;
    if (!Array.isArray(steps) || steps.length === 0) return false;
    const lastStepIndex = typeof (cwu && cwu.lastStepIndex) === 'number' ? cwu.lastStepIndex : null;
    for (let i = steps.length - 1; i >= 0; i--) {
      const step = steps[i];
      if (!step || typeof step !== 'object') continue;
      const stepIndex = step.metadata && step.metadata.sourceTrajectoryStepInfo && step.metadata.sourceTrajectoryStepInfo.stepIndex;
      const idx = typeof stepIndex === 'number' ? stepIndex : -1;
      if (idx >= 0 && lastStepIndex !== null && idx < lastStepIndex) break;
      const isCheckpoint = step.type === 23 || step.type === 'CHECKPOINT' || step.type === 'CORTEX_STEP_TYPE_CHECKPOINT';
      const isDone = step.status === 3 || step.status === 'DONE' || step.status === 'CORTEX_STEP_STATUS_DONE';
      const isIntentOnly = Boolean(step.step && step.step.case === 'checkpoint' && step.step.value && step.step.value.intentOnly);
      if (idx >= 0 && isCheckpoint && isDone && !isIntentOnly) return true;
    }
    return false;
  }

  function normalizeContextWindowUsage(cwu, opts = {}) {
    if (!cwu || typeof cwu !== 'object') return null;
    const usedTokens =
      toPositiveNumber(cwu.estimatedTokensUsed) ??
      toPositiveNumber(cwu.estimated_tokens_used) ??
      toPositiveNumber(cwu.usedTokens);
    const maxTokens =
      toPositiveNumber(cwu.maxContextTokens) ??
      toPositiveNumber(cwu.max_context_tokens) ??
      toPositiveNumber(cwu.maxTokens);
    if (usedTokens === null || maxTokens === null) return null;

    const usedFraction = Math.max(0, Math.min(1, usedTokens / maxTokens));
    const percent = Math.round(usedFraction * 100);

    let instructionTokens = null;
    let conversationTokens = null;
    const tokenGroups = Array.isArray(cwu.tokenGroups)
      ? cwu.tokenGroups
      : Array.isArray(cwu.token_groups)
        ? cwu.token_groups
        : null;
    if (tokenGroups && tokenGroups.length > 0) {
      let chatSum = 0;
      for (const g of tokenGroups) {
        if (isChatMessagesTokenGroup(g)) {
          chatSum += toNonNegativeNumber(g.numTokens ?? g.num_tokens) ?? 0;
        }
      }
      conversationTokens = Math.min(chatSum, usedTokens);
      instructionTokens = Math.max(0, usedTokens - conversationTokens);
    } else {
      const inst = toNonNegativeNumber(cwu.instructionTokens);
      const conv = toNonNegativeNumber(cwu.conversationTokens);
      if (inst !== null && conv !== null) {
        instructionTokens = inst;
        conversationTokens = conv;
      }
    }

    const freeTokens = toNonNegativeNumber(cwu.freeTokens) ?? Math.max(0, maxTokens - usedTokens);
    const compacted = Boolean(
      opts.compacted || cwu.compactedSinceLastCall || detectCompactedFromState(opts.state, cwu)
    );

    return {
      percent,
      usedFraction,
      usedTokens,
      maxTokens,
      instructionTokens,
      conversationTokens,
      freeTokens,
      compacted,
      source: opts.source || 'state',
    };
  }

  function getReactFiber(el) {
    if (!el) return null;
    try {
      const keys = Object.keys(el);
      const fiberKey = keys.find((k) => k.startsWith('__reactFiber$') || k.startsWith('__reactInternalInstance$'));
      return fiberKey ? el[fiberKey] : null;
    } catch {
      return null;
    }
  }

  function isTrajectoriesContextValue(val) {
    return Boolean(
      val &&
      typeof val === 'object' &&
      typeof val.peek === 'function' &&
      typeof val.getAgentStates === 'function'
    );
  }

  function collectConversationCandidates(selector) {
    const els = document.querySelectorAll(selector);
    const out = [];
    for (const el of els) {
      const cascadeId = (el.getAttribute && el.getAttribute('data-cascade-id') || '').trim();
      if (!cascadeId || cascadeId === 'conversation') continue;
      out.push({ el, cascadeId });
    }
    return out;
  }

  function isElementVisible(el) {
    if (!el || typeof el.getBoundingClientRect !== 'function') return false;
    try {
      const r = el.getBoundingClientRect();
      return Boolean(r && r.width > 0 && r.height > 0);
    } catch {
      return false;
    }
  }

  function findActiveConversationTarget() {
    let candidates = collectConversationCandidates(CONVERSATION_VIEW_SELECTOR);
    if (candidates.length === 0) {
      candidates = collectConversationCandidates(ALT_CONVERSATION_SELECTORS);
    }
    if (candidates.length === 0) return null;
    if (candidates.length === 1) return candidates[0];

    const visible = candidates.filter((c) => isElementVisible(c.el));
    const pool = visible.length > 0 ? visible : candidates;

    const activeEl = document.activeElement;
    if (activeEl) {
      const activeMatch = pool.find((c) => {
        if (typeof c.el.contains === 'function' && c.el.contains(activeEl)) return true;
        const pane = typeof c.el.closest === 'function' ? c.el.closest('[data-pane-id]') : null;
        return Boolean(pane && typeof pane.contains === 'function' && pane.contains(activeEl));
      });
      if (activeMatch) return activeMatch;
    }

    const focusedPaneMatch = pool.find((c) => {
      if (typeof c.el.closest !== 'function') return true;
      return !c.el.closest('[data-pane-unfocused]');
    });
    return focusedPaneMatch || pool[0];
  }

  function extractUsageFromFiberHookValue(raw, cascadeId) {
    const candidates = Array.isArray(raw) ? [raw, raw[0]] : [raw];
    for (const item of candidates) {
      if (!item || typeof item !== 'object') continue;
      if (typeof item.getState === 'function' && typeof item.onDidChange === 'function') {
        try {
          const st = item.getState();
          if (
            st &&
            typeof st === 'object' &&
            (!cascadeId || !st.conversationId || st.conversationId === cascadeId) &&
            (st.conversationId === cascadeId || isRawContextWindowUsageShape(st.contextWindowUsage))
          ) {
            return { provider: item, state: st, source: 'fiber-provider' };
          }
        } catch {
          // Ignore incompatible getState implementations.
        }
      }
      if (item._providerState && typeof item._providerState === 'object') {
        const st = item._providerState;
        if (
          (!cascadeId || !st.conversationId || st.conversationId === cascadeId) &&
          isRawContextWindowUsageShape(st.contextWindowUsage)
        ) {
          return { provider: null, state: st, source: 'fiber-state' };
        }
      }
    }
    return null;
  }

  function findTrajectoriesContextInTree(rootEl) {
    const startFiber = getReactFiber(rootEl);
    if (!startFiber) return null;
    try {
      const queue = [startFiber];
      let visited = 0;
      while (queue.length > 0 && visited < 400) {
        const fiber = queue.shift();
        if (!fiber) continue;
        visited++;
        const val = fiber.memoizedProps && fiber.memoizedProps.value;
        if (isTrajectoriesContextValue(val)) return val;
        if (fiber.child) queue.push(fiber.child);
        if (fiber.sibling) queue.push(fiber.sibling);
      }
    } catch {
      // Ignore React Fiber traversal errors.
    }
    return null;
  }

  function resolveProviderFromTrajectoriesContext(ctxVal, cascadeId) {
    if (!ctxVal || !cascadeId) return null;
    try {
      let provider = typeof ctxVal.peek === 'function' ? ctxVal.peek(cascadeId) : null;
      if (!provider && typeof ctxVal.getAgentStates === 'function') {
        const states = ctxVal.getAgentStates();
        const entry = states && typeof states.get === 'function' ? states.get(cascadeId) : null;
        provider = entry && entry.provider ? entry.provider : null;
      }
      if (provider && typeof provider.getState === 'function') {
        return { provider, state: provider.getState(), source: 'provider' };
      }
    } catch {
      // Ignore provider read errors.
    }
    return null;
  }

  function findAgentStateProviderFromFiber(startEl, cascadeId) {
    if (!startEl || !cascadeId) return null;
    let fallbackHit = null;
    let sawTrajectoriesCtx = false;
    try {
      let fiber = getReactFiber(startEl);
      for (let depth = 0; fiber && depth < 160; depth++, fiber = fiber.return) {
        const propVal = fiber.memoizedProps && fiber.memoizedProps.value;
        if (isTrajectoriesContextValue(propVal)) {
          sawTrajectoriesCtx = true;
          const direct = resolveProviderFromTrajectoriesContext(propVal, cascadeId);
          if (direct) return direct;
        }
        let hook = fiber.memoizedState;
        for (let h = 0; hook && h < 32; h++, hook = hook.next) {
          const hit = extractUsageFromFiberHookValue(hook.memoizedState, cascadeId);
          if (hit) {
            if (hit.state && isRawContextWindowUsageShape(hit.state.contextWindowUsage)) {
              return hit;
            }
            if (!fallbackHit && hit.provider) {
              fallbackHit = hit;
            }
          }
        }
      }
    } catch {
      // Ignore React internals differences.
    }
    if (!sawTrajectoriesCtx) {
      const rootEl = document.getElementById('root') || document.body;
      const treeCtx = findTrajectoriesContextInTree(rootEl);
      const direct = resolveProviderFromTrajectoriesContext(treeCtx, cascadeId);
      if (direct) return direct;
    }
    return fallbackHit;
  }

  // Shape-based read from ancestor React Fiber of [data-testid="context-usage-indicator"].
  // Does not depend on any minified component/variable name; safely falls back to DOM aria-label.
  function readFiberSummary(el) {
    if (!el) return null;
    try {
      let fiber = getReactFiber(el);
      for (let depth = 0; fiber && depth < 30; depth++, fiber = fiber.return) {
        const props = fiber.memoizedProps;
        if (props && typeof props === 'object') {
          if (isContextSummaryShape(props.summary)) return props.summary;
          if (isContextSummaryShape(props)) return props;
        }
        let hook = fiber.memoizedState;
        for (let h = 0; hook && h < 24; h++, hook = hook.next) {
          const val = hook.memoizedState;
          const candidates = Array.isArray(val) ? [val, val[0]] : [val];
          for (const c of candidates) {
            if (!c || typeof c !== 'object') continue;
            if (isContextSummaryShape(c)) return c;
            if (isContextSummaryShape(c.current)) return c.current;
            if (isContextSummaryShape(c.value)) return c.value;
            if (isContextSummaryShape(c._resultCache && c._resultCache.value)) return c._resultCache.value;
            if (c._providerState && isRawContextWindowUsageShape(c._providerState.contextWindowUsage)) {
              return normalizeContextWindowUsage(c._providerState.contextWindowUsage, {
                state: c._providerState,
                source: 'live',
              });
            }
            if (typeof c.getState === 'function') {
              try {
                const st = c.getState();
                if (st && isRawContextWindowUsageShape(st.contextWindowUsage)) {
                  return normalizeContextWindowUsage(st.contextWindowUsage, { state: st, source: 'live' });
                }
              } catch {
                // Ignore non-provider getState.
              }
            }
          }
        }
      }
    } catch {
      // Ignore React internals differences; DOM fallback handles everything reliably.
    }
    return null;
  }

  function parseIndicatorDOM(el) {
    if (!el) return null;
    const aria = el.getAttribute('aria-label') || '';
    const pctMatch = aria.match(/(\d+(?:\.\d+)?)\s*%/);
    let percent = pctMatch ? Math.round(Number(pctMatch[1])) : null;
    const compacted = /compacted/i.test(aria);

    // Fallback to SVG circle stroke-dashoffset ratio if aria-label wording changes.
    if (percent === null) {
      const circles = el.querySelectorAll('circle');
      for (const c of circles) {
        const dashArray = parseFloat(c.getAttribute('stroke-dasharray') || '');
        const dashOffset = parseFloat(c.getAttribute('stroke-dashoffset') || '');
        if (Number.isFinite(dashArray) && dashArray > 0 && Number.isFinite(dashOffset)) {
          const frac = Math.max(0, Math.min(1, 1 - dashOffset / dashArray));
          percent = Math.round(frac * 100);
          break;
        }
      }
    }

    if (percent === null) return null;

    const fiberData = readFiberSummary(el);
    if (fiberData) {
      return {
        percent: Math.round(Math.max(0, Math.min(1, fiberData.usedFraction)) * 100),
        usedFraction: Math.max(0, Math.min(1, fiberData.usedFraction)),
        usedTokens: fiberData.usedTokens,
        maxTokens: fiberData.maxTokens,
        instructionTokens: typeof fiberData.instructionTokens === 'number' ? fiberData.instructionTokens : null,
        conversationTokens: typeof fiberData.conversationTokens === 'number' ? fiberData.conversationTokens : null,
        freeTokens: typeof fiberData.freeTokens === 'number' ? fiberData.freeTokens : Math.max(0, fiberData.maxTokens - fiberData.usedTokens),
        compacted: Boolean(fiberData.compactedSinceLastCall || compacted),
        source: 'live',
      };
    }

    // Secondary DOM fallback: check if native popover panel is currently rendered.
    let usedTokens = null;
    let maxTokens = null;
    const panel = document.querySelector(PANEL_SELECTOR);
    if (panel) {
      const text = panel.textContent || '';
      const tokMatch = text.match(/([\d.]+[KM]?)\s+of\s+([\d.]+[KM]?)\s+tokens/i);
      if (tokMatch) {
        usedTokens = parseCompactNumber(tokMatch[1]);
        maxTokens = parseCompactNumber(tokMatch[2]);
      }
    }

    return {
      percent,
      usedFraction: Math.max(0, Math.min(1, percent / 100)),
      usedTokens,
      maxTokens,
      instructionTokens: null,
      conversationTokens: null,
      freeTokens: usedTokens !== null && maxTokens !== null ? Math.max(0, maxTokens - usedTokens) : null,
      compacted,
      source: 'dom',
    };
  }

  function parseCompactNumber(raw) {
    if (!raw) return null;
    const m = String(raw).trim().match(/^([\d.]+)([KM])?$/i);
    if (!m) return null;
    const base = parseFloat(m[1]);
    if (!Number.isFinite(base)) return null;
    const unit = (m[2] || '').toUpperCase();
    if (unit === 'K') return Math.round(base * 1000);
    if (unit === 'M') return Math.round(base * 1e6);
    return Math.round(base);
  }

  const HUD_CSS = `
    :host {
      all: initial;
      font-family: ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      color-scheme: dark light;
    }
    * { box-sizing: border-box; }
    .hud {
      position: fixed;
      z-index: 2147483002;
      min-width: 176px;
      max-width: 296px;
      border-radius: 14px;
      background: color-mix(in srgb, var(--hud-bg, #111827) 88%, transparent);
      backdrop-filter: blur(12px);
      -webkit-backdrop-filter: blur(12px);
      border: 1px solid var(--hud-border, rgba(148, 163, 184, 0.24));
      box-shadow: 0 10px 30px -10px rgba(0, 0, 0, 0.45), 0 2px 6px rgba(0, 0, 0, 0.25);
      color: var(--hud-fg, #f1f5f9);
      font-size: 12px;
      line-height: 1.35;
      transition: border-color 180ms ease, box-shadow 180ms ease;
    }
    .hud.light {
      --hud-bg: #ffffff;
      --hud-border: rgba(100, 116, 139, 0.28);
      --hud-fg: #0f172a;
      --hud-muted: #64748b;
      --hud-track: rgba(15, 23, 42, 0.1);
      --hud-btn-hover: rgba(15, 23, 42, 0.06);
      box-shadow: 0 10px 28px -12px rgba(15, 23, 42, 0.22), 0 2px 6px rgba(15, 23, 42, 0.08);
    }
    .hud.dark {
      --hud-bg: #0f172a;
      --hud-border: rgba(148, 163, 184, 0.22);
      --hud-fg: #f1f5f9;
      --hud-muted: #94a3b8;
      --hud-track: rgba(255, 255, 255, 0.12);
      --hud-btn-hover: rgba(255, 255, 255, 0.08);
    }
    .hud.liquid-glass {
      --hud-bg: #292A2E;
      --hud-border: rgba(255, 255, 255, 0.12);
      --hud-fg: #E3E2E7;
      --hud-muted: #8B91A0;
      --hud-track: rgba(255, 255, 255, 0.12);
      --hud-btn-hover: rgba(170, 199, 255, 0.12);
      font-family: "Instrument Sans", -apple-system, BlinkMacSystemFont, "SF Pro Text", "Segoe UI", sans-serif;
      border-radius: 24px;
      background: rgba(41, 42, 46, 0.60);
      backdrop-filter: blur(24px) saturate(180%);
      -webkit-backdrop-filter: blur(24px) saturate(180%);
      border: 1px solid rgba(255, 255, 255, 0.12);
      box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.18), 0 12px 32px -12px rgba(0, 0, 0, 0.55);
      transition: background-color 120ms cubic-bezier(0.2, 0, 0, 1), border-color 120ms cubic-bezier(0.2, 0, 0, 1), opacity 120ms cubic-bezier(0.2, 0, 0, 1);
    }
    .hud.liquid-glass:hover {
      background: rgba(52, 53, 57, 0.68);
      border-color: rgba(255, 255, 255, 0.20);
    }
    .hud.liquid-glass[data-level="warn"] {
      border-color: rgba(255, 214, 10, 0.55);
    }
    .hud.liquid-glass[data-level="danger"] {
      border-color: rgba(255, 180, 170, 0.68);
      box-shadow: inset 0 1px 0 rgba(255, 180, 170, 0.22), 0 12px 32px -10px rgba(255, 180, 170, 0.24);
    }
    .hud.liquid-glass .drag-handle:hover,
    .hud.liquid-glass .drag-handle:focus-visible,
    .hud.liquid-glass .summary-btn:focus-visible {
      outline-color: #AAC7FF;
    }
    .hud.liquid-glass .pct,
    .hud.liquid-glass .tok-text,
    .hud.liquid-glass .kv-val {
      font-family: "Spline Sans Mono", "SF Mono", ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
    }
    .hud.liquid-glass .seg-inst,
    .hud.liquid-glass .dot-inst {
      background: #68D3FF;
    }
    .hud.liquid-glass .seg-conv,
    .hud.liquid-glass .dot-conv {
      background: #C2C1FF;
    }
    .hud.liquid-glass .action-btn {
      border-color: rgba(255, 255, 255, 0.12);
      border-radius: 10px;
      transition: background-color 120ms cubic-bezier(0.2, 0, 0, 1), border-color 120ms cubic-bezier(0.2, 0, 0, 1);
    }
    .hud.liquid-glass .action-btn:hover {
      border-color: rgba(170, 199, 255, 0.35);
    }
    .hud.liquid-glass .theme-select {
      border-color: rgba(255, 255, 255, 0.12);
      border-radius: 6px;
      background: #1E1F23;
    }
    @supports not ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px))) {
      .hud.liquid-glass {
        background: #292A2E;
      }
    }
    .hud[data-level="warn"] {
      border-color: rgba(251, 191, 36, 0.6);
    }
    .hud[data-level="danger"] {
      border-color: rgba(248, 113, 113, 0.72);
      box-shadow: 0 10px 30px -10px rgba(248, 113, 113, 0.35), 0 0 0 1px rgba(248, 113, 113, 0.2);
    }
    .bar-row {
      display: flex;
      align-items: center;
      gap: 6px;
      padding: 6px 8px;
    }
    .drag-handle {
      appearance: none;
      border: 0;
      background: transparent;
      color: var(--hud-muted, #94a3b8);
      padding: 3px 2px;
      border-radius: 6px;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      cursor: grab;
      touch-action: none;
      -webkit-user-select: none;
      user-select: none;
      flex-shrink: 0;
    }
    .drag-handle:hover, .drag-handle:focus-visible {
      background: var(--hud-btn-hover);
      color: var(--hud-fg);
      outline: 2px solid #38bdf8;
      outline-offset: 1px;
    }
    .drag-handle.dragging {
      cursor: grabbing;
    }
    .summary-btn {
      appearance: none;
      border: 0;
      background: transparent;
      color: inherit;
      padding: 2px 4px;
      margin: 0;
      border-radius: 8px;
      display: flex;
      align-items: center;
      gap: 8px;
      flex: 1;
      min-width: 0;
      cursor: pointer;
      text-align: left;
      font: inherit;
    }
    .summary-btn:hover {
      background: var(--hud-btn-hover);
    }
    .summary-btn:focus-visible {
      outline: 2px solid #38bdf8;
      outline-offset: 1px;
    }
    .ring {
      width: 22px;
      height: 22px;
      flex-shrink: 0;
      transform: rotate(-90deg);
    }
    .ring-track {
      fill: none;
      stroke: var(--hud-track);
      stroke-width: 2.5;
    }
    .ring-fill {
      fill: none;
      stroke: var(--level-color, #34d399);
      stroke-width: 2.5;
      stroke-linecap: round;
      transition: stroke-dashoffset 260ms ease, stroke 200ms ease;
    }
    .metrics {
      display: flex;
      flex-direction: column;
      min-width: 0;
      flex: 1;
    }
    .metrics-top {
      display: flex;
      align-items: baseline;
      gap: 6px;
      white-space: nowrap;
    }
    .pct {
      font-weight: 700;
      font-variant-numeric: tabular-nums;
      color: var(--level-color, #34d399);
      font-size: 13px;
    }
    .tok-text {
      font-variant-numeric: tabular-nums;
      color: var(--hud-fg);
      font-size: 11.5px;
      font-weight: 500;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .compacted-tag {
      font-size: 10px;
      padding: 1px 5px;
      border-radius: 999px;
      background: rgba(251, 191, 36, 0.18);
      color: #f59e0b;
      font-weight: 600;
    }
    .progress-mini {
      height: 4px;
      width: 100%;
      border-radius: 999px;
      background: var(--hud-track);
      overflow: hidden;
      margin-top: 3px;
    }
    .progress-mini-fill {
      height: 100%;
      border-radius: 999px;
      background: var(--level-color, #34d399);
      transition: width 260ms ease, background-color 200ms ease;
    }
    .hud.compact .progress-mini {
      display: none;
    }
    .hud.compact {
      min-width: 132px;
    }
    .details {
      border-top: 1px solid var(--hud-border);
      padding: 10px 12px;
      display: flex;
      flex-direction: column;
      gap: 8px;
    }
    .details[hidden] {
      display: none;
    }
    .stacked {
      display: flex;
      height: 6px;
      border-radius: 999px;
      overflow: hidden;
      background: var(--hud-track);
      gap: 1px;
    }
    .seg-inst, .dot-inst { background: #38bdf8; }
    .seg-conv, .dot-conv { background: #a78bfa; }
    .kv-grid {
      display: grid;
      grid-template-columns: 1fr auto;
      gap: 4px 12px;
      font-size: 11.5px;
      font-variant-numeric: tabular-nums;
    }
    .kv-label {
      color: var(--hud-muted);
      display: inline-flex;
      align-items: center;
      gap: 5px;
    }
    .dot {
      width: 7px;
      height: 7px;
      border-radius: 999px;
      display: inline-block;
    }
    .kv-val {
      font-weight: 600;
      text-align: right;
    }
    .actions {
      display: flex;
      flex-wrap: wrap;
      gap: 6px;
      padding-top: 4px;
      border-top: 1px solid var(--hud-border);
    }
    .action-btn {
      appearance: none;
      border: 1px solid var(--hud-border);
      background: transparent;
      color: var(--hud-fg);
      border-radius: 7px;
      padding: 3px 8px;
      font-size: 11px;
      cursor: pointer;
    }
    .action-btn:hover {
      background: var(--hud-btn-hover);
    }
    .theme-row {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      font-size: 11px;
      color: var(--hud-muted);
    }
    .theme-select {
      font-size: 11px;
      border-radius: 6px;
      padding: 2px 6px;
      border: 1px solid var(--hud-border);
      background: var(--hud-bg);
      color: var(--hud-fg);
      max-width: 145px;
    }
    .sr-only {
      position: absolute;
      width: 1px;
      height: 1px;
      padding: 0;
      margin: -1px;
      overflow: hidden;
      clip: rect(0, 0, 0, 0);
      white-space: nowrap;
      border: 0;
    }
  `;

  const RING_CIRC = 2 * Math.PI * 8.5;

  const HUD_TEMPLATE = `
    <div class="hud dark" data-level="ok" role="region" aria-label="Token 用量 HUD">
      <div class="bar-row">
        <button type="button" class="drag-handle" aria-label="拖拽 Token 面板，聚焦后可用方向键移动" title="拖拽移动（聚焦后支持方向键微调）">
          <svg width="12" height="14" viewBox="0 0 12 14" fill="currentColor" aria-hidden="true">
            <circle cx="3.5" cy="3" r="1.2"/><circle cx="8.5" cy="3" r="1.2"/>
            <circle cx="3.5" cy="7" r="1.2"/><circle cx="8.5" cy="7" r="1.2"/>
            <circle cx="3.5" cy="11" r="1.2"/><circle cx="8.5" cy="11" r="1.2"/>
          </svg>
        </button>
        <button type="button" class="summary-btn" aria-expanded="false" title="点击展开/收起 Token 明细">
          <svg class="ring" viewBox="0 0 22 22" aria-hidden="true">
            <circle class="ring-track" cx="11" cy="11" r="8.5"></circle>
            <circle class="ring-fill" cx="11" cy="11" r="8.5" stroke-dasharray="${RING_CIRC.toFixed(2)}" stroke-dashoffset="${RING_CIRC.toFixed(2)}"></circle>
          </svg>
          <div class="metrics">
            <div class="metrics-top">
              <span class="pct">--%</span>
              <span class="tok-text">等待会话</span>
              <span class="compacted-tag" hidden>已压缩</span>
            </div>
            <div class="progress-mini"><div class="progress-mini-fill" style="width:0%"></div></div>
          </div>
        </button>
      </div>
      <div class="details" hidden>
        <div class="stacked" hidden>
          <div class="seg-inst" style="width:0%"></div>
          <div class="seg-conv" style="width:0%"></div>
        </div>
        <div class="kv-grid">
          <span class="kv-label">上下文已用</span><span class="kv-val" data-field="used">—</span>
          <span class="kv-label">上下文上限</span><span class="kv-val" data-field="max">—</span>
          <span class="kv-label"><span class="dot dot-inst"></span>系统/指令</span><span class="kv-val" data-field="inst">—</span>
          <span class="kv-label"><span class="dot dot-conv"></span>对话消息</span><span class="kv-val" data-field="conv">—</span>
          <span class="kv-label">剩余可用</span><span class="kv-val" data-field="free">—</span>
        </div>
        <div class="theme-row" hidden>
          <label for="agyhub-quick-theme">主题</label>
          <select id="agyhub-quick-theme" class="theme-select"></select>
        </div>
        <div class="actions">
          <button type="button" class="action-btn" data-action="native">原生详情</button>
          <button type="button" class="action-btn" data-action="compact">紧凑切换</button>
          <button type="button" class="action-btn" data-action="reset-pos">重置位置</button>
        </div>
      </div>
      <div class="sr-only" aria-live="polite"></div>
    </div>
  `;

  ext.register({
    id: 'token-hud',
    name: 'Token 用量 HUD',
    onInit(ctx) {
      const defaultPos = (ctx.options && ctx.options.position) || 'top-right';
      const warnThreshold = Number((ctx.options && ctx.options.warnThreshold) || 80);
      let compact = ctx.storage.get('compact', Boolean(ctx.options && ctx.options.compact));
      let expanded = false;
      let latestUsage = null;
      let liveRegionTimer = null;

      const overlay = ctx.mountShadow({
        css: HUD_CSS,
        templateHTML: HUD_TEMPLATE,
        delegatesFocus: true,
      });

      const root = overlay.root;
      const hud = root.querySelector('.hud');
      const dragHandle = root.querySelector('.drag-handle');
      const summaryBtn = root.querySelector('.summary-btn');
      const ringFill = root.querySelector('.ring-fill');
      const pctEl = root.querySelector('.pct');
      const tokEl = root.querySelector('.tok-text');
      const compactedTag = root.querySelector('.compacted-tag');
      const miniFill = root.querySelector('.progress-mini-fill');
      const detailsEl = root.querySelector('.details');
      const stackedEl = root.querySelector('.stacked');
      const segInst = root.querySelector('.seg-inst');
      const segConv = root.querySelector('.seg-conv');
      const liveEl = root.querySelector('.sr-only');
      const themeRow = root.querySelector('.theme-row');
      const themeSelect = root.querySelector('.theme-select');
      const fields = {
        used: root.querySelector('[data-field="used"]'),
        max: root.querySelector('[data-field="max"]'),
        inst: root.querySelector('[data-field="inst"]'),
        conv: root.querySelector('[data-field="conv"]'),
        free: root.querySelector('[data-field="free"]'),
      };

      function announce(msg) {
        if (!liveEl) return;
        liveEl.textContent = msg;
        clearTimeout(liveRegionTimer);
        liveRegionTimer = setTimeout(() => { liveEl.textContent = ''; }, 1200);
      }

      function syncColorMode() {
        const html = document.documentElement;
        const theme = html.getAttribute('data-agyhub-theme');
        const cs = html.style.colorScheme || window.getComputedStyle(html).colorScheme || '';
        const isLiquidGlass = theme === 'liquid-glass';
        const isLight = theme === 'soft-light' ||
          (!isLiquidGlass && cs.includes('light') && !cs.includes('dark') && !html.classList.contains('dark'));
        hud.classList.toggle('light', isLight);
        hud.classList.toggle('dark', !isLight);
        hud.classList.toggle('liquid-glass', isLiquidGlass);
      }

      function applyDefaultPosition() {
        hud.style.left = '';
        hud.style.top = '';
        hud.style.right = '';
        hud.style.bottom = '';
        hud.style.transform = '';
        if (defaultPos === 'top-center') {
          hud.style.top = '10px';
          hud.style.left = '50%';
          hud.style.transform = 'translateX(-50%)';
        } else if (defaultPos === 'bottom-right') {
          hud.style.bottom = '14px';
          hud.style.right = '14px';
        } else {
          hud.style.top = '10px';
          hud.style.right = '14px';
        }
      }

      function moveTo(left, top, persist) {
        const w = hud.offsetWidth || 180;
        const h = hud.offsetHeight || 44;
        const maxLeft = Math.max(8, window.innerWidth - w - 8);
        const maxTop = Math.max(8, window.innerHeight - h - 8);
        const clampedLeft = Math.max(8, Math.min(left, maxLeft));
        const clampedTop = Math.max(8, Math.min(top, maxTop));
        hud.style.right = '';
        hud.style.bottom = '';
        hud.style.transform = '';
        hud.style.left = `${clampedLeft}px`;
        hud.style.top = `${clampedTop}px`;
        if (persist) {
          ctx.storage.set('pos', { left: clampedLeft, top: clampedTop });
        }
      }

      function restorePosition() {
        const saved = ctx.storage.get('pos', null);
        if (saved && typeof saved.left === 'number' && typeof saved.top === 'number') {
          moveTo(saved.left, saved.top, false);
        } else {
          applyDefaultPosition();
        }
      }

      function clampCurrentPosition() {
        if (!hud.style.left || hud.style.transform) return;
        const rect = hud.getBoundingClientRect();
        moveTo(rect.left, rect.top, false);
      }

      // Dedicated drag handle with pointer capture + keyboard arrow movement.
      let offsetX = 0;
      let offsetY = 0;

      dragHandle.addEventListener('pointerdown', (e) => {
        if (e.button !== 0) return;
        const rect = hud.getBoundingClientRect();
        offsetX = e.clientX - rect.left;
        offsetY = e.clientY - rect.top;
        dragHandle.setPointerCapture(e.pointerId);
        dragHandle.classList.add('dragging');
      });

      dragHandle.addEventListener('pointermove', (e) => {
        if (!dragHandle.hasPointerCapture(e.pointerId)) return;
        moveTo(e.clientX - offsetX, e.clientY - offsetY, false);
      });

      dragHandle.addEventListener('lostpointercapture', () => {
        dragHandle.classList.remove('dragging');
        const rect = hud.getBoundingClientRect();
        moveTo(rect.left, rect.top, true);
        announce('Token 面板位置已更新');
      });

      dragHandle.addEventListener('keydown', (e) => {
        const step = e.shiftKey ? 40 : 16;
        const rect = hud.getBoundingClientRect();
        if (e.key === 'ArrowLeft') {
          e.preventDefault();
          moveTo(rect.left - step, rect.top, true);
          announce('向左移动');
        } else if (e.key === 'ArrowRight') {
          e.preventDefault();
          moveTo(rect.left + step, rect.top, true);
          announce('向右移动');
        } else if (e.key === 'ArrowUp') {
          e.preventDefault();
          moveTo(rect.left, rect.top - step, true);
          announce('向上移动');
        } else if (e.key === 'ArrowDown') {
          e.preventDefault();
          moveTo(rect.left, rect.top + step, true);
          announce('向下移动');
        }
      });

      const nativeActionBtn = root.querySelector('[data-action="native"]');
      let activeCascadeId = null;
      let subscribedProvider = null;
      let subscribedCascadeId = null;
      let providerSub = null;

      summaryBtn.addEventListener('click', () => {
        expanded = !expanded;
        detailsEl.hidden = !expanded;
        summaryBtn.setAttribute('aria-expanded', String(expanded));
        if (expanded) {
          populateQuickTheme();
          if (nativeActionBtn) {
            nativeActionBtn.hidden = !document.querySelector(INDICATOR_SELECTOR);
          }
        }
        requestAnimationFrame(clampCurrentPosition);
      });

      if (nativeActionBtn) {
        nativeActionBtn.hidden = !document.querySelector(INDICATOR_SELECTOR);
        nativeActionBtn.addEventListener('click', () => {
          const nativeBtn = document.querySelector(INDICATOR_SELECTOR);
          if (nativeBtn && typeof nativeBtn.click === 'function') {
            nativeBtn.click();
          }
        });
      }

      root.querySelector('[data-action="compact"]').addEventListener('click', () => {
        compact = !compact;
        ctx.storage.set('compact', compact);
        hud.classList.toggle('compact', compact);
        requestAnimationFrame(clampCurrentPosition);
      });

      root.querySelector('[data-action="reset-pos"]').addEventListener('click', () => {
        ctx.storage.remove('pos');
        applyDefaultPosition();
        announce('Token 面板已重置到默认位置');
      });

      function populateQuickTheme() {
        const tm = window.__AGYHUB_THEME__;
        if (!tm || !Array.isArray(tm.presets)) {
          themeRow.hidden = true;
          return;
        }
        themeRow.hidden = false;
        if (themeSelect.options.length === 0) {
          for (const preset of tm.presets) {
            const opt = document.createElement('option');
            opt.value = preset.id;
            opt.textContent = preset.label;
            themeSelect.appendChild(opt);
          }
          themeSelect.addEventListener('change', () => {
            tm.setPreset(themeSelect.value);
          });
        }
        themeSelect.value = tm.getPreset();
      }

      function renderUsage(u) {
        const isLG = hud.classList.contains('liquid-glass');
        if (!u) {
          hud.setAttribute('data-level', 'idle');
          hud.style.setProperty('--level-color', isLG ? '#8B91A0' : '#94a3b8');
          pctEl.textContent = 'Ctx';
          tokEl.textContent = '等待会话';
          compactedTag.hidden = true;
          ringFill.setAttribute('stroke-dashoffset', RING_CIRC.toFixed(2));
          miniFill.style.width = '0%';
          stackedEl.hidden = true;
          Object.values(fields).forEach((el) => { if (el) el.textContent = '—'; });
          return;
        }

        const pct = Math.max(0, Math.min(100, Math.round(u.percent)));
        const level = pct >= warnThreshold ? 'danger' : pct >= Math.max(50, warnThreshold - 15) ? 'warn' : 'ok';
        const color = isLG
          ? (level === 'danger' ? '#FFB4AA' : level === 'warn' ? '#FFD60A' : '#30D158')
          : (level === 'danger' ? '#f87171' : level === 'warn' ? '#fbbf24' : '#34d399');
        hud.setAttribute('data-level', level);
        hud.style.setProperty('--level-color', color);

        pctEl.textContent = `${pct}%`;
        if (u.usedTokens !== null && u.maxTokens !== null) {
          tokEl.textContent = `${formatTokens(u.usedTokens)} / ${formatTokens(u.maxTokens)}`;
        } else {
          tokEl.textContent = '上下文占用';
        }
        compactedTag.hidden = !u.compacted;

        const offset = RING_CIRC * (1 - pct / 100);
        ringFill.setAttribute('stroke-dashoffset', offset.toFixed(2));
        miniFill.style.width = `${pct}%`;

        fields.used.textContent = u.usedTokens !== null ? `${formatTokens(u.usedTokens)} (${u.usedTokens.toLocaleString()})` : `${pct}%`;
        fields.max.textContent = u.maxTokens !== null ? `${formatTokens(u.maxTokens)} (${u.maxTokens.toLocaleString()})` : '—';
        fields.inst.textContent = u.instructionTokens !== null ? formatTokens(u.instructionTokens) : '—';
        fields.conv.textContent = u.conversationTokens !== null ? formatTokens(u.conversationTokens) : '—';
        fields.free.textContent = u.freeTokens !== null ? formatTokens(u.freeTokens) : '—';

        if (u.maxTokens > 0 && u.instructionTokens !== null && u.conversationTokens !== null) {
          stackedEl.hidden = false;
          segInst.style.width = `${Math.min(100, (u.instructionTokens / u.maxTokens) * 100).toFixed(1)}%`;
          segConv.style.width = `${Math.min(100, (u.conversationTokens / u.maxTokens) * 100).toFixed(1)}%`;
        } else {
          stackedEl.hidden = true;
        }
      }

      function detachProviderSubscription() {
        if (providerSub) {
          try {
            if (typeof providerSub.dispose === 'function') {
              providerSub.dispose();
            } else if (typeof providerSub === 'function') {
              providerSub();
            }
          } catch {
            // Ignore cleanup errors.
          }
        }
        providerSub = null;
        subscribedProvider = null;
        subscribedCascadeId = null;
      }

      function syncProviderSubscription(provider, cascadeId) {
        if (!provider || typeof provider.onDidChange !== 'function') return;
        if (provider === subscribedProvider && cascadeId === subscribedCascadeId) return;
        detachProviderSubscription();
        subscribedProvider = provider;
        subscribedCascadeId = cascadeId;
        try {
          providerSub = provider.onDidChange((state) => {
            if (subscribedProvider !== provider) return;
            const cwu = state && state.contextWindowUsage;
            const usage = cwu ? normalizeContextWindowUsage(cwu, { state, source: 'provider' }) : null;
            if (usage) {
              latestUsage = usage;
              renderUsage(usage);
            } else if (!document.querySelector(INDICATOR_SELECTOR) && latestUsage && latestUsage.source !== 'fetch') {
              latestUsage = null;
              renderUsage(null);
            }
          });
        } catch {
          detachProviderSubscription();
        }
      }

      function scanUsage() {
        const indicatorEl = document.querySelector(INDICATOR_SELECTOR);
        if (nativeActionBtn) {
          nativeActionBtn.hidden = !indicatorEl;
        }

        const target = findActiveConversationTarget();
        const nextCascadeId = target ? target.cascadeId : null;
        const switched = nextCascadeId !== activeCascadeId;
        activeCascadeId = nextCascadeId;

        if (target) {
          const hit = findAgentStateProviderFromFiber(target.el, target.cascadeId);
          if (hit && hit.provider) {
            syncProviderSubscription(hit.provider, target.cascadeId);
          } else if (switched) {
            detachProviderSubscription();
          }

          const cwu = hit && hit.state && hit.state.contextWindowUsage;
          const usage = cwu ? normalizeContextWindowUsage(cwu, { state: hit.state, source: hit.source }) : null;
          if (usage) {
            latestUsage = usage;
            renderUsage(usage);
            return;
          }
        } else {
          detachProviderSubscription();
        }

        if (indicatorEl) {
          const parsed = parseIndicatorDOM(indicatorEl);
          if (parsed) {
            latestUsage = parsed;
            renderUsage(parsed);
            return;
          }
        }

        if (!target && !indicatorEl) {
          if (latestUsage !== null) {
            latestUsage = null;
            renderUsage(null);
          }
        } else if (switched || (latestUsage && latestUsage.source !== 'fetch')) {
          latestUsage = null;
          renderUsage(null);
        }
      }

      // Supplementary JSON transport tap for fallback gRPC-Web JSON mode.
      const unsubFetch = ctx.onFetchResponse(({ text }) => {
        if (
          !text ||
          (!text.includes('contextWindowUsage') &&
            !text.includes('context_window_usage') &&
            !text.includes('estimatedTokensUsed') &&
            !text.includes('estimated_tokens_used'))
        ) {
          return;
        }
        try {
          const parsed = JSON.parse(text);
          const cwu = findContextWindowUsage(parsed, 0);
          const usage = normalizeContextWindowUsage(cwu, { source: 'fetch' });
          if (usage) {
            latestUsage = usage;
            renderUsage(latestUsage);
          }
        } catch {
          // Ignore non-JSON frames.
        }
      });

      function findContextWindowUsage(obj, depth) {
        if (!obj || typeof obj !== 'object' || depth > 6) return null;
        if (obj.contextWindowUsage && typeof obj.contextWindowUsage === 'object') {
          return obj.contextWindowUsage;
        }
        if (obj.context_window_usage && typeof obj.context_window_usage === 'object') {
          return obj.context_window_usage;
        }
        if (isRawContextWindowUsageShape(obj)) {
          return obj;
        }
        if (Array.isArray(obj)) {
          for (const item of obj) {
            const found = findContextWindowUsage(item, depth + 1);
            if (found) return found;
          }
          return null;
        }
        for (const key of Object.keys(obj)) {
          const found = findContextWindowUsage(obj[key], depth + 1);
          if (found) return found;
        }
        return null;
      }

      hud.classList.toggle('compact', compact);
      syncColorMode();
      renderUsage(null);

      let scanScheduled = false;
      function scheduleScan() {
        if (scanScheduled) return;
        scanScheduled = true;
        requestAnimationFrame(() => {
          scanScheduled = false;
          scanUsage();
        });
      }

      const domObserver = new MutationObserver(scheduleScan);
      const onThemeChanged = () => {
        syncColorMode();
        renderUsage(latestUsage);
        if (expanded) populateQuickTheme();
      };
      const themeObserver = new MutationObserver(() => {
        syncColorMode();
        renderUsage(latestUsage);
      });
      const onResize = () => clampCurrentPosition();

      ctx.onReady(() => {
        restorePosition();
        scanUsage();
        const rootEl = document.getElementById('root') || document.body;
        if (rootEl) {
          domObserver.observe(rootEl, {
            childList: true,
            subtree: true,
            attributes: true,
            attributeFilter: ['aria-label', 'stroke-dashoffset', 'data-cascade-id', 'data-pane-unfocused'],
          });
        }
        themeObserver.observe(document.documentElement, {
          attributes: true,
          attributeFilter: ['class', 'style', 'data-agyhub-theme'],
        });
      });

      const pollTimer = window.setInterval(() => {
        if (!document.hidden) scanUsage();
      }, 1500);

      window.addEventListener('resize', onResize);
      window.addEventListener('agyhub-ext:theme-changed', onThemeChanged);

      return () => {
        domObserver.disconnect();
        themeObserver.disconnect();
        window.clearInterval(pollTimer);
        window.removeEventListener('resize', onResize);
        window.removeEventListener('agyhub-ext:theme-changed', onThemeChanged);
        detachProviderSubscription();
        unsubFetch();
        overlay.destroy();
      };
    },
  });
})();
