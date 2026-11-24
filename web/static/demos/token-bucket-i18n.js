(() => {
  const translations = new Map([
    ['Token bucket', '令牌桶'],
    ['Fig 1', '图 1'],
    ['Click: request · hold: burst · ↑↓ refill', '点击：发送请求 · 长按：连续请求 · ↑↓ 调整补充速率'],
    ['8 TOKENS', '8 个令牌'],
    ['Steel balls: one ball is one token', '钢球：每个钢球代表一个令牌'],
    ['Escapement: each request lets one ball pass', '擒纵机构：每个请求放行一个钢球'],
    ["Trough: holds 8, the bucket's capacity", '槽道：容纳 8 个钢球，即令牌桶的容量'],
    ['The disc drops one ball every 1/r seconds (the knob on the hopper sets r: 0.5, 1, 2 or 3 per second). The trough holds 8, so a quiet stretch fills it and every later ball rolls off into the overflow tray: tokens never pile up past the capacity. Each request rocks the two-pin gate: if a ball is waiting, exactly one passes and the request goes through; if the trough is empty, nothing comes and the flag pops up. So a burst of up to 8 requests passes at once, and after that requests pass only as fast as balls arrive, r per second.', '圆盘每隔 1/r 秒落下一个钢球（料斗上的旋钮将 r 设为每秒 0.5、1、2 或 3 个）。槽道最多容纳 8 个钢球；空闲时槽道会填满，此后落下的钢球滚入溢出托盘，因此令牌数不会超过容量。每个请求都会拨动双销闸门：如果有钢球等待，恰好放行一个，请求通过；如果槽道为空，就没有钢球通过，标志随之弹起。因此，最多 8 个突发请求可以立即通过，之后请求只能按钢球到达的速率（每秒 r 个）通过。']
  ]);
  const attributes = new Map([
    ['Token bucket bench. Press Space or Enter to send a request, hold to send a burst, arrow keys change the refill rate.', '令牌桶演示台。按空格或回车发送请求，长按连续发送，方向键调整补充速率。'],
    ['A token bucket drawn as a ball-feed bench, with a tally counter for passed and refused requests. A turning pocket disc under a hopper drops one steel ball every 1/r seconds into an inclined trough that holds eight. When the trough is full, the new ball lands on the last one and rolls off into an overflow tray. A push button fires a rocker with two pins at the low end of the trough: each request lets exactly one ball through into the spent tray, or, if the trough is empty, nothing comes and a flag pops up.', '令牌桶以钢球送料台表示，计数器记录通过和拒绝的请求。料斗下方的转盘每隔 1/r 秒向最多容纳八个钢球的斜槽投放一个钢球。槽满后，新球滚入溢出托盘。按钮驱动槽道末端的双销闸门：每个请求恰好放行一个钢球；槽道为空时没有钢球通过，标志弹起。']
  ]);
  const nodes = [];
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  while (walker.nextNode()) {
    const node = walker.currentNode;
    if (node.parentElement.closest('script,style')) continue;
    if (translations.has(node.nodeValue)) nodes.push([node, node.nodeValue]);
  }
  const attrs = [...document.querySelectorAll('[aria-label]')].map(node => [node, node.getAttribute('aria-label')]).filter(([, value]) => attributes.has(value));
  const readout = document.querySelector('[data-readout]');
  const live = document.querySelector('[data-live]');
  let chinese = false;
  const originals = new WeakMap();
  function translatedDynamic(value) {
    return value.replace(/^tokens (\d+)\/(\d+) · refill ([\d.]+)\/s(?: · passed (\d+) · refused (\d+))?$/, (_, n, cap, rate, passed, refused) => `令牌 ${n}/${cap} · 补充 ${rate}/秒${passed === undefined ? '' : ` · 通过 ${passed} · 拒绝 ${refused}`}`)
      .replace(/^refill ([\d.]+) per second$/, '每秒补充 $1 个令牌')
      .replace(/^(\d+) of (\d+) tokens, refill ([\d.]+) per second$/, '令牌 $1/$2，每秒补充 $3 个')
      .replace(/^passed$/, '通过').replace(/^refused, the bucket is empty$/, '已拒绝，令牌桶为空');
  }
  function updateDynamic(node) {
    if (!node) return;
    const current = node.textContent;
    const previous = originals.get(node);
    if (!previous || current !== previous.rendered) originals.set(node, { original: current, rendered: current });
    const state = originals.get(node);
    const rendered = chinese ? translatedDynamic(state.original) : state.original;
    state.rendered = rendered;
    if (current !== rendered) node.textContent = rendered;
  }
  for (const node of [readout, live]) if (node) new MutationObserver(() => updateDynamic(node)).observe(node, { childList: true, characterData: true, subtree: true });
  function updateLanguage() {
    let lang = document.documentElement.lang;
    try { if (window.parent !== window) lang = window.parent.document.documentElement.lang; } catch {}
    chinese = lang.toLowerCase().startsWith('zh');
    document.documentElement.lang = chinese ? 'zh-cn' : 'en';
    document.title = chinese ? '令牌桶' : 'Token bucket';
    for (const [node, original] of nodes) node.nodeValue = chinese ? translations.get(original) : original;
    for (const [node, original] of attrs) node.setAttribute('aria-label', chinese ? attributes.get(original) : original);
    updateDynamic(readout);
    updateDynamic(live);
  }
  try { if (window.parent !== window) new MutationObserver(updateLanguage).observe(window.parent.document.documentElement, { attributes: true, attributeFilter: ['lang'] }); } catch {}
  updateLanguage();
})();
