// The Internet box says who answers its pings.
const { test, expect } = require('@playwright/test');

test.beforeEach(async ({ page }) => {
  const r = await page.request.post('/admin/connection', { form: { on: '1' }, maxRedirects: 0 });
  expect(r.status()).toBeLessThan(400);
});

for (const width of [1920, 1500, 1400, 1000, 700, 620, 560, 380]) {
  test(`the city fits next to big numbers, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/admin/connection');
    // In one go, before the page puts in its own numbers again.
    const cut = await page.evaluate(() => {
      const box = document.querySelector('#internet');
      box.querySelector('#internet-ping').textContent = '125 ms';
      box.querySelector('#internet-more').innerHTML = '<span>Jitter <b>34 ms</b></span><span>Packet loss <b>43%</b></span>';
      box.querySelector('#internet-by').innerHTML = '<span>Your provider</span><b>12 ms</b><span>Ping to</span><span class="to"><b>Cloudflare, New Delhi</b><button class="link">Switch</button></span><span>DNS</span><b>Your router</b>';
      document.querySelector('#router-by').innerHTML = '<div><span>Model</span><b>Example Home Gateway 5</b></div><div id="router-speed"><span>Download</span><b>888 Mbit/s</b><span>Upload</span><b>888 Mbit/s</b></div>';
      return [...document.querySelectorAll('#path .hop-by b')].filter((b) => b.scrollWidth > b.clientWidth).map((b) => b.textContent);
    });
    expect(cut).toEqual([]);
  });
}

test('the speed in the Router box glides to the next number', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  let down = 10;
  await page.route('**/admin/connection/live', async (route) => {
    const answer = await route.fetch();
    const rows = `<span>Download</span><b data-mbit="${down}">${down} Mbit/s</b><span>Upload</span><b data-mbit="2">2.0 Mbit/s</b>`;
    const body = (await answer.text()).replace(/(id="router-speed"[^>]*>)[^]*?<\/div>/, `$1${rows}</div>`);
    await route.fulfill({ response: answer, body });
  });
  await page.goto('/admin/connection');
  const speed = page.locator('#router-speed b').first();
  await expect(speed).toHaveText('10 Mbit/s');
  // Everything it shows on the way.
  await speed.evaluate((el) => {
    window.shown = [];
    new MutationObserver(() => window.shown.push(parseFloat(el.textContent))).observe(el, { childList: true, characterData: true, subtree: true });
  });
  down = 90;
  await expect(speed).toHaveText('90 Mbit/s');
  const shown = await page.evaluate(() => window.shown);
  expect(shown.filter((n) => n > 10 && n < 90).length).toBeGreaterThan(3);
  expect(shown).toEqual([...shown].sort((a, b) => a - b));
});

test('the info button says why speed tests differ, and Escape closes it', async ({ page }) => {
  await page.goto('/admin/connection');
  const chart = page.locator('#pc-place .drop-b');
  await expect(chart).toContainText(/\S/); // It has its numbers.
  // A click on a box shows it in the chart. This one mustn't.
  await page.locator('#router .hop-n').click();
  await expect(chart).toContainText('Your router');
  const button = page.getByRole('button', { name: 'Why speed tests can differ' });
  await button.click();
  const about = page.getByRole('dialog', { name: 'Why speed tests can differ' });
  await expect(about).toBeVisible();
  await expect(about).toContainText('Ookla');
  await page.keyboard.press('Escape');
  await expect(about).toBeHidden();
  await expect(button).toBeFocused();
  await expect(chart).toContainText('Your router');
});

test('Switch goes to Google and back, without leaving the page', async ({ page }) => {
  await page.goto('/admin/connection');
  const row = page.locator('#internet-to');
  await page.evaluate(() => { window.stayed = true; });
  await expect(row).toContainText('Cloudflare');
  await row.getByRole('button', { name: 'Ping Google instead' }).click();
  await expect(row).toContainText('Google');
  // Its button stays the same one while the numbers next to it change.
  await row.getByRole('button').focus();
  await page.waitForTimeout(2500);
  await expect(row.getByRole('button')).toBeFocused();
  await row.getByRole('button', { name: 'Ping Cloudflare instead' }).click();
  await expect(row).toContainText('Cloudflare');
  expect(await page.evaluate(() => window.stayed)).toBe(true);
});
