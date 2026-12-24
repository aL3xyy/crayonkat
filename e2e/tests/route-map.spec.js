// The map with the way to the game server.
const { test, expect } = require('@playwright/test');
const path = require('path');
const { DatabaseSync } = require('node:sqlite');
const { folder } = require('../app.js');

const post = (page, path, form) => page.request.post('/admin/connection' + path, { form, maxRedirects: 0 });
const colombo = { lat: 6.93, lon: 79.85 };

test.beforeEach(async ({ page }) => {
  for (const [path, form] of [['', { on: '1' }], ['/layout', { rows: '' }], ['/place', { lat: '', lon: '' }], ['/servers', { do: 'add', id: 'cs2-sgp' }], ['/servers', { do: 'add', id: 'cs2-bom2' }], ['/servers', { do: 'pick', id: 'cs2-bom2' }]]) {
    expect((await post(page, path, form)).status(), path).toBeLessThan(400);
  }
  await nowhere(page);
  // The page checks a new server by itself. Here that would only send pings.
  await page.route('**/admin/connection/way', (route) => route.fulfill({ status: 409, body: 'Another test is running.' }));
});
test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: 'ignoreErrors' });
  for (const id of ['cs2-bom2', 'cs2-sgp']) await post(page, '/servers', { do: 'remove', id });
  await post(page, '/place', { lat: '', lon: '' });
});

// Where the tests run, nobody knows. So the app doesn't either, unless a test says it.
const nowhere = (page) => withWay(page, (data) => (data.guess || data.looking ? { here: null, guess: '', looking: false } : {}));

// Real routes differ on every computer, so these tests bring their own.
async function withWay(page, change) {
  await page.route(/\/admin\/connection(\/live)?$/, async (route) => {
    if (route.request().method() !== 'GET') return route.continue();
    const response = await route.fetch();
    const body = (await response.text()).replace(/(<script type="application\/json" id="map-data"[^>]*>)([\s\S]*?)(<\/script>)/, (_, open, json, close) => { const data = JSON.parse(json); return open + JSON.stringify(Object.assign(data, typeof change === 'function' ? change(data) : change)) + close; });
    return route.fulfill({ response, body });
  });
}
const detour = {
  here: colombo, guess: '', looking: false, ping: 138, other: 64, checked: true,
  steps: [
    { stage: 0, info: { title: 'Your router', level: '', why: ['It has a private address.'], network: '', name: '', address: '192.168.1.1', ping: '1.0 ms' } },
    { stage: 1, silent: true, info: { title: 'No response', level: '', why: ['This router did not respond.'], network: '', name: '', address: '', ping: '' } },
    { stage: 2, at: { lat: 1.29, lon: 103.86 }, city: 'Singapore', level: 'Medium', nets: 'Example Net, Other Net', info: { title: 'Singapore', level: 'Medium', why: ['The name of the router contains the city Singapore.', 'Your ping of 50 ms leaves enough time.'], network: 'Example Net (AS64500)', name: 'sgw.example.com', address: '203.0.113.1', ping: '50 ms', pings: [{ city: 'Singapore', ping: '1.5 ms', width: 2 }, { city: 'Delhi', ping: '77 ms', width: 100 }] } },
    { stage: 2, same: 'stop', info: { title: 'Singapore', level: 'Low', why: ['x'], network: 'Other Net', name: '', address: '203.0.113.9', ping: '51 ms', checking: true } },
    { stage: 2, info: { title: 'Location unknown', level: '', why: ['No source knows where this router is.'], network: '', name: '<b>x', address: '203.0.113.2', ping: '60 ms' } },
    { stage: 2, silent: true, info: { title: 'No response', level: '', why: ['This router did not respond.'], network: '', name: '', address: '', ping: '' } },
    { stage: 2, same: 'goal', info: { title: 'Mumbai, India', level: 'High', why: ['x'], network: '', name: '', address: '203.0.113.3', ping: '130 ms' } },
  ],
};
const width = (page) => page.locator('#map-m svg').evaluate((s) => s.viewBox.baseVal.width);
const spot = (page, css) => page.locator(css).evaluate((e) => { const r = e.getBoundingClientRect(); return { x: r.x + r.width / 2, y: r.y + r.height / 2 }; });

test('a click on the map sets the place, it stays after a reload and can be removed', async ({ page }) => {
  await page.goto('/admin/connection');
  await expect(page.getByText('Where are you?')).toBeVisible();
  await expect(page.locator('.rmap-pin.you>i')).toBeHidden();
  await expect(page.locator('#map-land')).toHaveAttribute('d', /^M/);
  // Dragging moves the map and sets nothing.
  await page.locator('#map-m').scrollIntoViewIfNeeded();
  const map = await page.locator('#map-m').boundingBox();
  await page.mouse.move(map.x + map.width * 0.6, map.y + map.height / 2);
  await page.mouse.down();
  await page.mouse.move(map.x + map.width * 0.65, map.y + map.height * 0.55, { steps: 5 });
  await page.mouse.up();
  await expect(page.getByText('Where are you?')).toBeVisible();

  const x = map.x + map.width * 0.7, y = map.y + map.height * 0.6;
  await page.mouse.click(x, y);
  await expect(page.getByText('Where are you?')).toBeHidden();
  await expect(page.locator('.rmap-pin.you>i')).toBeVisible();
  await page.reload();
  await expect(page.locator('.rmap-pin.you>i')).toBeVisible();
  await expect(page.locator('#map-line')).toHaveClass(/open/); // Nobody checked the way yet.

  await page.getByRole('button', { name: 'Your location' }).click();
  await page.getByRole('button', { name: 'Find it automatically' }).click();
  await expect(page.locator('.rmap-pin.you>i')).toBeHidden();
  await expect(page.getByText('Where are you?')).toBeVisible();
  // Without an answer, the map still says what's missing.
  await page.getByRole('button', { name: 'Not now' }).click();
  await page.getByRole('button', { name: 'Set your location to see your route' }).click();
  await expect(page.getByText('Where are you?')).toBeVisible();
});

test('the location is found by itself, and a click corrects it', async ({ page }) => {
  await withWay(page, (data) => (data.guess || !data.here ? { here: colombo, guess: 'Colombo', looking: false } : {}));
  await page.goto('/admin/connection');
  await expect(page.locator('.rmap-pin.you')).toHaveText('You, near Colombo');
  await expect(page.locator('#map-set')).toBeHidden(); // It asks for nothing.
  await page.getByRole('button', { name: 'Your location' }).click();
  await expect(page.getByText('You are near Colombo')).toBeVisible();
  await page.locator('#map-m').scrollIntoViewIfNeeded();
  const you = await spot(page, '.rmap-pin.you>i');
  await page.mouse.click(you.x + 40, you.y);
  await expect(page.locator('.rmap-pin.you')).toHaveText('You');
});

test('the place is where the click was', async ({ page }) => {
  await post(page, '/place', { lat: colombo.lat, lon: colombo.lon });
  await page.goto('/admin/connection');
  await page.locator('#map-m').scrollIntoViewIfNeeded();
  await page.getByRole('button', { name: 'Your location' }).click();
  const you = await spot(page, '.rmap-pin.you>i');
  await page.mouse.click(you.x, you.y);
  await expect(page.locator('#map-set')).toBeHidden();
  await page.reload();
  const { here } = await page.locator('#map-data').evaluate((e) => JSON.parse(e.textContent));
  expect(Math.abs(here.lat - colombo.lat)).toBeLessThan(0.2);
  expect(Math.abs(here.lon - colombo.lon)).toBeLessThan(0.2);
});

test('the keyboard can set the place too', async ({ page }) => {
  await page.goto('/admin/connection');
  await page.locator('#map-m').focus();
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('Enter');
  await expect(page.locator('.rmap-pin.you>i')).toBeVisible();
});

test('another server is picked on the map and in the row above it', async ({ page }) => {
  await post(page, '/place', { lat: colombo.lat, lon: colombo.lon });
  await page.goto('/admin/connection');
  await page.evaluate(() => { window.stayed = true; });
  await page.locator('#map-pick-cs2-sgp').click();
  await expect(page.locator('#map-pick-cs2-sgp')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('#map-on')).toContainText('Singapore');
  // Mumbai is outside of the view now. The keyboard brings it in.
  const mumbai = page.locator('.rmap').getByRole('button', { name: 'Show Mumbai' });
  await page.locator('#map-m').focus();
  await page.keyboard.press('Tab');
  await expect(mumbai).toBeFocused();
  const map = await page.locator('#map-m').boundingBox(), pin = await mumbai.boundingBox();
  expect(pin.x > map.x && pin.x + pin.width < map.x + map.width && pin.y > map.y && pin.y + pin.height < map.y + map.height).toBe(true);
  await page.keyboard.press('Enter');
  await expect(page.locator('#map-on')).toContainText('Mumbai');
  expect(await page.evaluate(() => window.stayed)).toBe(true);
});

test('zooming: buttons, keys, Ctrl and the wheel, and back to the whole route', async ({ page }) => {
  await withWay(page, detour);
  await page.goto('/admin/connection');
  await expect(page.locator('.rmap-pin.via')).toContainText('Singapore');
  await expect(page.locator('.rmap-pin.via')).toContainText('Example Net, Other Net');
  await expect(page.locator('.rmap-step')).toHaveCount(4);
  await expect(page.locator('.rmap-pin.tag')).toHaveText('Faster server 64 ms');
  const whole = await width(page);
  await page.getByRole('button', { name: 'Zoom in' }).click();
  const closer = await width(page);
  expect(closer).toBeLessThan(whole);
  await page.waitForTimeout(1500); // New numbers must not move the map.
  expect(await width(page)).toBe(closer);
  await page.locator('#map-m').focus();
  await page.keyboard.press('-');
  expect(await width(page)).toBeGreaterThan(closer);
  await page.getByRole('button', { name: 'Whole route' }).click();
  expect(await width(page)).toBeCloseTo(whole, 3);

  // What's under the mouse stays there.
  await page.locator('.rmap-pin.via').scrollIntoViewIfNeeded();
  const before = await spot(page, '.rmap-pin.via>i');
  await page.mouse.move(before.x, before.y);
  await page.keyboard.down('Control');
  await page.mouse.wheel(0, -200);
  await page.keyboard.up('Control');
  await expect.poll(() => width(page)).toBeLessThan(whole);
  const after = await spot(page, '.rmap-pin.via>i');
  expect(Math.hypot(after.x - before.x, after.y - before.y)).toBeLessThan(2);

  await page.getByRole('button', { name: 'Server region' }).click();
  await expect.poll(() => width(page)).toBeLessThan(120);
});

test('a dot says where it is, how sure that is and why', async ({ page }) => {
  await withWay(page, detour);
  await page.goto('/admin/connection');
  const box = page.locator('#map-hop'), stop = page.locator('.rmap-pin.via');
  await expect(box).toBeHidden();
  await expect(stop).toHaveClass(/est/); // Only one source, so it doesn't look confirmed.
  await stop.click();
  await expect(box).toBeVisible();
  for (const text of ['Step 3', 'Singapore', 'Medium', 'contains the city Singapore', 'Example Net (AS64500)', '203.0.113.1', '50 ms', 'Pinged from other cities', 'Delhi', '77 ms']) await expect(box).toContainText(text);
  // Two routers in one city are one stop, and each one can be opened.
  await box.getByRole('button', { name: '203.0.113.9' }).click();
  await expect(box).toContainText('Step 4');
  await expect(box).toContainText('Other Net');
  await expect(box).toContainText('Pinging this router from other cities'); // Still running.
  await expect(box).not.toContainText('Delhi');
  await page.waitForTimeout(1300); // New numbers leave it open.
  await expect(box).toBeVisible();
  await page.locator('.rmap-step').nth(2).click();
  await expect(box).toContainText('Location unknown');
  await expect(box).toContainText('<b>x'); // Whoever runs a router chooses its name.
  await page.locator('.rmap-step.none').first().click();
  await expect(box).toContainText('did not respond');
  await expect(box).not.toContainText('IP address');
  await page.keyboard.press('Escape');
  await expect(box).toBeHidden();
  await page.getByRole('button', { name: 'Routers in Mumbai' }).click();
  await expect(box).toContainText('203.0.113.3');
  await stop.click();
  await box.getByRole('button', { name: 'Close' }).click();
  await expect(box).toBeHidden();
});

test('the lights only move with animations on', async ({ page }) => {
  await withWay(page, detour);
  await page.goto('/admin/connection');
  await page.locator('.rmap').scrollIntoViewIfNeeded();
  await page.waitForTimeout(500);
  await expect(page.locator('.rmap-dot:not([hidden])')).toHaveCount(0);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await expect.poll(() => page.locator('.rmap-dot:not([hidden])').count()).toBeGreaterThan(0);
  // The ring at the server, once a light gets there.
  await expect.poll(() => page.locator('.rmap-pin>u').evaluateAll((all) => all.some((u) => u.style.opacity !== ''))).toBe(true);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(page.locator('.rmap-dot:not([hidden])')).toHaveCount(0);
  await expect.poll(() => page.locator('.rmap-pin>u').evaluateAll((all) => all.some((u) => u.style.opacity !== ''))).toBe(false);
});

test('a way over the Pacific takes the short side of the map', async ({ page }) => {
  await withWay(page, Object.assign({}, detour, { here: { lat: 35.7, lon: 139.7 }, other: 0, steps: [], to: 'x', servers: [{ id: 'x', city: 'Los Angeles', lat: 34, lon: -118.2 }] }));
  await page.goto('/admin/connection');
  const you = await spot(page, '.rmap-pin.you>i'), goal = await spot(page, '.rmap-pin:not(.you):not(.small):not(.tag)>i');
  expect(goal.x).toBeGreaterThan(you.x); // From Tokyo to the right.
});

test('the longest way still fits on the map', async ({ page }) => {
  await withWay(page, Object.assign({}, detour, { other: 0, steps: [], to: 'x', servers: [{ id: 'x', city: 'N. California', lat: 37.4, lon: -122 }] }));
  await page.goto('/admin/connection');
  const map = await page.locator('#map-m').boundingBox(), panel = await page.locator('#map-p').boundingBox();
  for (const pin of ['.rmap-pin.you>i', '.rmap-pin:not(.you):not(.small):not(.tag)>i']) {
    const at = await spot(page, pin);
    expect(at.x, pin).toBeGreaterThan(panel.x + panel.width);
    expect(at.x, pin).toBeLessThan(map.x + map.width);
  }
});

test('the map is gone without a game server and comes back with one', async ({ page }) => {
  await page.goto('/admin/connection');
  for (const id of ['cs2-bom2', 'cs2-sgp']) await post(page, '/servers', { do: 'remove', id });
  await expect(page.locator('[data-part="map"]')).toBeHidden();
  await post(page, '/servers', { do: 'add', id: 'cs2-sgp' });
  await expect(page.locator('#map-on')).toContainText('Singapore');
  await expect(page.locator('#map-m svg')).toHaveAttribute('viewBox', /./);
  await expect(page.locator('#map-land')).toHaveAttribute('d', /^M/);
});

test('nothing sticks out in a small window', async ({ page }) => {
  await withWay(page, detour);
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto('/admin/connection');
  await expect(page.locator('#map-m')).toBeVisible();
  expect(await page.locator('.rmap').evaluate((card) => {
    const edge = card.getBoundingClientRect().right + 1;
    return [...card.querySelectorAll(':not(svg *,.rmap-m *,.rmap-s *)')].filter((e) => e.getBoundingClientRect().right > edge).map((e) => e.id || e.className);
  })).toEqual([]);
  await page.locator('.rmap-pin.via').click();
  await expect(page.locator('#map-hop')).toBeVisible();
  const hop = await page.locator('#map-hop').boundingBox();
  expect(hop.x >= 0 && hop.x + hop.width <= 390).toBe(true);
  await page.keyboard.press('Escape');
  const panel = await page.locator('#map-p').boundingBox(), map = await page.locator('#map-m').boundingBox();
  expect(panel.y + panel.height).toBeLessThanOrEqual(map.y + 1); // Above the map, not on it.
});

test('a server that was never checked is checked without a click, and the button still works', async ({ page }) => {
  const asked = [];
  await page.route('**/admin/connection/way', (route) => { asked.push(route.request().postData()); return route.fulfill({ status: 409, body: 'Another test is running.' }); });
  await page.goto('/admin/connection');
  await expect.poll(() => asked).toEqual(['id=cs2-bom2&auto=1']);
  await page.waitForTimeout(2500);
  expect(asked.length).toBe(1); // Not every second.
  await expect(page.locator('#say')).not.toHaveClass(/show/); // Nobody asked for it, so it doesn't complain.
  await page.getByRole('button', { name: 'Check route' }).click();
  await expect.poll(() => asked).toEqual(['id=cs2-bom2&auto=1', 'id=cs2-bom2']);
  await page.locator('#map-pick-cs2-sgp').click();
  await expect.poll(() => asked[2]).toBe('id=cs2-sgp&auto=1');
});

test('during a game the page leaves the check to CrayonKat', async ({ page }) => {
  const asked = [];
  await page.route('**/admin/connection/way', (route) => { asked.push(1); return route.fulfill({ status: 409, body: '' }); });
  await withWay(page, { playing: true });
  await page.goto('/admin/connection');
  await page.waitForTimeout(2500);
  expect(asked).toEqual([]);
});

test('arrows reach the servers that do not fit', async ({ page }) => {
  const more = ['cs2-dxb', 'cs2-fra', 'cs2-hkg', 'cs2-tyo'];
  for (const id of more) expect((await post(page, '/servers', { do: 'add', id })).status(), id).toBeLessThan(400);
  await post(page, '/servers', { do: 'pick', id: 'cs2-bom2' });
  await page.setViewportSize({ width: 600, height: 900 });
  await page.goto('/admin/connection');
  const next = page.getByRole('button', { name: 'Show more servers' }), back = page.getByRole('button', { name: 'Show previous servers' });
  const row = page.locator('#map-servers'), last = page.locator('#map-servers button').last();
  const covered = () => last.evaluate((b) => { const r = b.getBoundingClientRect(), hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2); return !hit || !b.contains(hit); });
  await row.evaluate((e) => { e.scrollLeft = 0; });
  await expect(back).toBeHidden();
  await expect(next).toBeVisible();
  await next.scrollIntoViewIfNeeded();
  expect(await covered()).toBe(true);
  for (let i = 0; i < 6 && await next.isVisible(); i++) { await next.click(); await page.waitForTimeout(100); }
  await expect(next).toBeHidden();
  await expect(back).toBeVisible();
  expect(await covered()).toBe(false);
  await page.waitForTimeout(1300); // New numbers don't move it back.
  await expect(next).toBeHidden();
  const id = await last.getAttribute('value');
  await last.click();
  await expect(page.locator('#map-pick-' + id)).toHaveAttribute('aria-pressed', 'true');
  // With room for all of them there's nothing to scroll.
  for (const id of more) await post(page, '/servers', { do: 'remove', id });
  await page.setViewportSize({ width: 1400, height: 900 });
  await expect(next).toBeHidden();
  await expect(back).toBeHidden();
});

test('the last detours open, go on the map and leave it again', async ({ page }) => {
  // Only private addresses, so nobody is asked about them.
  const route = [{ address: '192.168.1.1', ping: 1e6 }, {}, { address: '10.0.0.1', ping: 9e6 }];
  const db = new DatabaseSync(path.join(__dirname, '..', folder, 'crayonkat.db'), { timeout: 5000 });
  const now = Math.floor(Date.now() / 1000);
  const add = db.prepare("INSERT INTO net_games (started_at, ended_at, state, game, server, link, sent, lost, avg_us, worst_us, jitter_us, spikes, causes, detour) VALUES (?, ?, 'over', 'CS2', 'cs2-dxb', '', 0, 0, 0, 0, 0, 0, '', ?)");
  try {
    add.run(now - 7200, now - 7000, JSON.stringify({ ping: 138e6, near_ping: 64e6, routers: route }));
    add.run(now - 9200, now - 9000, JSON.stringify({ ping: 139e6, near_ping: 64e6 }));
    await post(page, '/place', { lat: colombo.lat, lon: colombo.lon });
    await expect.poll(async () => { await page.goto('/admin/connection'); return page.locator('.past').count(); }, { timeout: 15000 }).toBe(2);
    const first = page.locator('.past').first();
    await expect(first).toContainText('CS2 Dubai');
    await expect(first.locator('.flag').first()).toHaveJSProperty('complete', true);
    expect(await first.locator('.flag').first().evaluate((i) => i.naturalWidth)).toBeGreaterThan(0);
    await first.locator('summary').click();
    // Only the arrow turns, not the logo of the game.
    expect(await first.locator('summary>svg').first().evaluate((l) => getComputedStyle(l).transform)).toBe('none');
    await first.getByRole('button', { name: 'Show on map' }).click();
    const box = page.locator('#map-was');
    await expect(box).toBeVisible();
    await expect(box).toContainText('CS2 Dubai');
    await expect(box).toContainText('74 ms faster');
    await expect(page.locator('#map-p')).toBeHidden();
    await expect(page.locator('.rmap-pin.tag')).toHaveText('Faster server 64 ms');
    // More can get known about it while it's on the map.
    await first.evaluate((d) => {
      const s = d.querySelector('script'), data = JSON.parse(s.textContent);
      data.steps[2].info.title = 'Found';
      s.textContent = JSON.stringify(data);
      d.querySelector('p').textContent = 'Now it is known.';
    });
    await expect(box).toContainText('Now it is known.');
    await page.waitForTimeout(1300); // New numbers of now stay out of it, and it stays open.
    await expect(box).toBeVisible();
    await expect(first).toHaveAttribute('open', '');
    await page.getByRole('button', { name: 'Back to current route' }).click();
    await expect(box).toBeHidden();
    await expect(page.locator('#map-p')).toBeVisible();
    await expect(page.locator('.rmap-pin.tag')).toBeHidden();
    // Another server leaves it too.
    await first.getByRole('button', { name: 'Show on map' }).click();
    await page.locator('#map-pick-cs2-sgp').click();
    await expect(box).toBeHidden();
    await expect(page.locator('#map-on')).toContainText('Singapore');
    // From a version that only saved the pings.
    await page.locator('.past').nth(1).locator('summary').click();
    await expect(page.locator('.past').nth(1)).toContainText('only the pings are known');
    await page.setViewportSize({ width: 390, height: 800 });
    expect(await page.locator('#map-past').evaluate((l) => { const edge = l.getBoundingClientRect().right + 1; return [...l.querySelectorAll('*')].filter((e) => e.getBoundingClientRect().right > edge).map((e) => e.className || e.tagName); })).toEqual([]);
  } finally {
    db.exec('DELETE FROM net_games');
    db.close();
  }
});

test('without a location a step still says what is missing', async ({ page }) => {
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await withWay(page, Object.assign({}, detour, { here: null }));
  await page.goto('/admin/connection');
  await page.getByRole('button', { name: 'Not now' }).click();
  // The table is of the real route, which nobody checked here. So this brings its own button.
  await page.locator('.rmap').evaluate((r) => { const b = document.createElement('button'); b.dataset.step = 4; b.id = 'own'; r.append(b); b.click(); });
  await expect(page.locator('#map-hop')).toContainText('Location unknown');
  await expect(page.locator('#map-hop')).toContainText('No source knows');
  await expect(page.locator('#map-hop')).not.toContainText('Also here');
  expect(errors).toEqual([]);
});
