// The Alerts page. Nothing leaves this computer: the test has no sites that are
// down, and the only message goes to a server of its own.
const http = require('node:http');
const { test, expect } = require('@playwright/test');

test('every channel is closed until it is clicked, and a second click closes it', async ({ page }) => {
  await page.goto('/admin/alerts');
  const panels = page.locator('.chan .panel');
  const send = page.locator('#channel').getByRole('button', { name: 'Save' });
  await expect(panels).toHaveCount(5);
  for (const panel of await panels.all()) await expect(panel).toBeHidden();
  await expect(send).toBeHidden(); // Nothing to save yet.

  await page.locator('.chan-n', { hasText: 'Discord' }).click();
  await expect(page.locator('#webhook')).toBeVisible();
  await expect(send).toBeVisible();
  await page.locator('.chan-n', { hasText: 'Telegram' }).click(); // One at a time.
  await expect(page.locator('#token')).toBeVisible();
  await expect(page.locator('#webhook')).toBeHidden();
  await page.locator('.chan-n', { hasText: 'Telegram' }).click();
  await expect(page.locator('#token')).toBeHidden();
  await expect(send).toBeHidden();

  // The same with the keyboard.
  await page.getByRole('radio', { name: /Telegram/ }).press('Space');
  await expect(page.locator('#token')).toBeVisible();
  await page.getByRole('radio', { name: /Telegram/ }).press('Space');
  await expect(page.locator('#token')).toBeHidden();
  await page.getByRole('radio', { name: /Discord/ }).press('Enter');
  await expect(page.locator('#webhook')).toBeVisible();
  await page.getByRole('radio', { name: /Discord/ }).press('Enter');
  await expect(page.locator('#webhook')).toBeHidden();
  await expect(page.locator('#channel .result')).toBeHidden(); // Nothing was saved.
});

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
  await expect(page.locator('#state-slack')).toHaveText('In use');
  await expect(link).toBeHidden();
  expect(await page.content()).not.toContain('T000');
  await page.getByRole('radio', { name: /Slack/ }).check();

  await page.getByText('Remove Slack').click();
  await page.locator('#forget-slack').getByRole('button').click();
  await expect(page.locator('#state')).toHaveText('Off');
  await expect(link).toHaveAttribute('placeholder', /^https:/);
});

test('a webhook gets the test message as JSON, before it is saved', async ({ page }) => {
  let got;
  const server = http.createServer((req, res) => {
    let body = '';
    req.on('data', (d) => { body += d; });
    req.on('end', () => { got = { url: req.url, body: JSON.parse(body) }; res.end(); });
  });
  await new Promise((done) => server.listen(0, '127.0.0.1', done));
  try {
    await page.goto('/admin/alerts');
    await page.getByRole('radio', { name: /Webhook/ }).check();
    await page.getByLabel('Address').fill(`http://127.0.0.1:${server.address().port}/hook`);
    await page.locator('#channel').getByRole('button', { name: 'Send test message' }).click();
    await expect(page.locator('#channel .result')).toHaveText('Sent. Your webhook accepted it.');
    expect(got.url).toBe('/hook');
    expect(got.body.test).toBe(true);
    expect(got.body.events.map((e) => e.type)).toEqual(['down', 'up']);
    await expect(page.locator('#state')).toHaveText('Off');
  } finally {
    server.close();
  }
});

test('a made-up ntfy topic is random, and both secrets are gone after saving', async ({ page }) => {
  await page.goto('/admin/alerts');
  await page.getByRole('radio', { name: /ntfy/ }).check();
  const topic = page.locator('#topic');
  await page.getByRole('button', { name: 'Suggest a topic' }).click();
  const first = await topic.inputValue();
  expect(first).toMatch(/^crayonkat-[a-z2-9]{12}$/);
  await page.getByRole('button', { name: 'Suggest a topic' }).click();
  expect(await topic.inputValue()).not.toBe(first);
  await page.locator('#ntfy-token').fill('tk_example');
  await page.locator('#channel').getByRole('button', { name: 'Save' }).click();
  await expect(page.locator('#state')).toHaveText('On, ntfy');
  await expect(topic).toHaveValue('');
  await expect(page.locator('#ntfy-token')).toHaveValue('');
  await page.getByText('Remove ntfy').click();
  await page.locator('#forget-ntfy').getByRole('button').click();
  await expect(page.locator('#state')).toHaveText('Off');
});
