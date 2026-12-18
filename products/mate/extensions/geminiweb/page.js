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
    if (/^(manage|settings|help|get help|learn more|upgrade|view all|more|管理|设置|帮助|升级|了解更多|查看全部|更多)(\s|$|[:：])/i.test(value)) return false;
    return true;
  });
  const label = el => text(el).split('\n').map(s => s.trim()).filter(Boolean)[0];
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
      sendFound: !!first('send'),
      options: options().length,
      responses: all('response').length,
      stopVisible: !!first('stop'),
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
    const models = options().map(el => ({ id: label(el), label: text(el).replace(/\n/g, ' · ') }))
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
    const button = first('send');
    return { ok: !!button && !button.disabled && button.getAttribute('aria-disabled') !== 'true' };
  }
  if (action === 'send') {
    const value = editor.isContentEditable ? (editor.innerText || editor.textContent || '') : (editor.value || '');
    // Editors may normalize spaces/newlines; compare normalized text so that is not
    // mistaken for a truncated prompt, while real truncation/modification still fails.
    if (normalize(value) !== normalize(arg.prompt)) {
      return { error: '网页输入框内容校验失败，未发送请求。' };
    }
    const button = first('send');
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
    first('stop')?.click();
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
    const value = text(last);
    if (value !== state.lastText) {
      state.lastText = value;
      state.lastChangeAt = now;
    }
    const container = last?.closest?.('model-response') || last?.parentElement || null;
    let copy = false;
    if (container) {
      try {
        copy = [...container.querySelectorAll(sel('complete'))].some(visible);
      } catch (_) { copy = false; }
    }
    const stop = first('stop');
    const busyAttr = !!container && (
      container.getAttribute?.('aria-busy') === 'true' ||
      !!container.querySelector?.('[aria-busy="true"]')
    );
    // Copy buttons can be hover-only, and Gemini sometimes leaves aria-busy="true"
    // on a finished markdown block. Treat a new answer with no stop button that
    // has stayed unchanged for a while as complete; require a longer quiet period
    // when the busy marker lingers.
    const stableFor = now - (state.lastChangeAt || now);
    const done = !!value && !stop && (copy || stableFor >= (busyAttr ? 3000 : 1200));
    return { text: value, done, copy, stableFor, busy: busyAttr };
  }
  return { error: 'Unknown page adapter action' };
})
