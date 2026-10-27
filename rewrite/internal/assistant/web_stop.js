(() => {
  const controls = Array.from(document.querySelectorAll('button, div[role="button"]'));
  const item = controls.find((el) => {
    const label = ((el.getAttribute('aria-label') || '') + ' ' + (el.innerText || '')).trim();
    if (!/停止生成|停止|stop generating/i.test(label)) return false;
    const rects = el.getClientRects();
    return rects.length > 0 && rects[0].width > 0 && rects[0].height > 0;
  });
  if (item) { item.click(); return { clicked: true }; }
  return { clicked: false };
})()
