// The DNS page: a DNS of your own. Nothing here changes the DNS of the PC, that
// would need someone to click Yes.
const { test, expect } = require('@playwright/test');

test('a DNS typed in is in the list after a reload, and can be removed', async ({ page }) => {
  await page.goto('/admin/dns');
  await page.getByRole('button', { name: 'Add your own' }).click();
  await page.getByLabel('Name').fill('Home');
  await page.getByLabel('IPv4', { exact: true }).fill('fd00::3');
  await page.getByLabel('Second IPv4').fill('192.168.1.4');
  await page.getByRole('button', { name: 'Save', exact: true }).click();

  // The wrong field is marked, and nothing typed in is lost.
  const v4 = page.getByLabel('IPv4', { exact: true });
  await expect(v4).toBeFocused();
  await expect(v4).toHaveAttribute('aria-invalid', 'true');
  await expect(page.getByLabel('Second IPv4')).toHaveValue('192.168.1.4');

  await v4.fill('192.168.1.3');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  const row = page.getByRole('radio', { name: /Home/ });
  await expect(row).toBeVisible();
  // With a VPN or a traffic mode on, nobody can choose a DNS, and a button
  // that's off can't be focused. The CI has neither, so it always looks.
  if (process.env.CI || await row.isEnabled()) await expect(row).toBeFocused();
  await page.reload();
  await expect(row).toHaveAccessibleDescription(/192\.168\.1\.3.*Only works on the network it belongs to/);

  // One click only asks.
  await page.getByRole('button', { name: 'Remove Home' }).click();
  await expect(row).toBeVisible();
  await page.getByRole('button', { name: 'Remove Home' }).click();
  await expect(row).toHaveCount(0);
  await page.reload();
  await expect(row).toHaveCount(0);
});

test('coming back to the page keeps what was typed', async ({ page }) => {
  await page.goto('/admin/dns');
  await page.getByRole('button', { name: 'Add your own' }).click();
  await page.getByLabel('Name').fill('Work');
  const drawn = page.waitForResponse('**/admin/dns/part');
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await drawn;
  await expect(page.getByLabel('Name')).toHaveValue('Work');
});

test('the time on a tile is part of its button', async ({ page }) => {
  await page.goto('/admin/dns');
  // Painted in: the real one needs five answers from the internet.
  const hit = await page.locator('.tile', { has: page.locator('#dns-google') }).evaluate((tile) => {
    tile.classList.add('own');
    const time = document.createElement('span');
    time.className = 't-foot';
    time.textContent = '12 ms';
    tile.append(time);
    tile.scrollIntoView({ block: 'center' });
    const at = time.getBoundingClientRect();
    return document.elementFromPoint(at.x + at.width / 2, at.y + at.height / 2).id;
  });
  expect(hit).toBe('dns-google');
});
