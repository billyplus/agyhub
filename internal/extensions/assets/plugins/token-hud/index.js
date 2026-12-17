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

  function parseResetTimestampMs(resetTime) {
    if (!resetTime) return null;
    if (typeof resetTime === 'number' && Number.isFinite(resetTime)) {
      return resetTime > 1e12 ? resetTime : resetTime * 1000;
    }
    if (typeof resetTime === 'string') {
      const trimmed = resetTime.trim();
      if (!trimmed) return null;
      const ms = Date.parse(trimmed);
      if (Number.isFinite(ms)) return ms;
      const num = Number(trimmed);
      if (Number.isFinite(num) && num > 0) return num > 1e12 ? num : num * 1000;
      return null;
    }
    if (typeof resetTime === 'object') {
      const sec = Number(resetTime.seconds ?? resetTime.Seconds ?? 0);
      if (Number.isFinite(sec) && sec > 0) return sec * 1000;
    }
    return null;
  }

  function formatResetCountdown(resetTime) {
    const targetMs = parseResetTimestampMs(resetTime);
    if (!targetMs) return '—';
    const diffMs = targetMs - Date.now();
    if (diffMs <= 0) return '即将重置';
    const totalMins = Math.floor(diffMs / 60000);
    const days = Math.floor(totalMins / (60 * 24));
    const hours = Math.floor((totalMins % (60 * 24)) / 60);
    const mins = totalMins % 60;
    if (days > 0) return `${days}天${hours}小时后`;
    if (hours > 0) return `${hours}小时${mins}分后`;
    return `${Math.max(1, mins)}分钟后`;
  }

  function normalizeQuotaCandidate(cfg) {
    if (!cfg || typeof cfg !== 'object') return null;
    const qi = cfg.quotaInfo || cfg.quota_info;
    if (!qi || typeof qi !== 'object') return null;
    const rawFrac = qi.remainingFraction ?? qi.remaining_fraction;
    const frac = rawFrac === undefined || rawFrac === null ? null : Number(rawFrac);
    if (frac === null || !Number.isFinite(frac)) return null;
    const clamped = Math.max(0, Math.min(1, frac));
    return {
      label: cfg.label || cfg.modelName || cfg.modelId || cfg.model || '',
      modelId: cfg.modelId || cfg.model || '',
      remainingFraction: clamped,
      percent: Math.round(clamped * 100),
      resetTime: qi.resetTime ?? qi.reset_time ?? null,
    };
  }

  function extractQuotaFromObject(rootObj, modelHint, depth = 0, out = { models: [], plan: null }) {
    if (!rootObj || typeof rootObj !== 'object' || depth > 5) return out;
    if (Array.isArray(rootObj)) {
      for (const item of rootObj) {
        if (item && typeof item === 'object') {
          const cand = normalizeQuotaCandidate(item);
          if (cand) out.models.push(cand);
          else extractQuotaFromObject(item, modelHint, depth + 1, out);
        }
      }
      return out;
    }

    const directCand = normalizeQuotaCandidate(rootObj);
    if (directCand) out.models.push(directCand);

    const ps = rootObj.planStatus || rootObj.plan_status;
    if (ps && typeof ps === 'object' && !out.plan) {
      const promptAvail = toNonNegativeNumber(ps.availablePromptCredits ?? ps.available_prompt_credits);
      const flowAvail = toNonNegativeNumber(ps.availableFlowCredits ?? ps.available_flow_credits);
      const pi = ps.planInfo || ps.plan_info;
      const promptTotal = pi ? toPositiveNumber(pi.monthlyPromptCredits ?? pi.monthly_prompt_credits) : null;
      const flowTotal = pi ? toPositiveNumber(pi.monthlyFlowCredits ?? pi.monthly_flow_credits) : null;
      if (promptAvail !== null || flowAvail !== null) {
        out.plan = {
          planName: (pi && (pi.planName || pi.plan_name || pi.teamsTier)) || '',
          promptAvail,
          promptTotal,
          flowAvail,
          flowTotal,
        };
      }
    }

    for (const key of Object.keys(rootObj)) {
      if (
        key === 'stepsInSlice' ||
        key === 'generatorMetadatasInSlice' ||
        key === 'trajectorySlice' ||
        key === 'messages'
      ) {
        continue;
      }
      const val = rootObj[key];
      if (val && typeof val === 'object') {
        extractQuotaFromObject(val, modelHint, depth + 1, out);
      }
    }
    return out;
  }

  function resolveWeeklyQuota(reduxStore, cachedFetchQuota, modelHint) {
    let extracted = { models: [], plan: null };
    if (reduxStore && typeof reduxStore.getState === 'function') {
      try {
        const st = reduxStore.getState();
        if (st && typeof st === 'object') {
          extracted = extractQuotaFromObject(st, modelHint, 0, { models: [], plan: null });
        }
      } catch {
        // Ignore Redux inspection errors.
      }
    }

    const models = extracted.models.length > 0
      ? extracted.models
      : (cachedFetchQuota && Array.isArray(cachedFetchQuota.models) ? cachedFetchQuota.models : []);
    const plan = extracted.plan || (cachedFetchQuota && cachedFetchQuota.plan) || null;

    if (models.length === 0 && !plan) return null;

    let active = null;
    if (models.length > 0) {
      if (modelHint) {
        const hintLower = String(modelHint).toLowerCase();
        active = models.find((m) =>
          [m.label, m.modelId].some((v) => v && String(v).toLowerCase() === hintLower)
        ) || models.find((m) =>
          [m.label, m.modelId].some((v) => v && String(v).toLowerCase().includes(hintLower))
        );
      }
      if (!active) active = models[0];
    }

    let percent = active ? active.percent : null;
    let resetTime = active ? active.resetTime : null;
    if (percent === null && plan && plan.promptAvail !== null && plan.promptTotal) {
      percent = Math.max(0, Math.min(100, Math.round((plan.promptAvail / plan.promptTotal) * 100)));
    }

    return {
      percent,
      resetTime,
      modelLabel: active ? active.label : '',
      plan,
      modelsCount: models.length,
    };
  }

  function toPositiveNumber(v) {
    if (typeof v === 'bigint') {
      const n = Number(v);
      return Number.isFinite(n) && n > 0 ? n : null;
    }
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
    if (typeof v === 'bigint') {
      const n = Number(v);
      return Number.isFinite(n) && n >= 0 ? n : null;
    }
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
    if (toPositiveNumber(obj.estimatedTokensUsed ?? obj.estimated_tokens_used) !== null) {
      return true;
    }
    if (toPositiveNumber(obj.usedTokens) !== null) {
      return (
        toPositiveNumber(obj.maxTokens ?? obj.maxContextTokens ?? obj.max_context_tokens) !== null ||
        Array.isArray(obj.tokenGroups ?? obj.token_groups)
      );
    }
    return false;
  }

  function isChatMessagesTokenGroup(group) {
    return (
      group &&
      typeof group === 'object' &&
      (group.type === 7 || group.type === 'CHAT_MESSAGES' || group.type === 'TOKEN_TYPE_CHAT_MESSAGES')
    );
  }

  function extractModelHint(state, selectedModel) {
    const pick = (m) => {
      if (!m) return null;
      if (typeof m === 'string') return m.trim() || null;
      if (typeof m === 'object') {
        const val = m.modelName || m.label || m.modelId || m.model;
        if (typeof val === 'string' && val.trim()) return val.trim();
        if (typeof val === 'number' && val > 0) return String(val);
      }
      return null;
    };
    const fromSelected = pick(selectedModel);
    if (fromSelected) return fromSelected;

    const gens = state && state.trajectorySlice && state.trajectorySlice.generatorMetadatasInSlice;
    if (Array.isArray(gens) && gens.length > 0) {
      for (let i = gens.length - 1; i >= 0; i--) {
        const g = gens[i];
        if (!g || typeof g !== 'object') continue;
        const pc = g.plannerConfig;
        if (pc && typeof pc === 'object') {
          const hint = pc.modelName || pc.planModel || pc.requestedModel;
          if (typeof hint === 'string' && hint.trim()) return hint.trim();
          if (typeof hint === 'number' && hint > 0) return String(hint);
        }
        const chatModel = g.metadata && g.metadata.case === 'chatModel' && g.metadata.value && g.metadata.value.model;
        if (typeof chatModel === 'string' && chatModel.trim()) return chatModel.trim();
        if (typeof chatModel === 'number' && chatModel > 0) return String(chatModel);
      }
    }
    return null;
  }

  function inferModelMaxTokens(modelHint, reduxStore) {
    if (reduxStore && typeof reduxStore.getState === 'function' && modelHint) {
      try {
        const st = reduxStore.getState();
        if (st && typeof st === 'object') {
          const hintLower = String(modelHint).toLowerCase();
          const arraysToScan = [];
          for (const key of Object.keys(st)) {
            const slice = st[key];
            if (!slice || typeof slice !== 'object') continue;
            for (const subKey of ['visibleModelConfigs', 'clientModelConfigs', 'customModels', 'models']) {
              if (Array.isArray(slice[subKey])) arraysToScan.push(slice[subKey]);
            }
            if (Array.isArray(slice)) arraysToScan.push(slice);
          }
          for (const arr of arraysToScan) {
            for (const cfg of arr) {
              if (!cfg || typeof cfg !== 'object') continue;
              const candidates = [cfg.modelName, cfg.label, cfg.modelId, cfg.model];
              const matched = candidates.some((c) => c !== undefined && c !== null && String(c).toLowerCase() === hintLower);
              if (matched) {
                const max = toPositiveNumber(cfg.maxContextTokens ?? cfg.maxTokens);
                if (max !== null) return max;
              }
            }
          }
        }
      } catch {
        // Ignore Redux store inspection differences.
      }
    }

    if (!modelHint || typeof modelHint !== 'string') return null;
    const h = modelHint.toLowerCase();
    if (/gemini/.test(h)) return 1000000;
    if (/claude/.test(h)) return 200000;
    if (/\b(gpt-5|o1|o3|o4)\b/.test(h)) return 200000;
    if (/gpt-4/.test(h)) return 128000;
    if (/deepseek|qwen/.test(h)) return 128000;
    return null;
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
    if (usedTokens === null) return null;

    const maxTokens =
      toPositiveNumber(cwu.maxContextTokens) ??
      toPositiveNumber(cwu.max_context_tokens) ??
      toPositiveNumber(cwu.maxTokens) ??
      toPositiveNumber(opts.fallbackMaxTokens);

    const usedFraction = maxTokens !== null ? Math.max(0, Math.min(1, usedTokens / maxTokens)) : null;
    const percent = usedFraction !== null ? Math.round(usedFraction * 100) : null;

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

    const freeTokens =
      maxTokens !== null
        ? toNonNegativeNumber(cwu.freeTokens) ?? Math.max(0, maxTokens - usedTokens)
        : null;
    const compacted = Boolean(
      opts.compacted || cwu.compactedSinceLastCall || detectCompactedFromState(opts.state, cwu)
    );

    return {
      mode: 'context',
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

  function normalizeCostSummary(costSummary) {
    if (!costSummary || typeof costSummary !== 'object') return null;
    const totalRoot = costSummary.total;
    const total =
      (totalRoot && (totalRoot.cumulativeTotal || totalRoot.cumulative_total || totalRoot.turn)) ||
      null;
    if (!total || typeof total !== 'object') return null;

    const inputTokens = toNonNegativeNumber(total.input && total.input.tokens) ?? 0;
    const cacheReadTokens =
      toNonNegativeNumber((total.cacheRead && total.cacheRead.tokens) ?? (total.cache_read && total.cache_read.tokens)) ?? 0;
    const rawOutput = toNonNegativeNumber(total.output && total.output.tokens) ?? 0;
    const thinkingTokens = toNonNegativeNumber(total.thinking && total.thinking.tokens) ?? 0;
    const responseTokens = toNonNegativeNumber(total.response && total.response.tokens) ?? 0;
    const outputTokens = rawOutput > 0 ? rawOutput : thinkingTokens + responseTokens;
    const generationCount = toNonNegativeNumber(total.generationCount ?? total.generation_count);
    const estimatedCostUsd = toNonNegativeNumber(total.estimatedCostUsd ?? total.estimated_cost_usd);

    const totalTokens = inputTokens + cacheReadTokens + outputTokens;
    if (totalTokens <= 0) return null;

    return {
      mode: 'cost-summary',
      percent: null,
      usedFraction: null,
      usedTokens: totalTokens,
      maxTokens: null,
      inputTokens,
      cacheReadTokens,
      outputTokens,
      thinkingTokens,
      generationCount,
      estimatedCostUsd,
      compacted: false,
      source: 'cost-summary',
    };
  }

  const CJK_RE = /[\u3400-\u9fff\uf900-\ufaff\u3040-\u30ff\uac00-\ud7af]/g;
  const SKIP_TEXT_KEYS = new Set([
    'id', 'uuid', 'cascadeId', 'trajectoryId', 'executionId', 'subscriberId',
    'uri', 'sourceUri', 'absoluteUri', 'checksum', 'contentChecksum', 'signature',
    'deltaSignature', 'typeName', '$typeName',
  ]);

  function estimateTextTokens(text) {
    if (!text || typeof text !== 'string') return 0;
    const trimmed = text.trim();
    if (!trimmed) return 0;
    const cjkMatches = trimmed.match(CJK_RE);
    const cjkCount = cjkMatches ? cjkMatches.length : 0;
    const nonCjkCount = Math.max(0, trimmed.length - cjkCount);
    return Math.max(1, Math.ceil(cjkCount / 1.5 + nonCjkCount / 4));
  }

  function collectStringsFromObject(obj, depth, budget, out) {
    if (!obj || depth > 5 || budget.chars >= budget.maxChars) return;
    if (typeof obj === 'string') {
      if (obj.length > 0) {
        const take = obj.slice(0, budget.maxChars - budget.chars);
        budget.chars += take.length;
        out.push(take);
      }
      return;
    }
    if (typeof obj !== 'object') return;
    if (ArrayBuffer.isView(obj) || obj instanceof ArrayBuffer) return;
    if (Array.isArray(obj)) {
      for (const item of obj) {
        if (budget.chars >= budget.maxChars) break;
        collectStringsFromObject(item, depth + 1, budget, out);
      }
      return;
    }
    try {
      for (const key of Object.keys(obj)) {
        if (budget.chars >= budget.maxChars) break;
        if (SKIP_TEXT_KEYS.has(key)) continue;
        collectStringsFromObject(obj[key], depth + 1, budget, out);
      }
    } catch {
      // Ignore non-enumerable or proxy traps.
    }
  }

  function estimateStepTokens(step) {
    if (!step || typeof step !== 'object') return 0;
    const parts = [];
    const budget = { chars: 0, maxChars: 40000 };
    collectStringsFromObject(step.step && step.step.value ? step.step.value : step, 0, budget, parts);
    return parts.length > 0 ? estimateTextTokens(parts.join('\n')) : 0;
  }

  function estimateUsageFromSteps(state, fallbackMaxTokens) {
    const steps = state && state.trajectorySlice && state.trajectorySlice.stepsInSlice;
    if (!Array.isArray(steps) || steps.length === 0) return null;

    let startIdx = 0;
    let compacted = false;
    for (let i = steps.length - 1; i >= 0; i--) {
      const s = steps[i];
      if (!s || typeof s !== 'object') continue;
      const isCheckpoint = s.type === 23 || s.type === 'CHECKPOINT' || s.type === 'CORTEX_STEP_TYPE_CHECKPOINT';
      const isDone = s.status === 3 || s.status === 'DONE' || s.status === 'CORTEX_STEP_STATUS_DONE';
      const isIntentOnly = Boolean(s.step && s.step.case === 'checkpoint' && s.step.value && s.step.value.intentOnly);
      if (isCheckpoint && isDone && !isIntentOnly) {
        startIdx = i;
        compacted = true;
        break;
      }
    }

    let userTokens = 0;
    let modelToolTokens = 0;
    for (let i = startIdx; i < steps.length; i++) {
      const s = steps[i];
      if (!s || typeof s !== 'object') continue;
      if (s.type === 90 || (s.step && s.step.case === 'ephemeralMessage')) continue;
      const toks = estimateStepTokens(s);
      if (toks <= 0) continue;
      const isUser = s.type === 14 || (s.step && s.step.case === 'userInput');
      if (isUser) {
        userTokens += toks;
      } else {
        modelToolTokens += toks;
      }
    }

    const usedTokens = userTokens + modelToolTokens;
    if (usedTokens <= 0) return null;

    const maxTokens = toPositiveNumber(fallbackMaxTokens);
    const usedFraction = maxTokens !== null ? Math.max(0, Math.min(1, usedTokens / maxTokens)) : null;
    const percent = usedFraction !== null ? Math.round(usedFraction * 100) : null;
    const freeTokens = maxTokens !== null ? Math.max(0, maxTokens - usedTokens) : null;

    return {
      mode: 'estimated',
      percent,
      usedFraction,
      usedTokens,
      maxTokens,
      instructionTokens: modelToolTokens,
      conversationTokens: userTokens,
      freeTokens,
      compacted,
      source: 'steps-est',
    };
  }

  function estimateUsageFromDOM(convEl, fallbackMaxTokens) {
    if (!convEl || typeof convEl.querySelectorAll !== 'function') return null;
    const selector = '[data-testid="user-message"], [data-testid="user-message-bubble"], [data-testid="agent-message-bubble"], [data-testid="turn-cards-container"]';
    const matched = Array.from(convEl.querySelectorAll(selector));
    const matchedSet = new Set(matched);
    const topNodes = matched.filter((node) => {
      let cur = node.parentNode;
      while (cur && cur !== convEl) {
        if (matchedSet.has(cur)) return false;
        cur = cur.parentNode;
      }
      return true;
    });

    let userTokens = 0;
    let modelToolTokens = 0;
    if (topNodes.length > 0) {
      for (const node of topNodes) {
        const toks = estimateTextTokens(node.textContent || '');
        if (toks <= 0) continue;
        const tid = (node.getAttribute && node.getAttribute('data-testid')) || '';
        if (tid.startsWith('user-message')) {
          userTokens += toks;
        } else {
          modelToolTokens += toks;
        }
      }
    } else {
      const rawText = (convEl.textContent || '').trim();
      if (rawText.length > 20) {
        modelToolTokens = estimateTextTokens(rawText);
      }
    }

    const usedTokens = userTokens + modelToolTokens;
    if (usedTokens <= 0) return null;

    const maxTokens = toPositiveNumber(fallbackMaxTokens);
    const usedFraction = maxTokens !== null ? Math.max(0, Math.min(1, usedTokens / maxTokens)) : null;
    const percent = usedFraction !== null ? Math.round(usedFraction * 100) : null;
    const freeTokens = maxTokens !== null ? Math.max(0, maxTokens - usedTokens) : null;

    return {
      mode: 'estimated',
      percent,
      usedFraction,
      usedTokens,
      maxTokens,
      instructionTokens: modelToolTokens,
      conversationTokens: userTokens,
      freeTokens,
      compacted: false,
      source: 'dom-est',
    };
  }

  function getReactFiber(el) {
    if (!el) return null;
    try {
      const keys = Object.keys(el);
      const fiberKey = keys.find(
        (k) =>
          k.startsWith('__reactFiber$') ||
          k.startsWith('__reactInternalInstance$') ||
          k.startsWith('__reactContainer$')
      );
      if (!fiberKey) return null;
      const node = el[fiberKey];
      if (!node || typeof node !== 'object') return null;
      // React 18 createRoot attaches a FiberRootNode whose root Fiber is `.current`.
      if (!node.return && !node.memoizedProps && node.current && typeof node.current === 'object') {
        return node.current;
      }
      return node;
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

  function isCascadeContextValue(val) {
    const provider = val && val.cascadeContext && val.cascadeContext.state && val.cascadeContext.state.agentStateProvider;
    return Boolean(provider && typeof provider.getState === 'function');
  }

  function isReduxStore(val) {
    return Boolean(
      val &&
      typeof val === 'object' &&
      typeof val.getState === 'function' &&
      typeof val.dispatch === 'function' &&
      typeof val.subscribe === 'function'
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
    const candidates = [
      raw,
      Array.isArray(raw) ? raw[0] : null,
      raw && typeof raw === 'object' ? raw.value : null,
      raw && typeof raw === 'object' ? raw.current : null,
      raw && typeof raw === 'object' && raw.cascadeContext && raw.cascadeContext.state
        ? raw.cascadeContext.state.agentStateProvider
        : null,
    ];
    for (const item of candidates) {
      if (!item || typeof item !== 'object') continue;
      if (isTrajectoriesContextValue(item)) {
        const direct = resolveProviderFromTrajectoriesContext(item, cascadeId);
        if (direct) return direct;
      }
      if (isCascadeContextValue(item)) {
        const ccState = item.cascadeContext.state;
        const p = ccState.agentStateProvider;
        try {
          const st = p.getState();
          if (st && typeof st === 'object' && (!cascadeId || !st.conversationId || st.conversationId === cascadeId)) {
            return { provider: p, state: st, selectedModel: ccState.selectedModel, source: 'cascade-ctx' };
          }
        } catch {
          // Ignore incompatible provider.
        }
      }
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
          (st.conversationId === cascadeId || isRawContextWindowUsageShape(st.contextWindowUsage))
        ) {
          return { provider: null, state: st, source: 'fiber-state' };
        }
      }
    }
    return null;
  }

  function getFiberContextCandidate(fiber) {
    if (!fiber || typeof fiber !== 'object') return [];
    const list = [];
    if (fiber.memoizedProps && fiber.memoizedProps.value !== undefined) {
      list.push(fiber.memoizedProps.value);
    }
    if (fiber.type && typeof fiber.type === 'object' && fiber.type._context && fiber.type._context._currentValue !== undefined) {
      list.push(fiber.type._context._currentValue);
    }
    return list;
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

  function findProviderInSubtree(startFiber, cascadeId, maxNodes, stopAtRoot) {
    if (!startFiber) return { hit: null, reduxStore: null };
    let reduxStore = null;
    try {
      const queue = [startFiber];
      let visited = 0;
      while (queue.length > 0 && visited < maxNodes) {
        const fiber = queue.shift();
        if (!fiber) continue;
        visited++;
        for (const val of getFiberContextCandidate(fiber)) {
          if (!reduxStore && isReduxStore(val)) reduxStore = val;
          if (isCascadeContextValue(val)) {
            const ccState = val.cascadeContext.state;
            const st = ccState.agentStateProvider.getState();
            if (st && typeof st === 'object' && (!cascadeId || !st.conversationId || st.conversationId === cascadeId)) {
              return {
                hit: {
                  provider: ccState.agentStateProvider,
                  state: st,
                  selectedModel: ccState.selectedModel,
                  source: 'cascade-ctx-tree',
                },
                reduxStore,
              };
            }
          }
          if (isTrajectoriesContextValue(val)) {
            const direct = resolveProviderFromTrajectoriesContext(val, cascadeId);
            if (direct) return { hit: direct, reduxStore };
          }
        }
        let hook = fiber.memoizedState;
        for (let h = 0; hook && h < 48; h++, hook = hook.next) {
          const hit = extractUsageFromFiberHookValue(hook.memoizedState, cascadeId);
          if (hit && hit.provider) return { hit, reduxStore };
        }
        if (fiber.child) queue.push(fiber.child);
        if (fiber !== startFiber || !stopAtRoot) {
          if (fiber.sibling) queue.push(fiber.sibling);
        }
      }
    } catch {
      // Ignore React Fiber traversal errors.
    }
    return { hit: null, reduxStore };
  }

  function findAgentStateProviderFromFiber(startEl, cascadeId) {
    if (!startEl || !cascadeId) return null;
    let fallbackHit = null;
    let reduxStore = null;
    let selectedModel = null;
    let maxDepth = 0;
    try {
      let fiber = getReactFiber(startEl);
      for (let depth = 0; fiber && depth < 1200; depth++, fiber = fiber.return) {
        maxDepth = depth;
        for (const propVal of getFiberContextCandidate(fiber)) {
          if (!reduxStore && isReduxStore(propVal)) {
            reduxStore = propVal;
          }
          if (isCascadeContextValue(propVal)) {
            const ccState = propVal.cascadeContext.state;
            const p = ccState.agentStateProvider;
            selectedModel = selectedModel || ccState.selectedModel || null;
            try {
              const st = p.getState();
              if (st && typeof st === 'object' && (!st.conversationId || st.conversationId === cascadeId)) {
                return {
                  provider: p,
                  state: st,
                  selectedModel,
                  reduxStore,
                  fiberDepth: depth,
                  source: 'cascade-ctx',
                };
              }
            } catch {
              // Ignore provider error.
            }
          }
          if (isTrajectoriesContextValue(propVal)) {
            const direct = resolveProviderFromTrajectoriesContext(propVal, cascadeId);
            if (direct) {
              return { ...direct, selectedModel, reduxStore, fiberDepth: depth };
            }
          }
        }
        let hook = fiber.memoizedState;
        for (let h = 0; hook && h < 64; h++, hook = hook.next) {
          const hit = extractUsageFromFiberHookValue(hook.memoizedState, cascadeId);
          if (hit) {
            selectedModel = selectedModel || hit.selectedModel || null;
            if (
              hit.state &&
              (isRawContextWindowUsageShape(hit.state.contextWindowUsage) ||
                hit.state.costSummary ||
                (hit.state.trajectorySlice && Array.isArray(hit.state.trajectorySlice.stepsInSlice)))
            ) {
              return { ...hit, selectedModel, reduxStore, fiberDepth: depth };
            }
            if (!fallbackHit && hit.provider) {
              fallbackHit = { ...hit, selectedModel, reduxStore, fiberDepth: depth };
            }
          }
        }
      }
    } catch {
      // Ignore React internals differences.
    }

    const startFiber = getReactFiber(startEl);
    if (startFiber && startFiber.child) {
      const sub = findProviderInSubtree(startFiber.child, cascadeId, 300, false);
      if (sub.reduxStore && !reduxStore) reduxStore = sub.reduxStore;
      if (sub.hit) {
        return { ...sub.hit, selectedModel: selectedModel || sub.hit.selectedModel || null, reduxStore, fiberDepth: maxDepth };
      }
    }

    const rootEl = document.getElementById('root') || document.body;
    const rootFiber = getReactFiber(rootEl);
    if (rootFiber) {
      const tree = findProviderInSubtree(rootFiber, cascadeId, 1500, true);
      if (tree.reduxStore && !reduxStore) reduxStore = tree.reduxStore;
      if (tree.hit) {
        return { ...tree.hit, selectedModel: selectedModel || tree.hit.selectedModel || null, reduxStore, fiberDepth: maxDepth };
      }
    }

    return fallbackHit ? { ...fallbackHit, reduxStore } : (reduxStore ? { provider: null, state: null, selectedModel, reduxStore, fiberDepth: maxDepth, source: 'none' } : null);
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
      const frac = typeof fiberData.usedFraction === 'number'
        ? Math.max(0, Math.min(1, fiberData.usedFraction))
        : Math.max(0, Math.min(1, percent / 100));
      return {
        mode: 'context',
        percent: Math.round(frac * 100),
        usedFraction: frac,
        usedTokens: fiberData.usedTokens,
        maxTokens: fiberData.maxTokens,
        instructionTokens: typeof fiberData.instructionTokens === 'number' ? fiberData.instructionTokens : null,
        conversationTokens: typeof fiberData.conversationTokens === 'number' ? fiberData.conversationTokens : null,
        freeTokens: typeof fiberData.freeTokens === 'number'
          ? fiberData.freeTokens
          : (fiberData.maxTokens !== null ? Math.max(0, fiberData.maxTokens - fiberData.usedTokens) : null),
        compacted: Boolean(fiberData.compactedSinceLastCall || fiberData.compacted || compacted),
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
      mode: 'context',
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
    .source-tag {
      font-size: 10px;
      padding: 1px 5px;
      border-radius: 999px;
      background: rgba(56, 189, 248, 0.16);
      color: #38bdf8;
      font-weight: 600;
    }
    .diag-row {
      font-size: 10.5px;
      color: var(--hud-muted);
      line-height: 1.3;
      word-break: break-word;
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
    .quota-badge {
      font-size: 10px;
      font-weight: 600;
      font-variant-numeric: tabular-nums;
      padding: 1px 5px;
      border-radius: 4px;
      background: color-mix(in srgb, var(--quota-color, #34d399) 14%, transparent);
      color: var(--quota-color, #34d399);
      white-space: nowrap;
    }
    .hud.docked-popover {
      position: fixed;
      top: 34px;
      right: 10px;
      left: auto;
      bottom: auto;
      min-width: 248px;
      max-width: min(320px, calc(100vw - 20px));
      padding: 10px;
    }
    .hud.docked-popover .bar-row {
      display: none;
    }
    .hud.docked-popover .details {
      margin-top: 0;
      padding-top: 0;
      border-top: 0;
    }
    @media (max-width: 640px) {
      .hud.docked-popover {
        top: auto;
        left: 8px;
        right: 8px;
        bottom: 8px;
        max-width: none;
        border-radius: 14px;
        padding: 12px;
      }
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
              <span class="quota-badge" hidden></span>
              <span class="source-tag" hidden></span>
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
          <span class="kv-label"><span class="kv-label-text" data-label="used">上下文已用</span></span><span class="kv-val" data-field="used">—</span>
          <span class="kv-label"><span class="kv-label-text" data-label="max">上下文上限</span></span><span class="kv-val" data-field="max">—</span>
          <span class="kv-label"><span class="dot dot-inst"></span><span class="kv-label-text" data-label="inst">系统/指令</span></span><span class="kv-val" data-field="inst">—</span>
          <span class="kv-label"><span class="dot dot-conv"></span><span class="kv-label-text" data-label="conv">对话消息</span></span><span class="kv-val" data-field="conv">—</span>
          <span class="kv-label"><span class="kv-label-text" data-label="free">剩余可用</span></span><span class="kv-val" data-field="free">—</span>
          <span class="kv-label"><span class="kv-label-text" data-label="quota">周剩余额度</span></span><span class="kv-val" data-field="quota">—</span>
          <span class="kv-label"><span class="kv-label-text" data-label="quotaReset">额度重置</span></span><span class="kv-val" data-field="quotaReset">—</span>
        </div>
        <div class="diag-row" data-field="diag">状态: 等待会话</div>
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
      const defaultPos = (ctx.options && ctx.options.position) || 'docked-top';
      const isDockedTop = defaultPos === 'docked-top' && typeof ctx.acquireDockedBar === 'function';
      const warnThreshold = Number((ctx.options && ctx.options.warnThreshold) || 80);
      let compact = ctx.storage.get('compact', Boolean(ctx.options && ctx.options.compact));
      let expanded = false;
      let latestUsage = null;
      let latestQuota = null;
      let cachedFetchQuota = null;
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
      const quotaBadgeEl = root.querySelector('.quota-badge');
      const sourceTag = root.querySelector('.source-tag');
      const compactedTag = root.querySelector('.compacted-tag');
      const miniFill = root.querySelector('.progress-mini-fill');
      const detailsEl = root.querySelector('.details');
      const stackedEl = root.querySelector('.stacked');
      const segInst = root.querySelector('.seg-inst');
      const segConv = root.querySelector('.seg-conv');
      const liveEl = root.querySelector('.sr-only');
      const themeRow = root.querySelector('.theme-row');
      const themeSelect = root.querySelector('.theme-select');
      const diagEl = root.querySelector('[data-field="diag"]');
      const compactBtn = root.querySelector('[data-action="compact"]');
      const resetPosBtn = root.querySelector('[data-action="reset-pos"]');
      const labels = {
        used: root.querySelector('[data-label="used"]'),
        max: root.querySelector('[data-label="max"]'),
        inst: root.querySelector('[data-label="inst"]'),
        conv: root.querySelector('[data-label="conv"]'),
        free: root.querySelector('[data-label="free"]'),
        quota: root.querySelector('[data-label="quota"]'),
        quotaReset: root.querySelector('[data-label="quotaReset"]'),
      };
      const fields = {
        used: root.querySelector('[data-field="used"]'),
        max: root.querySelector('[data-field="max"]'),
        inst: root.querySelector('[data-field="inst"]'),
        conv: root.querySelector('[data-field="conv"]'),
        free: root.querySelector('[data-field="free"]'),
        quota: root.querySelector('[data-field="quota"]'),
        quotaReset: root.querySelector('[data-field="quotaReset"]'),
      };

      let docked = null;
      let dockedInline = null;
      if (isDockedTop) {
        docked = ctx.acquireDockedBar();
        hud.classList.add('docked-popover');
        hud.hidden = true;
        detailsEl.hidden = false;
        if (compactBtn) compactBtn.hidden = true;
        if (resetPosBtn) resetPosBtn.hidden = true;

        const wrap = document.createElement('div');
        wrap.style.cssText = 'display:inline-flex;align-items:center;gap:6px;min-width:0;';
        wrap.innerHTML = `
          <style>
            .th-docked-btn {
              display: inline-flex;
              align-items: center;
              gap: 6px;
              padding: 2px 7px;
              border: 1px solid rgba(148, 163, 184, 0.24);
              border-radius: 999px;
              background: rgba(148, 163, 184, 0.08);
              color: inherit;
              font-family: inherit;
              font-size: 11.5px;
              line-height: 1.25;
              cursor: pointer;
              white-space: nowrap;
            }
            .th-docked-btn:hover {
              background: rgba(148, 163, 184, 0.16);
            }
            .th-docked-dot {
              width: 7px;
              height: 7px;
              border-radius: 999px;
              background: var(--th-level, #34d399);
              flex-shrink: 0;
            }
            .th-docked-ctx {
              font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
              font-variant-numeric: tabular-nums;
              font-weight: 600;
            }
            .th-docked-sep {
              opacity: 0.35;
            }
            .th-docked-quota {
              font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
              font-variant-numeric: tabular-nums;
              font-weight: 600;
              color: var(--th-quota, #34d399);
            }
            .th-docked-caret {
              font-size: 10px;
              opacity: 0.7;
            }
            @media (max-width: 560px) {
              .th-docked-max { display: none; }
              .th-docked-qprefix-long { display: none; }
            }
            @media (min-width: 561px) {
              .th-docked-qprefix-short { display: none; }
            }
          </style>
          <button type="button" class="th-docked-btn" aria-expanded="false" title="点击展开 Token 与周额度明细">
            <span class="th-docked-dot" aria-hidden="true"></span>
            <span class="th-docked-ctx"><span class="th-docked-pct">--%</span> <span class="th-docked-used">等待</span><span class="th-docked-max"></span></span>
            <span class="th-docked-sep" aria-hidden="true">|</span>
            <span class="th-docked-quota"><span class="th-docked-qprefix-long">周余 </span><span class="th-docked-qprefix-short">余</span><span class="th-docked-qval">—</span></span>
            <span class="th-docked-caret" aria-hidden="true">▾</span>
          </button>
        `;
        docked.rightSlot.appendChild(wrap);
        const btn = wrap.querySelector('.th-docked-btn');
        dockedInline = {
          wrap,
          btn,
          pct: wrap.querySelector('.th-docked-pct'),
          used: wrap.querySelector('.th-docked-used'),
          max: wrap.querySelector('.th-docked-max'),
          quotaWrap: wrap.querySelector('.th-docked-quota'),
          qval: wrap.querySelector('.th-docked-qval'),
          caret: wrap.querySelector('.th-docked-caret'),
        };
      }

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
        if (isDockedTop) return;
        const saved = ctx.storage.get('pos', null);
        if (saved && typeof saved.left === 'number' && typeof saved.top === 'number') {
          moveTo(saved.left, saved.top, false);
        } else {
          applyDefaultPosition();
        }
      }

      function clampCurrentPosition() {
        if (isDockedTop || !hud.style.left || hud.style.transform) return;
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
      let latestReduxStore = null;
      let latestSelectedModel = null;
      let latestDiagText = '状态: 等待打开会话';
      let lastDiagSnapshot = {
        cascadeId: null,
        providerFound: false,
        providerSource: null,
        fiberDepth: null,
        hasContextWindowUsage: false,
        hasCostSummary: false,
        stepsCount: 0,
        modelHint: null,
        inferredMaxTokens: null,
        resolvedMode: null,
        resolvedSource: null,
        diagText: latestDiagText,
      };

      const debugFn = () => ({ ...lastDiagSnapshot });
      try {
        window.__AGYHUB_TOKEN_HUD_DEBUG__ = debugFn;
      } catch {
        // Ignore non-writable window errors.
      }

      function setExpanded(next) {
        expanded = Boolean(next);
        if (isDockedTop) {
          hud.hidden = !expanded;
          detailsEl.hidden = false;
          if (dockedInline) {
            dockedInline.btn.setAttribute('aria-expanded', String(expanded));
            dockedInline.caret.textContent = expanded ? '▴' : '▾';
          }
        } else {
          detailsEl.hidden = !expanded;
          summaryBtn.setAttribute('aria-expanded', String(expanded));
        }
        if (expanded) {
          populateQuickTheme();
          if (nativeActionBtn) {
            nativeActionBtn.hidden = !document.querySelector(INDICATOR_SELECTOR);
          }
        }
        requestAnimationFrame(clampCurrentPosition);
      }

      summaryBtn.addEventListener('click', () => setExpanded(!expanded));
      if (dockedInline) {
        dockedInline.btn.addEventListener('click', (e) => {
          e.stopPropagation();
          setExpanded(!expanded);
        });
      }

      const onDocPointerDown = (e) => {
        if (!isDockedTop || !expanded) return;
        const path = typeof e.composedPath === 'function' ? e.composedPath() : [];
        if (path.includes(hud) || (dockedInline && path.includes(dockedInline.btn))) return;
        setExpanded(false);
      };
      const onDocKeyDown = (e) => {
        if (isDockedTop && expanded && e.key === 'Escape') {
          setExpanded(false);
        }
      };
      if (isDockedTop) {
        document.addEventListener('pointerdown', onDocPointerDown);
        document.addEventListener('keydown', onDocKeyDown);
      }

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

      function setLabels(map) {
        for (const [k, text] of Object.entries(map)) {
          if (labels[k]) labels[k].textContent = text;
        }
      }

      function describeUsageSource(u) {
        if (!u) return latestDiagText;
        if (u.mode === 'cost-summary') return '来源: 累计用量 (无上下文窗口字段)';
        if (u.mode === 'estimated') return u.source === 'dom-est' ? '来源: 页面内容估算' : '来源: 会话步骤估算';
        if (u.source === 'fetch') return '来源: 网络响应';
        if (u.source === 'dom' || u.source === 'live') return '来源: 原生指示器';
        return '来源: 实时上下文';
      }

      function renderQuota() {
        const isLG = hud.classList.contains('liquid-glass');
        const modelHint = lastDiagSnapshot.modelHint || extractModelHint(null, latestSelectedModel);
        const q = resolveWeeklyQuota(latestReduxStore, cachedFetchQuota, modelHint);
        latestQuota = q;

        if (!q || q.percent === null) {
          const muted = isLG ? '#8B91A0' : '#94a3b8';
          if (quotaBadgeEl) {
            quotaBadgeEl.hidden = true;
            quotaBadgeEl.textContent = '';
          }
          if (dockedInline) {
            dockedInline.qval.textContent = '—';
            dockedInline.quotaWrap.style.setProperty('--th-quota', muted);
          }
          if (fields.quota) {
            if (q && q.plan && q.plan.promptAvail !== null) {
              fields.quota.textContent = `${q.plan.promptAvail} Credits`;
            } else {
              fields.quota.textContent = '—';
            }
          }
          if (fields.quotaReset) fields.quotaReset.textContent = '—';
          return;
        }

        const qLevel = q.percent <= 10 ? 'danger' : q.percent <= 30 ? 'warn' : 'ok';
        const qColor = isLG
          ? (qLevel === 'danger' ? '#FFB4AA' : qLevel === 'warn' ? '#FFD60A' : '#30D158')
          : (qLevel === 'danger' ? '#f87171' : qLevel === 'warn' ? '#fbbf24' : '#34d399');

        if (quotaBadgeEl) {
          quotaBadgeEl.hidden = false;
          quotaBadgeEl.textContent = `周余 ${q.percent}%`;
          quotaBadgeEl.style.setProperty('--quota-color', qColor);
        }
        if (dockedInline) {
          dockedInline.qval.textContent = `${q.percent}%`;
          dockedInline.quotaWrap.style.setProperty('--th-quota', qColor);
        }
        if (fields.quota) {
          const modelPart = q.modelLabel ? ` (${q.modelLabel})` : '';
          fields.quota.textContent = `${q.percent}%${modelPart}`;
        }
        if (fields.quotaReset) {
          fields.quotaReset.textContent = formatResetCountdown(q.resetTime);
        }
      }

      function renderUsage(u, diagText) {
        const isLG = hud.classList.contains('liquid-glass');
        if (diagText) latestDiagText = diagText;

        if (!u) {
          const idleColor = isLG ? '#8B91A0' : '#94a3b8';
          hud.setAttribute('data-level', 'idle');
          hud.style.setProperty('--level-color', idleColor);
          pctEl.textContent = 'Ctx';
          tokEl.textContent = '等待会话';
          if (dockedInline) {
            dockedInline.pct.textContent = 'Ctx';
            dockedInline.used.textContent = '等待';
            dockedInline.max.textContent = '';
            dockedInline.btn.style.setProperty('--th-level', idleColor);
          }
          if (sourceTag) {
            sourceTag.hidden = true;
            sourceTag.textContent = '';
          }
          compactedTag.hidden = true;
          ringFill.setAttribute('stroke-dashoffset', RING_CIRC.toFixed(2));
          miniFill.style.width = '0%';
          stackedEl.hidden = true;
          setLabels({
            used: '上下文已用',
            max: '上下文上限',
            inst: '系统/指令',
            conv: '对话消息',
            free: '剩余可用',
          });
          Object.values(fields).forEach((el) => { if (el) el.textContent = '—'; });
          if (diagEl) diagEl.textContent = latestDiagText;
          renderQuota();
          return;
        }

        if (u.mode === 'cost-summary') {
          const okColor = isLG ? '#30D158' : '#34d399';
          hud.setAttribute('data-level', 'ok');
          hud.style.setProperty('--level-color', okColor);
          pctEl.textContent = 'Tok';
          tokEl.textContent = `总计 ${formatTokens(u.usedTokens)}`;
          if (dockedInline) {
            dockedInline.pct.textContent = 'Tok';
            dockedInline.used.textContent = formatTokens(u.usedTokens);
            dockedInline.max.textContent = '';
            dockedInline.btn.style.setProperty('--th-level', okColor);
          }
          if (sourceTag) {
            sourceTag.hidden = false;
            sourceTag.textContent = '累计';
          }
          compactedTag.hidden = true;
          ringFill.setAttribute('stroke-dashoffset', (RING_CIRC * 0.25).toFixed(2));
          miniFill.style.width = '100%';

          setLabels({
            used: '累计输入',
            max: '缓存命中',
            inst: '累计输出',
            conv: '调用次数',
            free: u.estimatedCostUsd !== null ? '预估费用' : '总计 Token',
          });

          fields.used.textContent = `${formatTokens(u.inputTokens)} (${u.inputTokens.toLocaleString()})`;
          fields.max.textContent = `${formatTokens(u.cacheReadTokens)} (${u.cacheReadTokens.toLocaleString()})`;
          fields.inst.textContent = formatTokens(u.outputTokens);
          fields.conv.textContent = u.generationCount !== null ? `${u.generationCount} 次` : '—';
          fields.free.textContent = u.estimatedCostUsd !== null
            ? `$${u.estimatedCostUsd.toFixed(4)}`
            : formatTokens(u.usedTokens);

          if (u.usedTokens > 0) {
            stackedEl.hidden = false;
            segInst.style.width = `${Math.min(100, (u.inputTokens / u.usedTokens) * 100).toFixed(1)}%`;
            segConv.style.width = `${Math.min(100, (u.cacheReadTokens / u.usedTokens) * 100).toFixed(1)}%`;
          } else {
            stackedEl.hidden = true;
          }
          if (diagEl) diagEl.textContent = describeUsageSource(u);
          renderQuota();
          return;
        }

        const isEstimated = u.mode === 'estimated';
        const hasPct = typeof u.percent === 'number' && Number.isFinite(u.percent);
        const pct = hasPct ? Math.max(0, Math.min(100, Math.round(u.percent))) : null;
        const level = pct === null
          ? 'ok'
          : pct >= warnThreshold
            ? 'danger'
            : pct >= Math.max(50, warnThreshold - 15)
              ? 'warn'
              : 'ok';
        const color = isLG
          ? (level === 'danger' ? '#FFB4AA' : level === 'warn' ? '#FFD60A' : '#30D158')
          : (level === 'danger' ? '#f87171' : level === 'warn' ? '#fbbf24' : '#34d399');
        hud.setAttribute('data-level', level);
        hud.style.setProperty('--level-color', color);

        const prefix = isEstimated ? '~' : '';
        pctEl.textContent = pct !== null ? `${prefix}${pct}%` : 'Tok';
        if (u.usedTokens !== null && u.maxTokens !== null) {
          tokEl.textContent = `${prefix}${formatTokens(u.usedTokens)} / ${formatTokens(u.maxTokens)}`;
        } else if (u.usedTokens !== null) {
          tokEl.textContent = `${prefix}${formatTokens(u.usedTokens)} 已用`;
        } else {
          tokEl.textContent = '上下文占用';
        }
        if (dockedInline) {
          dockedInline.btn.style.setProperty('--th-level', color);
          dockedInline.pct.textContent = pct !== null ? `${prefix}${pct}%` : 'Tok';
          dockedInline.used.textContent = u.usedTokens !== null ? `${prefix}${formatTokens(u.usedTokens)}` : '上下文';
          dockedInline.max.textContent = u.maxTokens !== null ? `/${formatTokens(u.maxTokens)}` : '';
        }

        if (sourceTag) {
          if (isEstimated) {
            sourceTag.hidden = false;
            sourceTag.textContent = '估算';
          } else {
            sourceTag.hidden = true;
            sourceTag.textContent = '';
          }
        }
        compactedTag.hidden = !u.compacted;

        const barPct = pct !== null ? pct : 35;
        const offset = RING_CIRC * (1 - barPct / 100);
        ringFill.setAttribute('stroke-dashoffset', offset.toFixed(2));
        miniFill.style.width = `${barPct}%`;

        setLabels({
          used: '上下文已用',
          max: '上下文上限',
          inst: isEstimated ? '模型与工具' : '系统/指令',
          conv: isEstimated ? '用户输入' : '对话消息',
          free: '剩余可用',
        });

        fields.used.textContent = u.usedTokens !== null
          ? `${prefix}${formatTokens(u.usedTokens)} (${u.usedTokens.toLocaleString()})`
          : `${pct}%`;
        fields.max.textContent = u.maxTokens !== null
          ? `${formatTokens(u.maxTokens)} (${u.maxTokens.toLocaleString()})`
          : '—';
        fields.inst.textContent = u.instructionTokens !== null ? `${prefix}${formatTokens(u.instructionTokens)}` : '—';
        fields.conv.textContent = u.conversationTokens !== null ? `${prefix}${formatTokens(u.conversationTokens)}` : '—';
        fields.free.textContent = u.freeTokens !== null ? `${prefix}${formatTokens(u.freeTokens)}` : '—';

        if (u.maxTokens > 0 && u.instructionTokens !== null && u.conversationTokens !== null) {
          stackedEl.hidden = false;
          segInst.style.width = `${Math.min(100, (u.instructionTokens / u.maxTokens) * 100).toFixed(1)}%`;
          segConv.style.width = `${Math.min(100, (u.conversationTokens / u.maxTokens) * 100).toFixed(1)}%`;
        } else {
          stackedEl.hidden = true;
        }
        if (diagEl) diagEl.textContent = describeUsageSource(u);
        renderQuota();
      }

      function resolveUsageFromState(state, opts = {}) {
        if (!state || typeof state !== 'object') return null;
        const modelHint = extractModelHint(state, opts.selectedModel ?? latestSelectedModel);
        const fallbackMaxTokens = inferModelMaxTokens(modelHint, opts.reduxStore ?? latestReduxStore);

        if (state.contextWindowUsage) {
          const ctxUsage = normalizeContextWindowUsage(state.contextWindowUsage, {
            state,
            fallbackMaxTokens,
            source: opts.source || 'state',
          });
          if (ctxUsage) {
            return { usage: ctxUsage, modelHint, fallbackMaxTokens };
          }
        }
        if (state.costSummary) {
          const costUsage = normalizeCostSummary(state.costSummary);
          if (costUsage) {
            return { usage: costUsage, modelHint, fallbackMaxTokens };
          }
        }
        const estUsage = estimateUsageFromSteps(state, fallbackMaxTokens);
        if (estUsage) {
          return { usage: estUsage, modelHint, fallbackMaxTokens };
        }
        return { usage: null, modelHint, fallbackMaxTokens };
      }

      function updateDiagSnapshot(patch) {
        lastDiagSnapshot = { ...lastDiagSnapshot, ...patch };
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
            const res = resolveUsageFromState(state, { source: 'provider' });
            const stepsCount = Array.isArray(state && state.trajectorySlice && state.trajectorySlice.stepsInSlice)
              ? state.trajectorySlice.stepsInSlice.length
              : 0;
            updateDiagSnapshot({
              cascadeId,
              hasContextWindowUsage: Boolean(state && state.contextWindowUsage),
              hasCostSummary: Boolean(state && state.costSummary),
              stepsCount,
              modelHint: res ? res.modelHint : null,
              inferredMaxTokens: res ? res.fallbackMaxTokens : null,
              resolvedMode: res && res.usage ? res.usage.mode : null,
              resolvedSource: res && res.usage ? res.usage.source : null,
            });
            if (res && res.usage) {
              latestUsage = res.usage;
              renderUsage(res.usage);
            } else if (!document.querySelector(INDICATOR_SELECTOR) && latestUsage && latestUsage.source !== 'fetch') {
              latestUsage = null;
              const idleDiag = '状态: 已连接会话，等待首轮用量数据';
              updateDiagSnapshot({ diagText: idleDiag });
              renderUsage(null, idleDiag);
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
          if (hit && hit.reduxStore) latestReduxStore = hit.reduxStore;
          if (hit && hit.selectedModel) latestSelectedModel = hit.selectedModel;

          if (hit && hit.provider) {
            syncProviderSubscription(hit.provider, target.cascadeId);
          } else if (switched) {
            detachProviderSubscription();
          }

          const state = hit && hit.state ? hit.state : null;
          const res = state ? resolveUsageFromState(state, {
            source: hit.source || 'state',
            selectedModel: hit.selectedModel,
            reduxStore: hit.reduxStore,
          }) : null;
          const stepsCount = Array.isArray(state && state.trajectorySlice && state.trajectorySlice.stepsInSlice)
            ? state.trajectorySlice.stepsInSlice.length
            : 0;

          if (res && res.usage) {
            latestUsage = res.usage;
            updateDiagSnapshot({
              cascadeId: target.cascadeId,
              providerFound: Boolean(hit && hit.provider),
              providerSource: hit ? hit.source : null,
              fiberDepth: hit && typeof hit.fiberDepth === 'number' ? hit.fiberDepth : null,
              hasContextWindowUsage: Boolean(state && state.contextWindowUsage),
              hasCostSummary: Boolean(state && state.costSummary),
              stepsCount,
              modelHint: res.modelHint,
              inferredMaxTokens: res.fallbackMaxTokens,
              resolvedMode: res.usage.mode,
              resolvedSource: res.usage.source,
              diagText: describeUsageSource(res.usage),
            });
            renderUsage(res.usage);
            return;
          }

          // Fallback: if React Fiber/state had no usable token data, estimate from visible DOM messages.
          const fallbackMax = res ? res.fallbackMaxTokens : inferModelMaxTokens(extractModelHint(state, latestSelectedModel), latestReduxStore);
          const domEst = estimateUsageFromDOM(target.el, fallbackMax);
          if (domEst) {
            latestUsage = domEst;
            updateDiagSnapshot({
              cascadeId: target.cascadeId,
              providerFound: Boolean(hit && hit.provider),
              providerSource: hit ? hit.source : null,
              fiberDepth: hit && typeof hit.fiberDepth === 'number' ? hit.fiberDepth : null,
              hasContextWindowUsage: Boolean(state && state.contextWindowUsage),
              hasCostSummary: Boolean(state && state.costSummary),
              stepsCount,
              modelHint: res ? res.modelHint : null,
              inferredMaxTokens: fallbackMax,
              resolvedMode: domEst.mode,
              resolvedSource: domEst.source,
              diagText: describeUsageSource(domEst),
            });
            renderUsage(domEst);
            return;
          }

          updateDiagSnapshot({
            cascadeId: target.cascadeId,
            providerFound: Boolean(hit && hit.provider),
            providerSource: hit ? hit.source : null,
            fiberDepth: hit && typeof hit.fiberDepth === 'number' ? hit.fiberDepth : null,
            hasContextWindowUsage: Boolean(state && state.contextWindowUsage),
            hasCostSummary: Boolean(state && state.costSummary),
            stepsCount,
            modelHint: res ? res.modelHint : null,
            inferredMaxTokens: fallbackMax,
            resolvedMode: null,
            resolvedSource: null,
          });
        } else {
          detachProviderSubscription();
          updateDiagSnapshot({
            cascadeId: null,
            providerFound: false,
            providerSource: null,
            fiberDepth: null,
            hasContextWindowUsage: false,
            hasCostSummary: false,
            stepsCount: 0,
            resolvedMode: null,
            resolvedSource: null,
          });
        }

        if (indicatorEl) {
          const parsed = parseIndicatorDOM(indicatorEl);
          if (parsed) {
            latestUsage = parsed;
            updateDiagSnapshot({
              resolvedMode: parsed.mode,
              resolvedSource: parsed.source,
              diagText: describeUsageSource(parsed),
            });
            renderUsage(parsed);
            return;
          }
        }

        if (!target && !indicatorEl) {
          const idleDiag = '状态: 等待打开会话';
          updateDiagSnapshot({ diagText: idleDiag });
          if (latestUsage !== null) {
            latestUsage = null;
          }
          renderUsage(null, idleDiag);
        } else if (switched || (latestUsage && latestUsage.source !== 'fetch')) {
          const idleDiag = lastDiagSnapshot.providerFound
            ? '状态: 已连接会话，等待首轮用量数据'
            : '状态: 已检测到会话视图，未找到用量数据';
          updateDiagSnapshot({ diagText: idleDiag });
          latestUsage = null;
          renderUsage(null, idleDiag);
        }
      }

      // Supplementary JSON transport tap for fallback gRPC-Web JSON mode.
      const unsubFetch = ctx.onFetchResponse(({ text }) => {
        if (!text) return;
        const hasUsage =
          text.includes('contextWindowUsage') ||
          text.includes('context_window_usage') ||
          text.includes('estimatedTokensUsed') ||
          text.includes('estimated_tokens_used');
        const hasQuota =
          text.includes('quotaInfo') ||
          text.includes('quota_info') ||
          text.includes('remainingFraction') ||
          text.includes('remaining_fraction') ||
          text.includes('planStatus') ||
          text.includes('plan_status');
        if (!hasUsage && !hasQuota) return;

        try {
          const parsed = JSON.parse(text);
          if (hasQuota) {
            const q = extractQuotaFromObject(parsed, lastDiagSnapshot.modelHint, 0, { models: [], plan: null });
            if (q.models.length > 0 || q.plan) {
              cachedFetchQuota = q;
              renderQuota();
            }
          }
          if (hasUsage) {
            const cwu = findContextWindowUsage(parsed, 0);
            const fallbackMax = inferModelMaxTokens(extractModelHint(null, latestSelectedModel), latestReduxStore);
            const usage = normalizeContextWindowUsage(cwu, { source: 'fetch', fallbackMaxTokens: fallbackMax });
            if (usage) {
              latestUsage = usage;
              updateDiagSnapshot({
                resolvedMode: usage.mode,
                resolvedSource: usage.source,
                diagText: describeUsageSource(usage),
              });
              renderUsage(latestUsage);
            }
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
        if (isDockedTop) {
          document.removeEventListener('pointerdown', onDocPointerDown);
          document.removeEventListener('keydown', onDocKeyDown);
        }
        detachProviderSubscription();
        unsubFetch();
        if (dockedInline && dockedInline.wrap) {
          dockedInline.wrap.remove();
        }
        if (docked) {
          docked.release();
        }
        try {
          if (window.__AGYHUB_TOKEN_HUD_DEBUG__ === debugFn) {
            delete window.__AGYHUB_TOKEN_HUD_DEBUG__;
          }
        } catch {
          // Ignore cleanup errors.
        }
        overlay.destroy();
      };
    },
  });
})();
