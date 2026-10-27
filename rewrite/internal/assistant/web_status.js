(() => {
  const inputs = Array.from(document.querySelectorAll('textarea, [contenteditable="true"]'));
  const isLoginField = (el) => {
    const hint = ((el.getAttribute && (el.getAttribute('placeholder') || el.getAttribute('aria-label'))) || '').toLowerCase();
    return /手机号|邮箱|验证码|phone|email|verification/.test(hint);
  };
  const chatInput = inputs.find((el) => !isLoginField(el));
  const nodes = Array.from(document.querySelectorAll('.ds-assistant-message-main-content, [class*="ds-assistant-message-main-content"]'));
  const last = nodes.length ? nodes[nodes.length - 1] : null;
  const textOf = (el) => {
    if (!el) return '';
    const clone = el.cloneNode(true);
    clone.querySelectorAll('button, [role="button"], .ds-button, svg').forEach((node) => node.remove());
    return (clone.innerText || clone.textContent || '').trim();
  };
  const body = (document.body && document.body.innerText) || '';
  return {
    url: location.href,
    title: document.title,
    input: !!chatInput,
    login_required: !chatInput,
    assistant_text: textOf(last),
    body: body.slice(0, 500)
  };
})()
