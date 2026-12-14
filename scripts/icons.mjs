import { createHash } from 'node:crypto';
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
import { loadEnv } from 'vite';

const root = fileURLToPath(new URL('../', import.meta.url));
const env = { ...loadEnv('development', root, ''), ...process.env };
const rawArgs = process.argv.slice(2);
const force = rawArgs.includes('--force');
const scriptArgs = rawArgs.filter((arg) => arg !== '--force');
const asksHelp = scriptArgs.includes('-h') || scriptArgs.includes('--help');

function parseOutputDir(args) {
  for (let i = 0; i < args.length; i += 1) {
    if (args[i] === '--output' && args[i + 1]) return resolve(root, args[i + 1]);
    if (args[i].startsWith('--output=')) return resolve(root, args[i].slice('--output='.length));
  }
  return resolve(root, 'public/icons');
}

function sha256(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex');
}

function iconsUpToDate(outputDir) {
  const inventoryPath = resolve(outputDir, 'generated.json');
  if (!existsSync(inventoryPath)) return false;

  let inventory;
  try {
    inventory = JSON.parse(readFileSync(inventoryPath, 'utf8'));
  } catch {
    return false;
  }

  const brandNames = ['retrorb', 'retrorb-extended', 'retrorb-typography'];
  const icoSizes = Array.isArray(inventory.ico_sizes) ? inventory.ico_sizes : [];
  const pngSizes = Array.isArray(inventory.png_sizes) ? inventory.png_sizes : [];
  if (!icoSizes.length || !pngSizes.length || !inventory.assets) return false;

  if (!existsSync(resolve(outputDir, 'favicon.ico')) || !existsSync(resolve(outputDir, 'site.webmanifest'))) {
    return false;
  }

  for (const name of brandNames) {
    const source = resolve(root, 'src/assets/brand', `${name}.png`);
    const entry = inventory.assets[name];
    if (!entry || !existsSync(source) || sha256(source) !== entry.source_sha256) return false;
    if (!existsSync(resolve(outputDir, `${name}.ico`)) || !existsSync(resolve(outputDir, `${name}.icns`))) {
      return false;
    }
    for (const size of pngSizes) {
      if (!existsSync(resolve(outputDir, `${name}-${size}.png`))) return false;
    }
    for (const size of icoSizes) {
      if (!existsSync(resolve(outputDir, 'ico', `${name}-${size}.ico`))) return false;
    }
  }

  return true;
}

function resolvePython() {
  const local = resolve(root, process.platform === 'win32' ? '.venv/Scripts/python.exe' : '.venv/bin/python');
  if (env.PYTHON_BIN) return { cmd: env.PYTHON_BIN, args: [] };
  if (existsSync(local)) return { cmd: local, args: [] };

  const candidates = process.platform === 'win32'
    ? [
        { cmd: 'py', args: ['-3'] },
        { cmd: 'python', args: [] },
        { cmd: 'python3', args: [] },
      ]
    : [
        { cmd: 'python3', args: [] },
        { cmd: 'python', args: [] },
      ];

  for (const candidate of candidates) {
    const probe = spawnSync(candidate.cmd, [...candidate.args, '-c', 'import sys; print(sys.version_info[0])'], {
      cwd: root,
      env,
      encoding: 'utf8',
      stdio: 'pipe',
      windowsHide: true,
    });
    if (!probe.error && probe.status === 0 && probe.stdout.trim() === '3') {
      return candidate;
    }
  }

  return null;
}

const outputDir = parseOutputDir(scriptArgs);
if (!force && !asksHelp && iconsUpToDate(outputDir)) {
  console.log(`Ícones já estão atualizados em ${outputDir}; pulando geração.`);
  process.exit(0);
}

const python = resolvePython();
if (!python) {
  console.error(
    'Python 3 não foi encontrado para regenerar os ícones. Instale o Python 3 com Pillow (`pip install -r scripts/requirements.txt`) ou defina PYTHON_BIN.',
  );
  process.exit(1);
}

const child = spawn(python.cmd, [...python.args, resolve(root, 'scripts/prepare_icons.py'), ...scriptArgs], {
  cwd: root,
  stdio: 'inherit',
  env,
});
child.on('error', (error) => { console.error(`Não foi possível iniciar o gerador: ${error.message}`); process.exitCode = 1; });
child.on('exit', (code) => { process.exitCode = code ?? 1; });
for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => child.kill(process.platform === 'win32' ? undefined : signal));
}
