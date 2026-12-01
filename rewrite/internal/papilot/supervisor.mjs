import { fork } from 'node:child_process';
import { createInterface } from 'node:readline';

const [entry, ...args] = process.argv.slice(2);
const send = (message) => process.stdout.write(JSON.stringify(message) + '\n');
const child = fork(entry, args, {
  execPath: process.execPath,
  env: { ...process.env, PAPILOT_DESKTOP: '1' },
  windowsHide: true,
  stdio: ['ignore', 'pipe', 'pipe', 'ipc'],
});

child.stdout.on('data', (chunk) => process.stderr.write(chunk));
child.stderr.on('data', (chunk) => process.stderr.write(chunk));
child.on('message', (message) => {
  if (message?.type === 'papilot:ready') send({ type: 'ready', url: message.url });
  if (message?.type === 'papilot:can-switch') send({ type: 'can-switch', id: message.id, busy: Boolean(message.busy) });
});
child.on('error', (error) => process.stderr.write(error.stack || String(error)));

let closing = false;
function stopChild() {
  if (closing) return;
  closing = true;
  if (child.connected) child.send({ type: 'papilot:shutdown' });
}

const input = createInterface({ input: process.stdin });
input.on('line', (line) => {
  let message;
  try { message = JSON.parse(line); } catch { return; }
  if (message?.type === 'shutdown') stopChild();
  if (message?.type === 'can-switch' && typeof message.id === 'string' && child.connected) {
    child.send({ type: 'papilot:can-switch', id: message.id });
  }
});
input.on('close', stopChild);

child.on('close', (code, signal) => {
  input.close();
  process.stdin.pause();
  send({ type: 'exit', code: code ?? null, signal: signal || '' });
  process.exitCode = code ?? (signal ? 1 : 0);
});
