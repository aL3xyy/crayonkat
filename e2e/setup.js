// Runs once before the tests, when the app is up. A game that's open on this
// computer would be noticed and its server picked, in the middle of a test.
const { request } = require('@playwright/test');
const { addr } = require('./app.js');

module.exports = async () => {
  const api = await request.newContext({ baseURL: `http://${addr}` });
  const r = await api.post('/admin/connection/games', { form: { on: '0' }, maxRedirects: 0 });
  await api.dispose();
  if (r.status() >= 400) throw new Error(`games off: ${r.status()}`);
};
