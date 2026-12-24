// Builds CrayonKat and runs it for the browser tests, with a data folder of
// its own, so a test never sees (or changes) a real install.
//
// The folder is e2e/.run. It's emptied at the start rather than at the end:
// on Windows Playwright stops this script with a hard kill, and nothing would
// run after that.
const { execFileSync, spawn } = require('child_process');
const fs = require('fs');
const path = require('path');
const { addr, folder } = require('./app.js');

const run = path.join(__dirname, folder);
fs.rmSync(run, { recursive: true, force: true });
fs.mkdirSync(run);
fs.writeFileSync(path.join(run, 'monitors.json'), '[]\n');

const exe = path.join(run, process.platform === 'win32' ? 'crayonkat.exe' : 'crayonkat');
execFileSync('go', ['build', '-o', exe, './cmd/crayonkat'], { cwd: path.join(__dirname, '..'), stdio: 'inherit' });

const app = spawn(exe, [
  '-monitors', path.join(run, 'monitors.json'),
  '-addr', addr,
  '-window=false', // No window of its own: the test's browser is the window.
  '-internet-hosts=', // Nothing fails here, so there's nothing to ask the internet.
], { stdio: 'inherit' });

app.on('exit', (code) => process.exit(code ?? 1));
for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => app.kill(sig));
