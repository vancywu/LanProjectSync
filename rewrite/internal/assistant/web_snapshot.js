(() => {
  const nodes = Array.from(document.querySelectorAll('.ds-assistant-message-main-content, [class*="ds-assistant-message-main-content"]'));
  const last = nodes.length ? nodes[nodes.length - 1] : null;
  const textOf = (el) => {
    if (!el) return '';
    const clone = el.cloneNode(true);
    clone.querySelectorAll('button, [role="button"], .ds-button, svg').forEach((node) => node.remove());
    return (clone.innerText || clone.textContent || '').trim();
  };
  const controls = Array.from(document.querySelectorAll('button, div[role="button"]'));
  const stop = controls.some((el) => {
    const label = ((el.getAttribute('aria-label') || '') + ' ' + (el.innerText || '')).trim();
    if (!/停止生成|停止|stop generating|stop/i.test(label)) return false;
    const rects = el.getClientRects();
    return rects.length > 0 && rects[0].width > 0 && rects[0].height > 0;
  });
  return {
    count: nodes.length,
    users: document.querySelectorAll('[class*="fbb737a4"]').length,
    text: textOf(last),
    stop: stop,
    url: location.href,
    title: document.title,
    body: ((document.body && document.body.innerText) || '').slice(0, 1200)
  };
})()
