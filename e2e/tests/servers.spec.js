// What the box of the picked game server says about it.
const { test, expect } = require('@playwright/test');

test.beforeEach(async ({ page }) => {
  await page.request.post('/admin/connection', { form: { on: '1' }, maxRedirects: 0 });
  await page.request.post('/admin/connection/servers', { form: { do: 'add', id: 'cs2-bom2' }, maxRedirects: 0 });
});
test.afterEach(async ({ page }) => {
  await page.request.post('/admin/connection/servers', { form: { do: 'remove', id: 'cs2-bom2' }, maxRedirects: 0 });
});

test('the button opens what is known about a server', async ({ page }) => {
  await page.goto('/admin/connection');
  const ip = await page.locator('#game-by b').last().textContent();
  expect(ip).toMatch(/^[0-9.]+$/);
  // A click on a box shows it in the chart. This one mustn't.
  const chart = page.locator('#pc-place .drop-b');
  await page.locator('#router .hop-n').click();
  await expect(chart).toContainText('Your router');
  const button = page.getByRole('button', { name: 'About CS2 Mumbai' });
  await button.click();
  const about = page.getByRole('dialog', { name: 'CS2 Mumbai' });
  await expect(about).toContainText('Valve');
  await expect(about).toContainText('the ping in your game can be a few milliseconds higher or lower');
  await expect(about).toContainText(ip);
  await page.keyboard.press('Escape');
  await expect(about).toBeHidden();
  await expect(button).toBeFocused();
  await expect(chart).toContainText('Your router');
});

for (const width of [1920, 1500, 1400, 1250, 1100, 1000, 900, 800, 700, 620, 560, 380]) {
  test(`the details fit next to big numbers, ${width} wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/admin/connection');
    const cut = await page.evaluate(() => {
      const put = (id, html) => { document.querySelector(id).innerHTML = html; };
      for (const box of ['internet', 'game']) {
        put(`#${box}-ping`, '125 ms');
        put(`#${box}-more`, '<span>Jitter <b>34 ms</b></span><span>Packet loss <b>43%</b></span>');
      }
      put('#game-by', '<span>Run by</span><b>Amazon</b><span>IP address</span><b>255.255.255.255</b>');
      put('#internet-to', '<span>Ping to</span><span class="to"><b>Cloudflare, New Delhi</b><button class="link">Switch</button></span>');
      return [...document.querySelectorAll('#path .hop-by b')].filter((b) => b.scrollWidth > b.clientWidth).map((b) => b.textContent);
    });
    expect(cut).toEqual([]);
  });
}
