// Moving the pages of the sidebar. The rows are links too, so a drag must not
// open a page and a click still has to.
const { test, expect } = require('@playwright/test');

const usual = ['connection', 'fusion', 'dns', 'status', 'admin', 'alerts'];

async function order(page) {
  return page.locator('.rail-row').evaluateAll((rows) => rows.map((r) => r.dataset.id));
}

// The tabs at the top that can be seen, from left to right.
async function tabs(page) {
  return page.locator('.tab:visible').evaluateAll((all) => all.map((t) => t.dataset.page));
}

function link(page, name) {
  return page.locator('.rail').getByRole('link', { name, exact: true });
}

// Presses on one page and moves to just above another, without letting go.
async function carry(page, name, above) {
  const from = await link(page, name).boundingBox();
  const to = await link(page, above).boundingBox();
  await page.mouse.move(from.x + 60, from.y + from.height / 2);
  await page.mouse.down();
  await page.mouse.move(to.x + 60, to.y + 4, { steps: 12 });
}

// Lets go and waits until the app has saved it.
async function drop(page) {
  const saved = page.waitForResponse((r) => r.url().endsWith('/admin/menu/order'));
  await page.mouse.up();
  expect((await saved).status()).toBe(204);
}

async function reset(page) {
  const r = await page.request.post('/admin/menu/order', { form: { pages: '' } });
  expect(r.status()).toBe(204);
}

test.beforeEach(async ({ page }) => {
  await reset(page);
  await page.goto('/admin');
  expect(await order(page)).toEqual(usual);
});

// The tests share one app, so the next file gets the usual order back.
test.afterEach(async ({ page }) => reset(page));

test('DNS dragged above Connection stays there, and no page opens', async ({ page }) => {
  await carry(page, 'DNS', 'Connection');
  await drop(page);
  const now = ['dns', 'connection', 'fusion', 'status', 'admin', 'alerts'];
  expect(await order(page)).toEqual(now);
  expect(await tabs(page)).toEqual(now); // The tabs follow right away.
  await expect(page).toHaveURL(/\/admin$/);

  await page.reload();
  expect(await order(page)).toEqual(now);
  expect(await tabs(page)).toEqual(now);
});

test('dragging down works too, also with only the icons', async ({ page }) => {
  await page.locator('.rail-fold').click();
  const from = await link(page, 'Connection').boundingBox();
  const to = await link(page, 'Alerts').boundingBox();
  await page.mouse.move(from.x + 20, from.y + 20);
  await page.mouse.down();
  await page.mouse.move(to.x + 20, to.y + 200, { steps: 12 }); // Past the last one.
  await drop(page);

  await page.reload();
  expect(await order(page)).toEqual(['fusion', 'dns', 'status', 'admin', 'alerts', 'connection']);
});

test('a click still opens the page, also right after a drag', async ({ page }) => {
  await carry(page, 'DNS', 'Connection');
  await drop(page);
  await link(page, 'Alerts').click();
  await expect(page).toHaveURL(/\/admin\/alerts$/);
});

test('Escape puts the page back', async ({ page }) => {
  await carry(page, 'DNS', 'Connection');
  await page.keyboard.press('Escape');
  await page.mouse.up();
  expect(await order(page)).toEqual(usual);
  await expect(page).toHaveURL(/\/admin$/);

  await page.reload();
  expect(await order(page)).toEqual(usual);
});

test('Alt and the arrow keys move a page', async ({ page }) => {
  await link(page, 'DNS').focus();
  const saved = page.waitForResponse((r) => r.url().endsWith('/admin/menu/order'));
  await page.keyboard.press('Alt+ArrowUp');
  await saved;
  await expect(link(page, 'DNS')).toBeFocused();
  await expect(page.locator('.rail [role=status]')).toHaveText('DNS is now number 2 of 6.');

  await page.reload();
  expect(await order(page)).toEqual(['connection', 'dns', 'fusion', 'status', 'admin', 'alerts']);
});

test('an order that is not saved goes back', async ({ page }) => {
  await page.route('**/admin/menu/order', (route) => route.fulfill({ status: 500 }));
  await carry(page, 'DNS', 'Connection');
  await page.mouse.up();
  await expect(page.locator('.pin-sorry')).toBeVisible();
  expect(await order(page)).toEqual(usual);
  expect(await tabs(page)).toEqual(usual);
});

test('a page pinned again gets its place from the sidebar', async ({ page }) => {
  const pin = page.getByRole('button', { name: 'DNS in the top bar' });
  for (const want of [usual.filter((id) => id !== 'dns'), usual]) {
    const saved = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/admin/menu'));
    await pin.click();
    await saved;
    await expect.poll(() => tabs(page)).toEqual(want);
  }
  await page.reload();
  expect(await tabs(page)).toEqual(usual);
});

test('the Status page does not reload in the middle of a drag', async ({ page }) => {
  await page.clock.install();
  await page.goto('/');
  await page.evaluate(() => { window.marked = true; });
  const marked = () => page.evaluate(() => window.marked === true);

  await carry(page, 'DNS', 'Connection');
  await page.clock.runFor(31_000); // It reloads every 30 seconds.
  await page.waitForTimeout(500);
  expect(await marked()).toBe(true);
  await drop(page);
  expect(await order(page)).toEqual(['dns', 'connection', 'fusion', 'status', 'admin', 'alerts']);

  const loaded = page.waitForEvent('load'); // Afterwards it reloads again.
  await page.clock.runFor(31_000);
  await loaded;
  expect(await marked()).toBe(false);
});
