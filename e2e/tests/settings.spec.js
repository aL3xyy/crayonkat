// The settings window.
const fs = require('fs');
const path = require('path');
const { test, expect } = require('@playwright/test');

test('the release notes list the versions and fold', async ({ page }) => {
  await page.goto('/admin');
  await page.locator('[popovertarget="settings"]:visible').first().click();
  const pane = page.locator('[data-pane="notes"]');
  test.skip(await pane.locator('details').count() < 2, 'the list starts with v1.0.0');
  await expect(pane).toBeHidden();
  await page.locator('.set-tab', { hasText: 'Release notes' }).click();
  await expect(pane).toBeVisible();
  await expect(page.locator('[data-pane="general"]')).toBeHidden();

  // The newest is open, the others open with a click.
  const versions = pane.locator('details');
  await expect(versions.first().locator('li').first()).toBeVisible();
  await expect(versions.nth(1).locator('li').first()).toBeHidden();
  await versions.nth(1).locator('summary').click();
  await expect(versions.nth(1).locator('li').first()).toBeVisible();

  // A switch in another section loads the window again. What's open stays open.
  await page.locator('.set-tab', { hasText: 'Appearance' }).click();
  const cat = page.getByRole('switch', { name: 'Show the cat' });
  // Off and on again: the other tests use the same app.
  for (const now of ['false', 'true']) {
    const saved = page.waitForResponse((r) => r.url().endsWith('/admin'));
    await cat.click();
    await saved;
    await expect(cat).toHaveAttribute('aria-checked', now);
  }
  await page.locator('.set-tab', { hasText: 'Release notes' }).click();
  await expect(versions.nth(1).locator('li').first()).toBeVisible();
});

test('the common questions open and close, and stay open when a switch is used', async ({ page }) => {
  await page.goto('/admin');
  await page.locator('[popovertarget="settings"]:visible').first().click();
  const pane = page.locator('[data-pane="questions"]');
  await expect(pane).toBeHidden();
  await page.locator('.set-tab', { hasText: 'Questions' }).click();
  await expect(pane).toBeVisible();
  await expect(page.locator('[data-pane="general"]')).toBeHidden();

  const alerts = pane.locator('details', { hasText: 'When does CrayonKat send an alert?' });
  const answer = alerts.locator('p').first();
  await expect(answer).toBeHidden();
  await alerts.locator('summary').click();
  await expect(answer).toBeVisible();
  await expect(answer).toContainText('two failed checks in a row');
  await expect(alerts.locator('p').last()).toContainText('false alarms');

  await page.locator('.set-tab', { hasText: 'Appearance' }).click();
  const cat = page.getByRole('switch', { name: 'Show the cat' });
  for (const now of ['false', 'true']) {
    const saved = page.waitForResponse((r) => r.url().endsWith('/admin'));
    await cat.click();
    await saved;
    await expect(cat).toHaveAttribute('aria-checked', now);
  }
  await page.locator('.set-tab', { hasText: 'Questions' }).click();
  await expect(answer).toBeVisible();
  await alerts.locator('summary').press('Enter');
  await expect(answer).toBeHidden();
});

for (const width of [1400, 700, 380]) {
  test(`every section and every answer fits, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 760 });
    await page.goto('/admin');
    await page.locator('[popovertarget="settings"]:visible').first().click();
    await page.locator('.set-tab', { hasText: 'Questions' }).click();
    await page.evaluate(() => document.querySelectorAll('[data-pane=questions] details').forEach((d) => { d.open = true; }));
    const wide = await page.evaluate(() => [...document.querySelectorAll('.set-nav, .set-main, .set-tab, [data-pane=questions] *')]
      .filter((el) => el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).display !== 'inline').map((el) => el.className || el.tagName));
    expect(wide).toEqual([]);
  });
}

test('behind another program nothing moves, also a loop that starts there', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/admin');
  const seen = await page.evaluate(async () => {
    document.hasFocus = () => false;
    const e = document.createElement('div');
    document.body.append(e);
    const loop = e.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 2000, iterations: Infinity });
    const wait = () => new Promise((r) => setTimeout(r, 500));
    const times = [];
    await wait(); times.push(loop.currentTime); await wait(); times.push(loop.currentTime);
    loop.startTime = 0; // Like the lines on Connection, which are kept in step.
    await wait(); times.push(loop.currentTime); await wait(); times.push(loop.currentTime);
    document.hasFocus = () => true;
    await wait(); times.push(loop.currentTime);
    return times;
  });
  expect(seen[1]).toBe(seen[0]);
  expect(seen[3]).toBe(seen[2]);
  expect(seen[4]).toBeGreaterThan(seen[3]);
});

test('the app window says itself if it is in front, and an outage always pulses', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/admin');
  const moved = await page.evaluate(async () => {
    const e = document.createElement('div');
    e.innerHTML = '<span class="st st-down">Down</span>';
    document.body.append(e);
    const loop = e.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 2000, iterations: Infinity });
    const pulse = e.firstChild.getAnimations()[0];
    const wait = () => new Promise((r) => setTimeout(r, 400));
    const move = async () => { await wait(); const a = [loop.currentTime, pulse.currentTime]; await wait(); return [loop.currentTime !== a[0], pulse.currentTime !== a[1]]; };
    // After a click on the title bar the page has no focus, but it's in front.
    document.hasFocus = () => false;
    window.crayonkatInFront = () => true;
    const front = await move();
    window.crayonkatInFront = () => false;
    return { front, behind: await move() };
  });
  expect(moved).toEqual({ front: [true, true], behind: [false, true] });
});

test('the picture on Net Fusion is not drawn behind another program', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.addInitScript(() => {
    window.drawn = 0;
    const clear = CanvasRenderingContext2D.prototype.clearRect;
    CanvasRenderingContext2D.prototype.clearRect = function (...a) { window.drawn++; return clear.apply(this, a); };
  });
  await page.goto('/admin/fusion');
  test.skip(!(await page.locator('canvas').count()), 'Net Fusion needs Windows');
  const count = (front) => page.evaluate(async (front) => {
    document.hasFocus = () => front;
    await new Promise((r) => setTimeout(r, 200));
    const from = window.drawn;
    await new Promise((r) => setTimeout(r, 1500));
    return window.drawn - from;
  }, front);
  expect(await count(true)).toBeGreaterThan(20);
  expect(await count(false)).toBeLessThanOrEqual(3);
});

// The app's window has no back button, so a page without a menu would be a dead end.
test('in the app window the licenses open in the browser', async ({ page }) => {
  const source = fs.readFileSync(path.join(__dirname, '../../cmd/crayonkat/window_windows.go'), 'utf8');
  const script = source.match(/const windowScript = `([^`]*)`/)[1];
  await page.addInitScript(() => {
    window.opened = [];
    window.crayonkatOpen = (url) => window.opened.push(url);
    window.crayonkatAt = window.crayonkatDark = () => {};
    window.crayonkatActive = async () => true;
    window.crayonkatMinimized = async () => false;
  });
  await page.addInitScript(script);
  await page.goto('/admin');
  await page.locator('[popovertarget="settings"]:visible').first().click();
  await page.locator('.set-tab', { hasText: 'Updates' }).click();
  await page.getByRole('link', { name: 'View the open-source licenses' }).click();
  await expect.poll(() => page.evaluate(() => [location.pathname, ...(window.opened || []).map((u) => new URL(u).pathname)])).toEqual(['/admin', '/licenses']);
});

// The settings are on every page, also while they're closed.
test('something left open in the closed settings does not stop the Status page from refreshing', async ({ page }) => {
  await page.clock.install();
  await page.goto('/');
  await page.evaluate(() => { window.marked = true; });
  await page.evaluate(() => { document.querySelector('#settings details').open = true; });
  await page.clock.runFor(31_000);
  await expect.poll(() => page.evaluate(() => window.marked === true).catch(() => true), { timeout: 4000 }).toBe(false);
});

test('an update that starts with a click holds the refresh back', async ({ page }) => {
  let state = 'downloading';
  await page.route('**/admin/updates/install', (route) => route.fulfill({ json: { state, said: 'Downloading…' } }));
  await page.clock.install();
  await page.goto('/');
  await page.evaluate(() => {
    window.marked = true;
    // The app under test is no release, so it never has this form.
    document.body.insertAdjacentHTML('beforeend', '<form method="post" action="/admin/updates/install" data-install><span data-install-said></span><button id="go">Install</button></form>');
  });
  await page.locator('#go').click();
  await expect(page.locator('[data-install-said]')).toHaveText('Downloading…');
  await page.clock.runFor(35_000);
  await page.waitForTimeout(1000);
  expect(await page.evaluate(() => window.marked)).toBe(true);

  // Once it has failed, the page goes on as usual.
  state = 'failed';
  await page.clock.runFor(31_000);
  await expect.poll(() => page.evaluate(() => window.marked === true).catch(() => true), { timeout: 4000 }).toBe(false);
});

test('a page that lost CrayonKat after an update comes back when it is opened by hand', async ({ page }) => {
  let running = true;
  await page.route('**/admin/updates/install', (route) => (running ? route.fulfill({ json: { state: 'restarting', said: 'Restarting…' } }) : route.abort()));
  await page.clock.install();
  await page.goto('/');
  await page.evaluate(() => {
    window.marked = true;
    document.body.insertAdjacentHTML('beforeend', '<form method="post" action="/admin/updates/install" data-install><span data-install-said></span><button id="go">Install</button></form>');
  });
  await page.locator('#go').click();
  await expect(page.locator('[data-install-said]')).toHaveText('Restarting…');
  running = false;
  await expect.poll(async () => {
    await page.clock.runFor(1000);
    return page.locator('[data-install-said]').textContent();
  }, { timeout: 20_000, intervals: [10] }).toContain('Open it yourself');
  expect(await page.evaluate(() => window.marked)).toBe(true);

  running = true;
  await page.clock.runFor(6000);
  await expect.poll(() => page.evaluate(() => window.marked === true).catch(() => true), { timeout: 4000 }).toBe(false);
});
