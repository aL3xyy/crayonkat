// What the menu of the icon next to the clock does to an open page. The menu is
// Windows' own, so only its script runs here.
const { test, expect } = require('@playwright/test');
const fs = require('fs');
const path = require('path');

const source = fs.readFileSync(path.join(__dirname, '../../cmd/crayonkat/menu_windows.go'), 'utf8');
const script = source.match(/const reloadScript = `([^`]+)`/)[1];
const reload = (page, shown) => page.evaluate(script.replace('%q', JSON.stringify(shown)));

test('a switch in the menu shows up on the page, but interrupts nothing', async ({ page }) => {
  // A color of one's own is in a field too, and nobody typed it.
  await page.addInitScript(() => localStorage.setItem('ck-color', '#ff8800'));
  await page.goto('/admin/dns');
  expect(await page.locator('input[type=color]').inputValue()).toBe('#ff8800');
  const marked = () => page.evaluate(() => window.marked === true);
  const mark = () => page.evaluate(() => { window.marked = true; });

  await mark();
  await reload(page, '/admin/alerts'); // About another page.
  await page.waitForTimeout(300);
  expect(await marked()).toBe(true);

  await page.getByRole('button', { name: 'Add your own' }).click();
  await reload(page, '/admin/dns');
  await page.waitForTimeout(1300);
  expect(await marked()).toBe(true);
  await page.keyboard.press('Escape');
  await expect.poll(marked).toBe(false);
});

test('pausing alerts in the menu shows up next to a saved message', async ({ page }) => {
  await page.goto('/admin/alerts');
  await page.getByRole('radio', { name: /Slack/ }).check();
  await page.locator('#slack').fill('https://hooks.slack.com/services/T123/B123/abc');
  await page.locator('#channel').getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('heading', { name: 'Alerts are on' })).toBeVisible();
  await page.locator('#down').fill('{name} is down: {reason}');

  await page.request.post('/admin/alerts/pause', { form: { paused: 'true' } });
  await reload(page, '/admin/alerts');
  await expect(page.getByRole('heading', { name: 'Alerts are paused' })).toBeVisible();
  await expect(page.locator('#down')).toHaveValue('{name} is down: {reason}');

  // For the tests after this one.
  await page.request.post('/admin/alerts/pause', { form: { paused: 'false' } });
  await page.request.post('/admin/alerts/remove', { form: { channel: 'slack' } });
});
