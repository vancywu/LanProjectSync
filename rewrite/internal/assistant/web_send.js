(async () => {
  const text = {{TEXT}};
  const textOf = (el) => {
    if (!el) return '';
    const clone = el.cloneNode(true);
    clone.querySelectorAll('button, [role="button"], .ds-button, svg').forEach((node) => node.remove());
    return (clone.innerText || clone.textContent || '').trim();
  };
  const inputs = Array.from(document.querySelectorAll('textarea, [contenteditable="true"]'));
  const isLoginField = (el) => {
    const hint = ((el.getAttribute && (el.getAttribute('placeholder') || el.getAttribute('aria-label'))) || '').toLowerCase();
    return /手机号|邮箱|验证码|phone|email|verification/.test(hint);
  };
  const input = inputs.find((el) => !isLoginField(el));
  if (!input) return { ok: false, error: '未找到 DeepSeek 对话输入框，请先登录网页版' };
  input.focus();
  let valueLength = 0;
  if (input.tagName === 'TEXTAREA') {
    const descriptor = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value');
    if (descriptor && descriptor.set) descriptor.set.call(input, text);
    else input.value = text;
    const tracker = input._valueTracker;
    if (tracker) tracker.setValue('');
    input.dispatchEvent(new InputEvent('input', { bubbles: true, composed: true, inputType: 'insertText', data: text }));
    input.dispatchEvent(new Event('change', { bubbles: true }));
    valueLength = (input.value || '').length;
  } else {
    const selection = window.getSelection();
    const range = document.createRange();
    range.selectNodeContents(input);
    selection.removeAllRanges();
    selection.addRange(range);
    document.execCommand('insertText', false, text);
    valueLength = (input.innerText || '').length;
  }
  await new Promise((resolve) => setTimeout(resolve, 180));
  if (valueLength === 0) return { ok: false, error: '网页输入框没有接受文本，请刷新页面后重试' };
  const nodes = Array.from(document.querySelectorAll('.ds-assistant-message-main-content, [class*="ds-assistant-message-main-content"]'));
  const last = nodes.length ? nodes[nodes.length - 1] : null;
  const beforeCount = nodes.length;
  const beforeText = textOf(last);
  const userNodes = Array.from(document.querySelectorAll('[class*="fbb737a4"]'));
  const beforeUsers = userNodes.length;
  // DeepSeek disables the circular send button until its React state sees the
  // textarea update. Dispatching Enter to the focused textarea is the reliable
  // submit path and is what the working CDP bridge uses.
  input.focus();
  for (const type of ['keydown', 'keypress', 'keyup']) {
    input.dispatchEvent(new KeyboardEvent(type, {
      key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true, cancelable: true
    }));
  }
  await new Promise((resolve) => setTimeout(resolve, 900));
  const afterUsers = document.querySelectorAll('[class*="fbb737a4"]').length;
  const remaining = input.tagName === 'TEXTAREA' ? (input.value || '') : (input.innerText || '');
  return {
    ok: true,
    before_count: beforeCount,
    before_text: beforeText,
    before_users: beforeUsers,
    user_count: afterUsers,
    submitted: afterUsers > beforeUsers || remaining.trim().length === 0,
    value_length: valueLength,
    remaining_length: remaining.trim().length
  };
})()
