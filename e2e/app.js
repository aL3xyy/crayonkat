// Where the test copy of CrayonKat listens. Not 8080 or 18080, so it doesn't
// run into a copy that's already open. With another port, a second run can go
// on at the same time.
const port = process.env.E2E_PORT || '18095';
module.exports = { addr: `127.0.0.1:${port}`, folder: port === '18095' ? '.run' : `.run-${port}` };
