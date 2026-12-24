// Standard and Wide, the two layouts of every page. Standard is one column in
// the middle, Wide uses the room of a big window.
const { test, expect } = require('@playwright/test');

const big = { width: 1920, height: 1000 };
const names = ['Alpha', 'Bravo', 'Charlie', 'Delta', 'Echo', 'Foxtrot'];
const pages = ['/', '/m/Alpha', '/admin', '/admin/connection', '/admin/fusion', '/admin/dns', '/admin/alerts'];

const button = (page) => page.getByRole('button', { name: 'Wide layout' });
const width = (page) => page.locator('main').evaluate((m) => Math.round(m.getBoundingClientRect().width));
const box = (page, css) => page.locator(css).first().boundingBox();

async function wide(page) {
  await page.addInitScript(() => {
    if (!localStorage.getItem('ck-layout')) localStorage.setItem('ck-layout', 'wide');
  });
}

async function post(page, url, form) {
  const r = await page.request.post(url, { form, maxRedirects: 0 });
  expect(r.status(), url).toBeLessThan(400);
}

test.beforeAll(async ({ browser }) => {
  const page = await browser.newPage();
  for (const name of names.toReversed()) { // A new one goes on top.
    // Port 1 of this computer: refused right away, and nobody else is asked.
    await post(page, '/admin/monitors', { name, kind: 'port', address: '127.0.0.1:1', interval: '1h' });
  }
  await page.close();
});

// The tests share one app, so the next file finds it as it was.
test.afterAll(async ({ browser }) => {
  const page = await browser.newPage();
  for (const name of names) await post(page, `/admin/monitors/${name}/delete`, {});
  await post(page, '/admin/connection/layout', { rows: '' });
  await post(page, '/admin/connection/layout', { rows: '', wide: '1' });
  await page.close();
});

test.beforeEach(async ({ page }) => {
  await page.setViewportSize(big);
  await post(page, '/admin/connection', { on: '1' });
  await post(page, '/admin/connection/layout', { rows: '' });
  await post(page, '/admin/connection/layout', { rows: '', wide: '1' });
});

test('one click makes every page wide, also after a reload, and another one brings Standard back', async ({ page }) => {
  await page.goto('/admin');
  expect(await width(page)).toBe(1120);
  await expect(button(page)).toHaveAttribute('aria-pressed', 'false');
  const before = await button(page).boundingBox();
  await button(page).click();
  await expect(button(page)).toHaveAttribute('aria-pressed', 'true');
  // It stays under the mouse, so a second click goes back.
  expect(await button(page).boundingBox()).toEqual(before);
  for (const url of pages) {
    await page.goto(url);
    expect(await width(page), url).toBeGreaterThan(1300);
    expect(await button(page).boundingBox(), url).toEqual(before);
  }
  await button(page).click();
  expect(await width(page)).toBe(704); // Alerts is a narrow one.
  await page.goto('/admin');
  expect(await width(page)).toBe(1120);
});

test('a window without the room looks like Standard and has no button', async ({ page }) => {
  await wide(page);
  await page.setViewportSize({ width: 1400, height: 900 });
  for (const url of pages) {
    await page.goto(url);
    expect(await width(page), url).toBe(url === '/admin/alerts' ? 704 : 1120);
    await expect(button(page), url).toBeHidden();
  }
  // Bigger again, without a reload.
  await page.setViewportSize(big);
  await expect(button(page)).toBeVisible();
  expect(await width(page)).toBeGreaterThan(1300);
});

test('the form to add a monitor stays narrow', async ({ page }) => {
  await wide(page);
  await page.goto('/admin/new');
  expect(await width(page)).toBe(704);
  await expect(button(page)).toBeHidden();
});

test('the settings have the same choice', async ({ page }) => {
  await page.goto('/admin');
  await page.getByRole('button', { name: 'Settings' }).first().click();
  await page.locator('.set-tab', { hasText: 'Appearance' }).click();
  const group = page.getByRole('radiogroup', { name: 'Page layout' });
  await expect(group.getByRole('radio', { name: 'Standard' })).toHaveAttribute('aria-checked', 'true');
  await group.getByRole('radio', { name: 'Wide' }).click();
  await expect(group.getByRole('radio', { name: 'Wide' })).toHaveAttribute('aria-checked', 'true');
  await expect(page.locator('.lay')).toHaveAttribute('aria-pressed', 'true');
  expect(await width(page)).toBeGreaterThan(1300);
  // The animation speed is the same kind of switch and must not react.
  await expect(page.locator('[data-local=speed] [aria-checked=true]')).toHaveText('Normal');
});

for (const w of [1500, 1600, 1720, 1920, 2560, 3440]) {
  test(`nothing sticks out or is cut off, ${w} wide`, async ({ page }) => {
    await wide(page);
    await page.setViewportSize({ width: w, height: 1000 });
    for (const url of pages) {
      await page.goto(url);
      const bad = await page.evaluate(async () => {
        // The cards are placed right before a frame is drawn. Look at a drawn one.
        for (let i = 0; i < 2; i++) await new Promise(requestAnimationFrame);
        const main = document.querySelector('main').getBoundingClientRect();
        const out = [];
        if (document.documentElement.scrollWidth > innerWidth) out.push('the page scrolls sideways');
        for (const el of document.querySelectorAll('main *')) {
          const r = el.getBoundingClientRect();
          if (!r.width || !r.height || el.closest('dialog,svg,canvas,.toast,[popover],.part-h')) continue;
          if (r.right > main.right + 1 || r.left < main.left - 1) out.push(`${el.className} sticks out`);
          const over = getComputedStyle(el).overflowX !== 'visible' ? 0 : el.scrollWidth - el.clientWidth;
          if (el.clientWidth && over > 1 && !el.closest('.part')) out.push(`${el.className || el.tagName} is too narrow by ${over}`);
        }
        // Cards next to each other must not touch.
        const cards = [...document.querySelectorAll('main .card')].filter((c) => c.offsetWidth && !c.closest('dialog')).map((c) => c.getBoundingClientRect());
        cards.forEach((a, i) => cards.slice(i + 1).forEach((b) => {
          if (a.left < b.right - 1 && b.left < a.right - 1 && a.top < b.bottom - 1 && b.top < a.bottom - 1) out.push('two cards overlap');
        }));
        return out;
      });
      expect(bad, url).toEqual([]);
    }
  });
}

test('Connection pairs its cards up, and a card moved in Wide stays where it was in Standard', async ({ page }) => {
  await page.goto('/admin/connection');
  const chart = '[data-part=chart]', servers = '[data-part=servers]', path = '[data-part=path]';
  expect((await box(page, servers)).y).toBeGreaterThan((await box(page, chart)).y);
  await button(page).click();
  expect((await box(page, servers)).y).toBe((await box(page, chart)).y);
  expect((await box(page, path)).width).toBeGreaterThan(1300);
  const reset = page.getByRole('button', { name: 'Reset layout' });
  await expect(reset).toBeDisabled();

  const saved = page.waitForResponse((r) => r.url().endsWith('/admin/connection/layout'));
  await page.getByRole('button', { name: 'Move Route', exact: true }).focus();
  await page.keyboard.press('ArrowDown');
  await saved;
  await expect(page.locator('#say')).toContainText('Route: row 2');
  await expect(reset).toBeEnabled();
  await page.reload();
  expect((await box(page, path)).y).toBeGreaterThan((await box(page, chart)).y);
  await expect(reset).toBeEnabled();

  await button(page).click();
  expect((await box(page, path)).y).toBeLessThan((await box(page, chart)).y);
  await expect(reset).toBeDisabled();
});

test('a new order in Standard shows in Wide too, right away', async ({ page }) => {
  await page.goto('/admin/connection');
  const saved = page.waitForResponse((r) => r.url().endsWith('/admin/connection/layout'));
  await page.getByRole('button', { name: 'Move Route', exact: true }).focus();
  await page.keyboard.press('ArrowDown');
  await (await saved).finished();
  await button(page).click();
  expect((await box(page, '[data-part=path]')).y).toBeGreaterThan((await box(page, '[data-part=chart]')).y);
});

test.describe('the Dashboard', () => {
  const order = (page) => page.locator('.drow').evaluateAll((all) => all.map((r) => r.dataset.name));

  test('has two columns in Wide, and the order goes down the first one', async ({ page }) => {
    await page.goto('/admin');
    expect(await order(page)).toEqual(names);
    await button(page).click();
    const at = await page.locator('.drow').evaluateAll((all) => all.map((r) => r.getBoundingClientRect()).map((r) => [Math.round(r.x), Math.round(r.y)]));
    expect(at[3][0]).toBeGreaterThan(at[0][0] + 500);
    expect([at[3][1], at[4][1], at[5][1]]).toEqual([at[0][1], at[1][1], at[2][1]]);
  });

  test('a row dragged to the other column is saved there', async ({ page }) => {
    await wide(page);
    await page.goto('/admin');
    const grip = await page.getByRole('button', { name: 'Move Alpha' }).boundingBox();
    const to = await page.getByRole('button', { name: 'Move Echo' }).boundingBox();
    await page.mouse.move(grip.x + 10, grip.y + 20);
    await page.mouse.down();
    await page.mouse.move(to.x + 10, to.y + 20, { steps: 15 });
    const saved = page.waitForResponse((r) => r.url().endsWith('/move'));
    await page.mouse.up();
    await saved;
    const want = ['Bravo', 'Charlie', 'Delta', 'Echo', 'Alpha', 'Foxtrot'];
    expect(await order(page)).toEqual(want);
    // Still three in each column.
    expect(await page.locator('.col').evaluateAll((c) => c.map((x) => x.querySelectorAll('.drow').length))).toEqual([3, 3]);
    await page.reload();
    expect(await order(page)).toEqual(want);

    // Back with the keyboard, across the columns, and the focus stays.
    for (let i = 0; i < 4; i++) {
      const next = page.waitForResponse((r) => r.url().endsWith('/move'));
      if (i === 0) await page.getByRole('button', { name: 'Move Alpha' }).focus();
      await page.keyboard.press('ArrowUp');
      await next;
    }
    await expect(page.getByRole('button', { name: 'Move Alpha' })).toBeFocused();
    await page.reload();
    expect(await order(page)).toEqual(names);
  });
});

test('an open monitor on the Status page only moves its own column', async ({ page }) => {
  await wide(page);
  await page.goto('/');
  const other = page.locator('.row').nth(4);
  const before = await other.boundingBox();
  await page.locator('.row').first().locator('summary').click();
  await expect(page.locator('.row').first()).toHaveAttribute('open', '');
  expect(await other.boundingBox()).toEqual(before);
});

test('with animations the cards glide, and the names for that are gone after it', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/admin/dns');
  await page.waitForTimeout(1500); // The opening animation.
  await button(page).click();
  await expect.poll(() => page.evaluate(() => document.getAnimations().filter((a) => (a.effect.pseudoElement || '').startsWith('::view-transition-group')).length), { intervals: [20] }).toBeGreaterThan(2);
  await expect.poll(() => page.evaluate(() => document.querySelectorAll('[style*="view-transition-name"]').length)).toBe(0);
  await expect(page.locator('html')).not.toHaveClass(/laying/);
  // Two quick clicks end where they should.
  await button(page).click();
  await button(page).click();
  await expect(button(page)).toHaveAttribute('aria-pressed', 'true');
  await expect.poll(() => width(page)).toBeGreaterThan(1300);
  await expect(page.locator('html')).not.toHaveClass(/laying/);
  expect(await width(page)).toBeGreaterThan(1300);
});

test('Wide follows a new order in Standard, also if the app answers after the switch', async ({ page }) => {
  let answer;
  const wait = new Promise((r) => { answer = r; });
  await page.goto('/admin/connection');
  await page.route('**/admin/connection/layout', async (route) => { await wait; await route.continue(); });
  await page.getByRole('button', { name: 'Move Route', exact: true }).focus();
  await page.keyboard.press('ArrowDown');
  await button(page).click();
  expect((await box(page, '[data-part=path]')).y).toBeLessThan((await box(page, '[data-part=chart]')).y);
  answer();
  await expect.poll(async () => (await box(page, '[data-part=path]')).y - (await box(page, '[data-part=chart]')).y).toBeGreaterThan(0);
  await expect(page.getByRole('button', { name: 'Reset layout' })).toBeDisabled();
});

test('a card that is empty in Standard does not stretch its neighbour in Wide', async ({ page }) => {
  // Without a picked server there's no route to check, so that card is empty.
  await post(page, '/admin/connection/layout', { rows: 'path|chart,map|servers|best|played|outages' });
  await post(page, '/admin/connection/layout', { rows: 'path|chart,servers|map,best|played,outages', wide: '1' });
  await wide(page);
  await page.goto('/admin/connection');
  await expect(page.locator('#map')).toBeEmpty();
  expect((await box(page, '[data-part=servers]')).y).toBe((await box(page, '[data-part=chart]')).y);
});

test('the server list of a small window is the same with Wide chosen', async ({ page }) => {
  await post(page, '/admin/connection/servers', { do: 'add', id: 'cs2-bom2' });
  await page.setViewportSize({ width: 1400, height: 900 });
  await page.goto('/admin/connection');
  const columns = () => page.locator('.srvs').evaluate((s) => getComputedStyle(s).gridTemplateColumns);
  const standard = await columns();
  await page.evaluate(() => localStorage.setItem('ck-layout', 'wide'));
  await page.reload();
  expect(await columns()).toBe(standard);
  await post(page, '/admin/connection/servers', { do: 'remove', id: 'cs2-bom2' });
});

test('in Standard the page opens like before: one part after the other', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const delays = (css) => page.locator(css).evaluateAll((all) => all.map((e) => getComputedStyle(e)).filter((s) => s.display !== 'none').map((s) => s.animationName + ' ' + parseFloat(s.animationDelay)));
  const rise = ['rise 0', 'rise 0.05', 'rise 0.1', 'rise 0.15', 'rise 0.2', 'rise 0.25'];
  await page.goto('/admin');
  expect(await delays('.drow')).toEqual(rise);
  await page.goto('/');
  expect(await delays('.row')).toEqual(rise);
  await page.goto('/admin/alerts');
  expect(await delays('#channel,#texts')).toEqual(['rise 0.2', 'rise 0.2']);
  await page.goto('/admin/fusion');
  expect(await delays('.know')).toEqual(['rise ' + (await page.locator('.stage-b').count() ? 0.2 : 0.1)]);
});

test('every page has parts next to each other in Wide', async ({ page }) => {
  await wide(page);
  for (const [url, left, right] of [
    ['/', '.col', '.col+.col'], ['/admin', '.col', '.col+.col'], ['/admin/alerts', '#channel', '#texts'],
    ['/admin/dns', '#dns .card', '#dns .card~.card'], ['/admin/fusion', '.stage-b', '.race'],
  ]) {
    await page.goto(url);
    if (!(await page.locator(right).count())) continue; // Net Fusion and DNS need Windows.
    const [a, b] = [await box(page, left), await box(page, right)];
    expect(b.y, url).toBe(a.y);
    expect(b.x, url).toBeGreaterThan(a.x + a.width);
  }
});

for (const w of [1500, 1920, 2560]) {
  test(`both DNS cards are filled to the bottom, ${w} wide`, async ({ page }) => {
    await wide(page);
    await page.setViewportSize({ width: w, height: 1000 });
    await page.goto('/admin/dns');
    test.skip(!(await page.locator('#dns').count()), 'DNS needs Windows');
    const left = () => page.locator('#dns>.card').evaluateAll((cards) => cards.map((c) => Math.round(c.getBoundingClientRect().bottom - c.lastElementChild.getBoundingClientRect().bottom)));
    const [a, b] = await left();
    expect(a).toBe(b);
    // The other way round: more in the card on the right.
    await page.locator('.acts').evaluate((el) => { el.style.paddingBottom = '300px'; });
    const [c, d] = await left();
    expect(c).toBe(d);
    const [tiles, last] = [await box(page, '.modes'), await page.locator('.modes .tile').last().boundingBox()];
    expect(Math.round(last.y + last.height)).toBe(Math.round(tiles.y + tiles.height));
  });
}

// More text, another server or an opened route: only that card gets taller.
const grow = (page, css, px) => page.locator(css).evaluate((el, h) => {
  const more = document.createElement('div');
  more.style.cssText = `height:${h}px;grid-column:1/-1`;
  el.append(more);
}, px);

test('a card that grows in Wide moves only what is below it', async ({ page }) => {
  await post(page, '/admin/connection/servers', { do: 'add', id: 'cs2-bom2' });
  await post(page, '/admin/connection/layout', { rows: 'path|chart,servers|map,best|played,outages', wide: '1' });
  await wide(page);
  await page.goto('/admin/connection');
  const at = async (name) => {
    const b = await box(page, `[data-part=${name}]`);
    return { top: Math.round(b.y), bottom: Math.round(b.y + b.height), height: Math.round(b.height), x: Math.round(b.x) };
  };
  const chart = await at('chart');
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await grow(page, '[data-part=servers]>.card', 400);
  // Each card starts right below the one above it, so there are no holes.
  await expect.poll(async () => (await at('best')).top - (await at('servers')).bottom).toBe(16);
  expect(await at('chart')).toEqual(chart);
  expect((await at('map')).top).toBe(chart.bottom + 16);
  expect((await at('map')).x).toBe(chart.x);
  await grow(page, '#map>.card', 900);
  await expect.poll(async () => (await at('played')).top - (await at('map')).bottom).toBe(16);
  expect((await at('outages')).top).toBe((await at('best')).bottom + 16);
  // Two clean columns: every pair is split in the middle.
  expect([(await at('played')).x, (await at('outages')).x]).toEqual([chart.x, (await at('servers')).x]);
  // What comes after the cards starts below the longest of them.
  const end = await page.locator('#cards').evaluate((c) => Math.round(c.getBoundingClientRect().bottom));
  expect(end).toBe(Math.max((await at('played')).bottom, (await at('outages')).bottom));
  expect(errors).toEqual([]);
  await post(page, '/admin/connection/servers', { do: 'remove', id: 'cs2-bom2' });
});

test('without a server the cards in Wide leave no hole', async ({ page }) => {
  await post(page, '/admin/connection/layout', { rows: 'path|chart,servers|map,best|played,outages', wide: '1' });
  await wide(page);
  await page.goto('/admin/connection');
  await expect(page.locator('#map')).toBeEmpty(); // Its card is hidden, so the one next to it is alone.
  await expect(page.locator('#best')).not.toBeEmpty();
  const at = async (name) => {
    const b = await box(page, `[data-part=${name}]`);
    return { x: Math.round(b.x), width: Math.round(b.width), top: Math.round(b.y), bottom: Math.round(b.y + b.height) };
  };
  const under = async (name, above) => {
    await expect.poll(async () => (await at(name)).top - (await at(above)).bottom, name).toBe(16);
    expect((await at(name)).x, name).toBe((await at(above)).x);
    expect((await at(name)).width, name).toBe((await at(above)).width);
  };
  await under('best', 'servers'); // That's the shorter column.
  await under('played', 'chart');
  await under('outages', 'best');
  // Between cards that have a row of their own it takes the whole row.
  await post(page, '/admin/connection/layout', { rows: 'path|chart|map,best|servers|played,outages', wide: '1' });
  await page.reload();
  await under('best', 'chart');
});

test('a card that gets another width is measured with that one', async ({ page }) => {
  await post(page, '/admin/connection/servers', { do: 'add', id: 'cs2-bom2' });
  await post(page, '/admin/connection/servers', { do: 'add', id: 'cs2-sgp' });
  await post(page, '/admin/connection/layout', { rows: 'path|chart,servers|best|played|outages' });
  await page.goto('/admin/connection');
  await expect(page.locator('#best')).not.toBeEmpty();
  const [now, drawn] = await page.evaluate(async () => {
    const tops = () => [...document.querySelectorAll('.part')].filter((p) => p.offsetHeight).map((p) => p.dataset.part + ' ' + p.offsetTop).sort();
    for (let i = 0; i < 2; i++) await new Promise(requestAnimationFrame);
    // From half a row to a whole one. The cards slide from the places they get
    // right now, so a correction one frame later would be a jump.
    document.querySelector('[data-part=servers] .part-h').dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    const first = tops();
    for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame);
    return [first, tops()];
  });
  expect(now).toEqual(drawn);
  for (const id of ['cs2-bom2', 'cs2-sgp']) await post(page, '/admin/connection/servers', { do: 'remove', id });
});

test('a card that shows up later is drawn in its place right away', async ({ page }) => {
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await page.addInitScript(() => { window.addEventListener('error', (e) => { window.loop = e.message; }); });
  await wide(page);
  await page.goto('/admin/connection');
  await expect(page.locator('#best')).not.toBeEmpty();
  for (let i = 0; i < 3; i++) await page.evaluate(() => new Promise(requestAnimationFrame));
  expect(await page.evaluate(() => window.loop)).toBeUndefined();
  expect(errors).toEqual([]);
});

test('many DNS servers of your own do not stretch the card next to them', async ({ page }) => {
  await wide(page);
  await page.goto('/admin/dns');
  test.skip(!(await page.locator('#dns').count()), 'DNS needs Windows');
  const left = () => page.locator('.modes').evaluate((t) => t.offsetHeight);
  const add = (n) => page.locator('#dns .tiles:not(.modes)').evaluate((t, k) => {
    for (let i = 0; i < k; i++) t.lastElementChild.before(t.children[1].cloneNode(true));
  }, n);
  const before = await left();
  await add(4);
  expect(await left()).toBeLessThanOrEqual(before);
  await add(8);
  expect(await left()).toBeLessThanOrEqual(before);
});
