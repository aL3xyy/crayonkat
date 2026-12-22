// Moving the cards of the Connection page. Every test reloads the page at the
// end: what counts is what the app saved, not only what the page shows.
const { test, expect } = require('@playwright/test');

const usual = ['path', 'chart', 'servers', 'way', 'best', 'played', 'outages'];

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
  await page.getByRole('button', { name: 'Move Route' }).focus();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#say')).toContainText('Route: row 2');

  await page.reload();
  expect(await order(page)).toEqual(['chart', 'path', 'servers', 'way', 'best', 'played', 'outages']);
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
  await page.getByRole('button', { name: 'Move Route' }).focus();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('#say')).toContainText('Route: row 2');
  await expect(reset).toBeEnabled(); // The page's script turns it on right away...
  await page.reload();
  expect(await order(page)).not.toEqual(usual);
  await expect(reset).toBeEnabled(); // ...and the app knows it was moved.

  await reset.click();
  await expect(page.locator('#say')).toContainText('Back to the usual layout');
  await expect(reset).toBeDisabled();

  await page.reload();
  expect(await order(page)).toEqual(usual);
  await expect(reset).toBeDisabled();
});
