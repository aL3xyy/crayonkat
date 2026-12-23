// The Alerts page with Slack. Nothing is sent, the test has no sites that are down.
const { test, expect } = require('@playwright/test');

test('a Slack link is saved, never shown again, and can be removed', async ({ page }) => {
  await page.goto('/admin/alerts');
  await page.getByRole('radio', { name: /Slack/ }).check();
  const link = page.locator('#slack');
  const save = page.locator('#channel').getByRole('button', { name: 'Save' });
  await link.fill('https://discord.com/api/webhooks/1/abc');
  await save.click();
  await expect(link).toBeFocused();
  await expect(page.locator('#slack-err')).toContainText('hooks.slack.com');

  await link.fill('https://hooks.slack.com/services/T000/B000/example');
  await save.click();
  await expect(page.locator('#state')).toHaveText('On, Slack');
  await expect(link).toHaveValue('');
  await expect(link).toHaveAttribute('placeholder', /^Saved/);
  await page.reload();
  await expect(page.getByRole('radio', { name: /Slack/ })).toBeChecked();
  expect(await page.content()).not.toContain('T000');

  await page.getByText('Remove Slack').click();
  await page.locator('#forget-slack').getByRole('button').click();
  await expect(page.locator('#state')).toHaveText('Off');
  await expect(link).toHaveAttribute('placeholder', /^https:/);
});
