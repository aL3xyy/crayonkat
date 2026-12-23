// The DNS page: a DNS of your own. Nothing here changes the DNS of the PC, that
// would need someone to click Yes.
const { test, expect } = require('@playwright/test');

test('a DNS typed in is in the list after a reload, and can be removed', async ({ page }) => {
  await page.goto('/admin/dns');
  await page.getByText('Add your own').click();
  await page.getByLabel('Name').fill('Home');
  await page.getByLabel('IPv4', { exact: true }).fill('fd00::3');
  await page.getByLabel('Second IPv4').fill('192.168.1.4');
  await page.getByRole('button', { name: 'Save' }).click();

  // The wrong field is marked, and nothing typed in is lost.
  const v4 = page.getByLabel('IPv4', { exact: true });
  await expect(v4).toBeFocused();
  await expect(v4).toHaveAttribute('aria-invalid', 'true');
  await expect(page.getByLabel('Second IPv4')).toHaveValue('192.168.1.4');

  await v4.fill('192.168.1.3');
  await page.getByRole('button', { name: 'Save' }).click();
  const row = page.getByRole('radio', { name: /Home/ });
  await expect(row).toBeFocused();
  await page.reload();
  await expect(row).toContainText('192.168.1.3');
  await expect(row).toContainText('Only works on its own network');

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
  await page.getByText('Add your own').click();
  await page.getByLabel('Name').fill('Work');
  const drawn = page.waitForResponse('**/admin/dns/part');
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await drawn;
  await expect(page.getByLabel('Name')).toHaveValue('Work');
});
