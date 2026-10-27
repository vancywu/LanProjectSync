(() => {
  const candidates = Array.from(document.querySelectorAll('button, a, div[role="button"]'));
  const wanted = /^(开启新对话|新对话|新建对话|new chat)$/i;
  const item = candidates.find((el) => {
    const label = ((el.innerText || '') + ' ' + (el.getAttribute('aria-label') || '')).trim();
    if (!wanted.test(label)) return false;
    const rects = el.getClientRects();
    return rects.length > 0 && rects[0].width > 0 && rects[0].height > 0;
  });
  if (!item) return { clicked: false };
  item.click();
  return { clicked: true, label: (item.innerText || '').trim() };
})()
