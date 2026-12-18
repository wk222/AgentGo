(function (action, arg, selectors) {
  if (location.origin !== 'https://gemini.google.com') {
    return { error: '请先在独立浏览器窗口中完成 Google 登录。' };
  }
  const sel = name => {
    const value = selectors?.[name];
    return Array.isArray(value) ? value.join(',') : (value || '');
  };
  const visible = el => !!el && !!(el.getClientRects().length);
  const all = name => {
    const selector = sel(name);
    if (!selector) return [];
    let found = [];
    try { found = [...document.querySelectorAll(selector)]; } catch (_) { found = []; }
    found = found.filter(visible);
    if (found.length) return found;
    // Components such as rich-textarea/menu may live in open shadow roots.
    const scoped = [];
    const visit = root => {
      let children = [];
      try { children = [...root.querySelectorAll('*')]; } catch (_) { children = []; }
      for (const el of children) {
        if (!el.shadowRoot) continue;
        try { scoped.push(...el.shadowRoot.querySelectorAll(selector)); } catch (_) {}
        visit(el.shadowRoot);
      }
    };
    visit(document);
    return scoped.filter(visible);
  };
  const first = name => all(name)[0];
  const text = el => (el?.innerText || el?.textContent || '').trim();
  // While a reply is being revealed, Gemini keeps the not yet shown part in
  // `.pending` spans that innerText leaves out; a page that is not painting
  // (background tab) never reveals them, so read the text nodes themselves.
  const BLOCKS = /^(P|DIV|LI|UL|OL|PRE|H[1-6]|TABLE|TR|BLOCKQUOTE)$/;
  // Parts of a reply turn that are not the answer: the thinking card, the
  // thumbs/copy toolbar, and the follow-up question offered after the answer.
  const NOT_ANSWER = '[data-testid="chat-thought-card"],[data-testid="chat-response-action-bar"],[data-testid="elicitation"],[data-hide-from-message-actions]';
  const replyText = el => {
    if (!el?.querySelector?.('.pending') && !el?.querySelector?.(NOT_ANSWER)) return text(el);
    let out = '';
    const walk = node => {
      if (node.nodeType === 3) { out += node.nodeValue; return; }
      if (node.nodeType !== 1 || node.tagName === 'SCRIPT' || node.tagName === 'STYLE') return;
      if (node.matches?.(NOT_ANSWER)) return;
      if (node.tagName === 'BR') { out += '\n'; return; }
      const block = BLOCKS.test(node.tagName);
      if (block && out && !out.endsWith('\n')) out += '\n';
      node.childNodes.forEach(walk);
      if (block && !out.endsWith('\n')) out += '\n';
    };
    walk(el);
    return out.trim();
  };
  const normalize = value => (value || '')
    .replace(/[\u200b\ufeff]/g, '')
    .replace(/\u00a0/g, ' ')
    .replace(/\r\n?/g, '\n')
    .replace(/\s+/g, ' ')
    .trim();
  const editor = first('editor');
  const signIn = all('login').length > 0 ||
    all('loginFallback').length > 0 ||
    all('editor').length === 0 && /accounts\.google\.com/.test(location.href || '');
  const options = () => all('option').filter(el => {
    const value = text(el);
    if (!value || value.length > 500 || el.querySelector(sel('option'))) return false;
    if (el.getAttribute('aria-disabled') === 'true' || el.hasAttribute('disabled')) return false;
    // Locked (upgrade) entries and sub-menu / dialog openers such as "Thinking level" are not models.
    const popup = el.getAttribute('aria-haspopup');
    if (popup && popup !== 'false') return false;
    if (/locked|upgrade/i.test(el.getAttribute('aria-description') || '') || /upsell/i.test(el.getAttribute('data-test-id') || '')) return false;
    if (/^(manage|settings|help|get help|learn more|upgrade|view all|more|管理|设置|帮助|升级|了解更多|查看全部|更多)(\s|$|[:：])/i.test(value)) return false;
    return true;
  });
  // Icon fonts render their glyph name ("check_small", "lock") as text inside aria-hidden spans.
  const labelLines = el => {
    const decor = new Set([...(el.querySelectorAll?.('[aria-hidden="true"]') || [])].map(text));
    return text(el).split('\n').map(s => s.trim()).filter(s => s && !decor.has(s));
  };
  const label = el => labelLines(el)[0];

  // Language-independent fallback for the send and stop buttons: when the label
  // selectors miss (an interface language they do not cover), recognise the
  // buttons inside the composer by their Material icon or structural slot.
  const ICONS = 'mat-icon,.mat-icon,.material-icons,.material-symbols-outlined,.material-symbols-rounded,.google-symbols,[fonticon],[data-mat-icon-name],[svgicon]';
  const TURNS = 'model-response,user-query,section[data-test-id="model-response"],section[data-test-id="user-query"]';
  const OUTSIDE_COMPOSER = TURNS + ',nav,aside,header,dialog,[role="dialog"],[role="alertdialog"],[aria-modal="true"],mat-dialog-container,.cdk-overlay-container';
  const MIC = 'speech-dictation-mic-button,.mic-button-container,[data-test-id*="mic" i]';
  const SEND_ICONS = new Set(['send', 'arrow_upward', 'arrow_upward_alt', 'north']);
  const STOP_ICONS = new Set(['stop', 'stop_circle', 'pause', 'pause_circle', 'pause_circle_filled', 'pause_circle_outline', 'square', 'crop_square']);
  const iconNames = control => {
    const names = new Set();
    const add = raw => {
      const value = (raw || '').trim();
      if (/^[a-z0-9_ -]{1,40}$/i.test(value)) names.add(value.toLowerCase().replace(/[\s-]+/g, '_'));
    };
    const attrs = el => ['fonticon', 'data-mat-icon-name', 'svgicon'].forEach(name => add(el.getAttribute?.(name)));
    attrs(control);
    for (const icon of control.querySelectorAll?.(ICONS) || []) {
      attrs(icon);
      add(icon.textContent);
    }
    return names;
  };
  const upwards = el => el.parentElement || el.getRootNode?.()?.host || null;
  const composerButtons = () => {
    let root = null;
    for (let node = editor && upwards(editor), depth = 0;
      node && depth < 10 && node !== document.body && node !== document.documentElement;
      node = upwards(node), depth++) {
      if (node.matches?.(OUTSIDE_COMPOSER) || node.querySelector?.(TURNS)) break;
      root = node;
    }
    if (!root) return [];
    return [...root.querySelectorAll('button')].filter(b => visible(b) && !b.closest?.(OUTSIDE_COMPOSER));
  };
  const iconControl = kind => composerButtons().find(button => {
    const stop = !!button.querySelector?.('.stop-icon') || [...iconNames(button)].some(n => STOP_ICONS.has(n));
    if (kind === 'stop') return stop;
    if (stop || button.closest?.(MIC)) return false;
    return !!button.querySelector?.('.send-button-icon') || !!button.closest?.('.send-button-container') ||
      [...iconNames(button)].some(n => SEND_ICONS.has(n));
  });
  const sendButton = () => first('send') || iconControl('send');
  const stopButton = () => first('stop') || iconControl('stop');

  if (action === 'status') {
    return { ready: !!editor && !signIn, title: document.title };
  }
  if (action === 'diagnose') {
    const counts = {};
    for (const name of Object.keys(selectors || {})) counts[name] = all(name).length;
    const errorText = all('error').map(text).filter(Boolean).join('\n');
    return {
      ok: !!(editor && !signIn),
      ready: !!editor && !signIn,
      title: document.title,
      origin: location.origin,
      editorFound: !!editor,
      signIn,
      menuFound: !!first('menu'),
      sendFound: !!sendButton(),
      options: options().length,
      responses: all('response').length,
      stopVisible: !!stopButton(),
      errorText: errorText.slice(0, 600),
      counts,
    };
  }
  if (!editor || signIn) return { error: 'Gemini 网页尚不可用，请完成登录或处理网页上的提示，然后刷新状态。' };
  if (action === 'menu') {
    const button = first('menu');
    if (!button) return { error: '未找到 Gemini 模型菜单；可使用网页当前模型，或更新 selectors.json。' };
    if (button.getAttribute('aria-expanded') !== 'true') button.click();
    return { ok: true };
  }
  if (action === 'models') {
    const models = options().map(el => ({ id: label(el), label: labelLines(el).join(' · ') }))
      .filter(m => m.id);
    return { models: models.filter((m, i) => models.findIndex(v => v.id === m.id) === i) };
  }
  if (action === 'select') {
    const option = options().find(el => label(el) === arg.model);
    if (!option) return { error: '该模型不在当前账号的网页菜单中；请刷新模型列表。' };
    option.click();
    return { ok: true };
  }
  if (action === 'dismiss') {
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    return { ok: true };
  }
  if (action === 'focus') {
    editor.focus();
    if (editor.isContentEditable) {
      const range = document.createRange();
      range.selectNodeContents(editor);
      const selection = window.getSelection();
      selection.removeAllRanges();
      selection.addRange(range);
    } else if (editor.select) editor.select();
    return { ok: true };
  }
  if (action === 'sendReady') {
    const button = sendButton();
    return { ok: !!button && !button.disabled && button.getAttribute('aria-disabled') !== 'true' };
  }
  if (action === 'send') {
    const value = editor.isContentEditable ? (editor.innerText || editor.textContent || '') : (editor.value || '');
    // Editors may normalize spaces/newlines; compare normalized text so that is not
    // mistaken for a truncated prompt, while real truncation/modification still fails.
    if (normalize(value) !== normalize(arg.prompt)) {
      return { error: '网页输入框内容校验失败，未发送请求。' };
    }
    const button = sendButton();
    if (!button || button.disabled || button.getAttribute('aria-disabled') === 'true') {
      return { error: 'Gemini 发送按钮不可用；请检查登录、额度或网页提示。' };
    }
    const responses = all('response').length;
    window.__mateGemini = {
      before: responses,
      sentAt: Date.now(),
      lastText: '',
      lastChangeAt: Date.now(),
    };
    button.click();
    return { ok: true };
  }
  if (action === 'stop') {
    stopButton()?.click();
    return { ok: true };
  }
  if (action === 'result') {
    const error = all('error').map(text).filter(Boolean).join('\n');
    if (error) return { error: error.slice(0, 1200) };
    const responses = all('response');
    const before = window.__mateGemini?.before ?? responses.length;
    if (responses.length <= before) return { text: '', done: false };
    const last = responses[responses.length - 1];
    const now = Date.now();
    const state = window.__mateGemini || (window.__mateGemini = {
      before, sentAt: now, lastText: '', lastChangeAt: now,
    });
    const value = replyText(last);
    if (value !== state.lastText) {
      state.lastText = value;
      state.lastChangeAt = now;
    }
    const container = last?.closest?.('model-response,section[data-test-id="model-response"]') || last?.parentElement || null;
    // The newer page reports the turn state itself: "streaming" until it is "settled".
    const turnStatus = container?.getAttribute?.('data-turn-status') || '';
    let copy = false;
    if (container) {
      try {
        copy = [...container.querySelectorAll(sel('complete'))].some(visible);
      } catch (_) { copy = false; }
    }
    const stop = stopButton();
    const busyAttr = !!container && (
      turnStatus === 'streaming' ||
      container.getAttribute?.('aria-busy') === 'true' ||
      !!container.querySelector?.('[aria-busy="true"]')
    );
    // Copy buttons can be hover-only, and Gemini sometimes leaves aria-busy="true"
    // on a finished markdown block. Treat a new answer with no stop button that
    // has stayed unchanged for a while as complete; require a longer quiet period
    // when the busy marker lingers.
    const stableFor = now - (state.lastChangeAt || now);
    const done = !!value && !stop && (copy || turnStatus === 'settled' || stableFor >= (busyAttr ? 3000 : 1200));
    return { text: value, done, copy, stableFor, busy: busyAttr };
  }
  return { error: 'Unknown page adapter action' };
})
