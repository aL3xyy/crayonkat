// The boxes at the top: router, internet and the game server.
const { test, expect } = require('@playwright/test');

test.beforeEach(async ({ page }) => {
  for (const [path, form] of [['', { on: '1' }], ['/servers', { do: 'add', id: 'cs2-bom2' }], ['/servers', { do: 'pick', id: 'cs2-bom2' }]]) {
    const r = await page.request.post('/admin/connection' + path, { form, maxRedirects: 0 });
    expect(r.status()).toBeLessThan(400);
  }
});
test.afterEach(async ({ page }) => {
  for (const id of ['cs2-bom2', 'cs2-sgp', 'valorant-mumbai']) {
    await page.request.post('/admin/connection/servers', { form: { do: 'remove', id }, maxRedirects: 0 });
  }
});

test('the game server goes off the route and comes back, without leaving the page', async ({ page }) => {
  await page.goto('/admin/connection');
  await page.evaluate(() => { window.stayed = true; });
  const game = page.locator('#game');
  await expect(game).toBeVisible();
  await game.getByRole('button', { name: 'Hide' }).focus();
  await page.keyboard.press('Enter');
  await expect(game).toHaveCount(0);
  await expect(page.locator('#pick-cs2-bom2')).toBeVisible(); // Still in the list.
  const back = page.locator('#vacant').getByRole('button', { name: 'Choose a server' });
  await expect(back).toBeFocused();
  await back.click();
  const menu = page.getByRole('menu');
  await menu.getByRole('menuitemradio', { name: /CS2 Mumbai/ }).click();
  await expect(menu).toBeHidden();
  await expect(game).toBeVisible();
  // A click on its row in the list brings it back too.
  await game.getByRole('button', { name: 'Hide' }).click();
  await expect(game).toHaveCount(0);
  await page.locator('#pick-cs2-bom2').click();
  await expect(game).toBeVisible();
  expect(await page.evaluate(() => window.stayed)).toBe(true);
});

test('the menu changes the server, and one that is added there is shown', async ({ page }) => {
  await page.request.post('/admin/connection/servers', { form: { do: 'add', id: 'cs2-sgp' }, maxRedirects: 0 });
  await page.goto('/admin/connection');
  const button = page.locator('#game').getByRole('button', { name: 'Change server' });
  const menu = page.getByRole('menu');
  await button.click();
  await expect(menu.getByRole('menuitemradio', { name: /CS2 Mumbai/ })).toHaveAttribute('aria-checked', 'true');
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  // It stays open while the numbers behind it change, and another click closes it.
  await page.waitForTimeout(2200);
  await expect(menu).toBeVisible();
  await button.click();
  await expect(menu).toBeHidden();
  await button.focus();
  await page.keyboard.press('Enter');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page.locator('#game-name')).toContainText('CS2 Singapore');
  await expect(button).toBeFocused();
  await expect(page.locator('#route-hide')).toHaveAttribute('aria-label', 'Hide CS2 Singapore');

  await button.click();
  await menu.getByRole('menuitem', { name: 'Add another server' }).click();
  const add = page.getByRole('dialog', { name: 'Add a game server' });
  await add.locator('#add-q').fill('valorant mumbai');
  await page.waitForTimeout(600); // The rows may still move.
  await add.getByRole('button', { name: /Add/ }).first().click();
  await expect(add).toBeHidden();
  await expect(page.locator('#game-name')).toContainText('Valorant Mumbai');
});

test('the bar keeps its button while its menu is open', async ({ page }) => {
  await page.goto('/admin/connection');
  await page.locator('#route-hide').click();
  const button = page.locator('#vacant').getByRole('button', { name: 'Choose a server' });
  await button.focus();
  await page.keyboard.press('Enter');
  await page.waitForTimeout(2200); // The page asks for new numbers twice.
  await expect(button).toHaveAttribute('aria-expanded', 'true');
  await page.keyboard.press('Escape');
  await expect(button).toBeFocused();
  await expect(button).toHaveAttribute('aria-expanded', 'false');
});

test('without a server the empty box adds one', async ({ page }) => {
  await page.request.post('/admin/connection/servers', { form: { do: 'remove', id: 'cs2-bom2' }, maxRedirects: 0 });
  await page.goto('/admin/connection');
  await page.locator('#vacant').getByRole('button', { name: 'Add a server' }).click();
  await expect(page.getByRole('dialog', { name: 'Add a game server' })).toBeVisible();
});

for (const width of [1920, 1400, 1200, 1100, 800, 620, 380]) {
  test(`the buttons fit in the box, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/admin/connection');
    const inside = () => page.evaluate(() => [...document.querySelectorAll('#path .pill, #vacant *')].every((el) => {
      const a = el.getBoundingClientRect(), b = el.closest('.hop,.vacant').getBoundingClientRect();
      return a.left >= b.left && a.right <= b.right + .5 && a.bottom <= b.bottom + .5;
    }));
    expect(await inside()).toBe(true);
    await page.locator('#route-hide').click();
    await expect(page.locator('#vacant')).toBeVisible();
    expect(await inside()).toBe(true);
    // Router and internet have the row for themselves, and the bar is under them.
    const [path, internet, bar] = await Promise.all(['#path', '#internet', '#vacant'].map((id) => page.locator(id).boundingBox()));
    expect(path.x + path.width - internet.x - internet.width).toBeLessThan(20);
    expect(bar.y).toBeGreaterThanOrEqual(internet.y + internet.height);
    expect(bar.width).toBeGreaterThan(path.width - 40);
  });
}

test('only the pulse to the internet gets faster with the traffic', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  let down = 0.2;
  await page.route('**/admin/connection/live', async (route) => {
    const answer = await route.fetch();
    const rows = `<span>Download</span><b data-mbit="${down}">${down} Mbit/s</b><span>Upload</span><b data-mbit="0.1">0.1 Mbit/s</b>`;
    let body = (await answer.text()).replace(/(id="router-speed"[^>]*>)[^]*?<\/div>/, `$1${rows}</div>`);
    // Whatever the network of this machine does, the pulse has to run.
    body = body.replace(/class="hop h-\w+( h-broken)?/g, 'class="hop h-good');
    await route.fulfill({ response: answer, body });
  });
  // A machine that can't ping opens the page without a pulse, until the first
  // live answer.
  await page.route('**/admin/connection', async (route) => {
    const answer = await route.fetch();
    const body = (await answer.text()).replace(/class="hop h-\w+( h-broken)?/g, 'class="hop h-bad h-broken');
    await route.fulfill({ response: answer, body });
  });
  await page.goto('/admin/connection');
  // How far each pulse gets in half a second of the clock, 1 is the normal
  // speed. NaN without a pulse, which is neither slow nor fast, so poll waits.
  const pace = (id) => page.evaluate(async (id) => {
    const a = document.getElementById(id).getAnimations({ subtree: true }).find((a) => a.animationName === 'out');
    if (!a) return NaN;
    const from = a.currentTime, t = performance.now();
    await new Promise((r) => setTimeout(r, 500));
    if (a.currentTime === null) return NaN;
    return (a.currentTime - from) / (performance.now() - t);
  }, id);
  await expect.poll(() => pace('internet')).toBeLessThan(1.3);
  down = 300;
  await expect.poll(() => pace('internet')).toBeGreaterThan(3);
  expect(await pace('game')).toBeLessThan(1.3);
  down = 0.2;
  await expect.poll(() => pace('internet')).toBeLessThan(1.3);
});
