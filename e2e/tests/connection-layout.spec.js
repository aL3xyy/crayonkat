// Moving the cards of the Connection page. Every test reloads the page at the
// end: what counts is what the app saved, not only what the page shows.
const { test, expect } = require('@playwright/test');

const usual = ['path', 'map', 'chart', 'servers', 'best', 'played', 'outages'];

// The cards in the order the page has them in the document.
async function order(page) {
  return page.locator('#cards > .part').evaluateAll((parts) => parts.map((p) => p.dataset.part));
}

test.beforeEach(async ({ page }) => {
  // The page starts switched off, and the tests share one app: switch it on
  // and save the usual layout, whatever the last test left behind.
  // (An empty layout is the usual one, see cleanLayout in layout.go.)
  for (const [url, form] of [['/admin/connection', { on: '1' }], ['/admin/connection/layout', { rows: '' }]]) {
    const r = await page.request.post(url, { form, maxRedirects: 0 });
    expect(r.status(), url).toBeLessThan(400);
  }
  await page.goto('/admin/connection');
  expect(await order(page)).toEqual(usual);
});

test('the arrow keys move a card, and it stays there after a reload', async ({ page }) => {
  await page.getByRole('button', { name: 'Move Route', exact: true }).focus();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#say')).toContainText('Route: row 2');

  await page.reload();
  expect(await order(page)).toEqual(['map', 'chart', 'path', 'servers', 'best', 'played', 'outages']);
});

test('a card dragged by its grip above the first one stays first after a reload', async ({ page }) => {
  // Tall enough for every card at once, so the drag needs no scrolling.
  await page.setViewportSize({ width: 1400, height: 2400 });
  const grip = await page.getByRole('button', { name: 'Move Internet outages' }).boundingBox();
  const route = await page.locator('[data-part="path"]').boundingBox();

  // Like a hand would: press the grip, move in steps, let go in the top half of Route.
  await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2);
  await page.mouse.down();
  await page.mouse.move(route.x + route.width / 2, route.y + route.height * 0.25, { steps: 20 });
  await page.mouse.up();

  await page.reload();
  expect((await order(page))[0]).toBe('outages');
});

test('Reset layout brings the usual layout back, also after a reload', async ({ page }) => {
  const reset = page.getByRole('button', { name: 'Reset layout' });
  await expect(reset).toBeDisabled(); // Nothing to reset yet.

  // First a saved layout that isn't the usual one. Without that, the last
  // reload would pass even if nothing got saved at all.
  await page.getByRole('button', { name: 'Move Route', exact: true }).focus();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#say')).toContainText('Route: row 2');
  await expect(reset).toBeEnabled(); // The page's script turns it on right away...
  await page.reload();
  expect(await order(page)).not.toEqual(usual);
  await expect(reset).toBeEnabled(); // ...and the app knows it was moved.

  await reset.click();
  await expect(page.locator('#say')).toContainText('Layout reset');
  await expect(reset).toBeDisabled();

  await page.reload();
  expect(await order(page)).toEqual(usual);
  await expect(reset).toBeDisabled();
});

// Changing the width of the cards.
const part = (page, name) => page.locator(`[data-part="${name}"]`);
const box = async (page, name) => {
  await part(page, name).evaluate((p) => Promise.all(p.getAnimations().map((a) => a.finished.catch(() => {}))));
  const b = await part(page, name).boundingBox();
  return { x: Math.round(b.x), y: Math.round(b.y), width: Math.round(b.width), height: Math.round(b.height), right: Math.round(b.x + b.width), bottom: Math.round(b.y + b.height) };
};
const arranged = async (page, rows) => {
  await page.setViewportSize({ width: 1400, height: 2400 });
  await page.request.post('/admin/connection/layout', { form: { rows }, maxRedirects: 0 });
  await page.reload();
};
// Holds the handle of a card and moves it to x.
async function pullTo(page, name, x, hold) {
  const h = await part(page, name).locator('.part-w').boundingBox();
  await page.mouse.move(h.x + h.width / 2, h.y + h.height / 2);
  await page.mouse.down();
  await page.mouse.move(x, h.y + h.height / 2, { steps: 12 });
  if (!hold) await page.mouse.up();
}
const saved = (page) => page.waitForResponse((r) => r.url().endsWith('/admin/connection/layout'));

test('the edge between two cards moves both, with a limit, and stays after a reload', async ({ page }) => {
  await arranged(page, 'path|chart,servers|played,outages|best');
  const cards = await page.locator('#cards').boundingBox();
  const save = saved(page);
  await pullTo(page, 'chart', cards.x + cards.width * 0.6);
  await (await save).finished();
  await page.reload();
  const chart = await box(page, 'chart'), servers = await box(page, 'servers');
  expect(Math.abs(chart.right + 8 - (cards.x + cards.width * 0.6))).toBeLessThan(3);
  expect(servers.x).toBe(chart.right + 16);
  // The pair below goes along, so there's no hole between them.
  expect((await box(page, 'played')).width).toBe(chart.width);
  expect((await box(page, 'played')).y).toBe(chart.bottom + 16);
  expect((await box(page, 'outages')).y).toBe(servers.bottom + 16);

  // As narrow as it goes, from the other card's side.
  await pullTo(page, 'servers', cards.x + 200, true);
  expect((await box(page, 'chart')).width).toBe(340);
  // Back near the middle it snaps to it.
  await page.mouse.move(cards.x + cards.width / 2 + 6, chart.y + 50, { steps: 5 });
  expect(Math.abs((await box(page, 'chart')).width - (await box(page, 'servers')).width)).toBeLessThan(2);
  await page.keyboard.press('Escape');
  expect((await box(page, 'chart')).width).toBe(chart.width);
  await page.mouse.up();
});

test('a card pulled over the whole row sends the other one below, and makes room again', async ({ page }) => {
  await arranged(page, 'path|chart,servers|played|outages|best');
  const cards = await page.locator('#cards').boundingBox();
  await pullTo(page, 'chart', cards.x + cards.width - 20, true);
  expect((await box(page, 'chart')).width).toBe(Math.round(cards.width));
  expect((await box(page, 'servers')).y).toBe((await box(page, 'chart')).bottom + 16);
  await page.mouse.move(cards.x + cards.width / 2, 400, { steps: 8 }); // Without letting go.
  expect((await box(page, 'servers')).y).toBe((await box(page, 'chart')).y);
  await page.mouse.up();
  // A card that has its row for itself: the next one comes next to it.
  await pullTo(page, 'played', cards.x + cards.width / 2);
  expect((await box(page, 'outages')).x).toBe((await box(page, 'played')).right + 16);
  await page.reload();
  expect((await box(page, 'outages')).x).toBe((await box(page, 'played')).right + 16);
});

test('a card dropped on one of a pair swaps places with it, and nothing gets longer', async ({ page }) => {
  await arranged(page, 'path|chart,servers|played,outages|best');
  const was = { chart: await box(page, 'chart'), outages: await box(page, 'outages'), servers: await box(page, 'servers') };
  const grip = await part(page, 'chart').locator('.part-h').boundingBox();
  const save = saved(page);
  await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2);
  await page.mouse.down();
  await page.mouse.move(was.outages.x + was.outages.width / 2, was.outages.y + was.outages.height / 2, { steps: 25 });
  // The cards it passed made room, so look again where that one is.
  const now = await box(page, 'outages');
  await page.mouse.move(now.x + now.width / 2, now.y + now.height / 2, { steps: 10 });
  await page.mouse.up();
  await (await save).finished();
  await page.reload();
  expect(await order(page)).toEqual(['path', 'outages', 'servers', 'played', 'chart', 'best', 'map']);
  for (const name of ['chart', 'outages', 'servers', 'played']) expect((await box(page, name)).width, name).toBe(was.chart.width);
});

test('the arrow keys change the width too', async ({ page }) => {
  await arranged(page, 'path|chart,servers|played|outages|best');
  const handle = page.getByRole('separator', { name: 'Width of Ping chart' });
  await handle.focus();
  await page.keyboard.press('ArrowRight');
  await expect(handle).toHaveAttribute('aria-valuenow', '55');
  await expect(page.locator('#say')).toContainText('Ping chart: 55% of the row');
  for (let i = 0; i < 12; i++) await page.keyboard.press('ArrowRight');
  await expect(handle).toHaveAttribute('aria-valuenow', '100');
  await expect(handle).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  expect(Number(await handle.getAttribute('aria-valuenow'))).toBeLessThan(80);
});

test('everything in a card fits at its narrowest', async ({ page }) => {
  for (const id of ['cs2-bom2', 'cs2-sgp']) await page.request.post('/admin/connection/servers', { form: { do: 'add', id }, maxRedirects: 0 });
  await page.request.post('/admin/connection/servers', { form: { do: 'pick', id: 'cs2-bom2' }, maxRedirects: 0 });
  for (const rows of ['chart:20,servers|map:20,best|played:20,path|outages', 'servers:20,chart|best:20,map|path:20,played|outages', 'outages:20,path|chart|servers|best|played']) {
    await arranged(page, rows);
    await expect(part(page, 'map')).toBeVisible();
    const bad = await page.evaluate(async () => {
      for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame);
      const out = [];
      for (const p of document.querySelectorAll('.part')) {
        const c = p.getBoundingClientRect();
        for (const el of p.querySelectorAll('*')) {
          const r = el.getBoundingClientRect();
          if (!r.width || !r.height || el.closest('svg,canvas,.part-h,.part-w,.rmap-m,.rmap-s,[popover],[aria-hidden=true]')) continue;
          if (r.right > c.right + 1 || r.left < c.left - 1) out.push(`${p.dataset.part}: ${el.tagName}.${el.className} sticks out`);
        }
      }
      if (document.documentElement.scrollWidth > innerWidth) out.push('the page scrolls sideways');
      return out;
    });
    expect(bad, rows).toEqual([]);
  }
  for (const id of ['cs2-bom2', 'cs2-sgp']) await page.request.post('/admin/connection/servers', { form: { do: 'remove', id }, maxRedirects: 0 });
});

// Two cards that touch would cover each other's text.
const overlaps = (page) => page.evaluate(() => {
  const all = [...document.querySelectorAll('.part')].filter((p) => p.offsetWidth).map((p) => [p.dataset.part, p.getBoundingClientRect()]);
  return all.flatMap(([a, r], i) => all.slice(i + 1).filter(([, q]) => r.left < q.right - 1 && q.left < r.right - 1 && r.top < q.bottom - 1 && q.top < r.bottom - 1).map(([b]) => a + ' and ' + b));
});

test('a hidden card between two pairs does not let them overlap', async ({ page }) => {
  await arranged(page, 'path|chart,servers|map|played,outages|best');
  await expect(part(page, 'map')).toBeHidden();
  const cards = await page.locator('#cards').boundingBox();
  await pullTo(page, 'chart', cards.x + cards.width * 0.65);
  expect((await box(page, 'played')).width).toBe((await box(page, 'chart')).width);
  expect(await overlaps(page)).toEqual([]);
  // Also if both splits were saved that way before.
  await arranged(page, 'path|chart:65,servers|map|played,outages|best');
  expect(await overlaps(page)).toEqual([]);
});

test('a card whose neighbour is hidden changes its width and pulls no other card in', async ({ page }) => {
  await arranged(page, 'path|chart,servers|map,best|played,outages');
  await expect(part(page, 'map')).toBeHidden();
  await expect(page.locator('#best')).not.toBeEmpty();
  const before = await order(page), best = await box(page, 'best'), handle = part(page, 'best').locator('.part-w');
  const grow = (await part(page, 'best').getAttribute('data-edge')) === 'right' ? 'ArrowRight' : 'ArrowLeft';
  await handle.focus();
  await page.keyboard.press(grow);
  expect(await order(page)).toEqual(before);
  expect((await box(page, 'best')).width).toBeGreaterThan(best.width + 20);
  expect(await overlaps(page)).toEqual([]);
});

test('the narrowest width stays after a reload on a large screen too', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ck-layout', 'wide'));
  await page.request.post('/admin/connection/layout', { form: { rows: 'path|chart,servers|played,outages|best', wide: '1' }, maxRedirects: 0 });
  await page.setViewportSize({ width: 2560, height: 1400 });
  await page.reload();
  const cards = await page.locator('#cards').boundingBox();
  expect(cards.width).toBeGreaterThan(1720);
  const save = saved(page);
  await pullTo(page, 'chart', cards.x + 100);
  await (await save).finished();
  await page.reload();
  expect((await box(page, 'chart')).width).toBeLessThanOrEqual(342);
  await page.request.post('/admin/connection/layout', { form: { rows: '', wide: '1' }, maxRedirects: 0 });
});

test('fast arrow presses count in full, also during the animation', async ({ page }) => {
  await arranged(page, 'path|chart,servers|played|outages|best');
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const handle = page.getByRole('separator', { name: 'Width of Ping chart' });
  await handle.focus();
  await page.evaluate(() => {
    for (let i = 0; i < 3; i++) document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
  });
  await expect(handle).toHaveAttribute('aria-valuenow', '65');
});

test('a card next to a hidden one stays on its side when it gets narrower', async ({ page }) => {
  await arranged(page, 'path|chart,servers|map,best|played,outages');
  // The list gets so long when it's narrow that its column is the taller one.
  await page.addStyleTag({ content: '[data-part=chart]>.card{min-height:600px}@container (max-width:480px){[data-part=servers]>.card{min-height:800px}}' });
  await expect(page.locator('#best')).not.toBeEmpty();
  await expect(part(page, 'best')).toHaveAttribute('data-edge', 'left'); // The shorter column, on the right.
  const cards = await page.locator('#cards').boundingBox(), before = await box(page, 'best');
  const save = saved(page);
  await pullTo(page, 'best', cards.x + cards.width * 0.65);
  const after = await box(page, 'best');
  expect(after.width).toBeLessThan(before.width - 50);
  expect(after.right).toBe(before.right);
  await (await save).finished();
  await page.reload();
  await expect(page.locator('#best')).not.toBeEmpty();
  expect((await box(page, 'best')).right).toBe(before.right);
  expect((await box(page, 'best')).width).toBe(after.width);
});
