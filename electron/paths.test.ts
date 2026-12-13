import { existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { ensureRetrorbDirectories, isWithinAllowedDirs, resolveRetrorbPaths } from './paths.cts';

const tempDirs: string[] = [];

function createTempDir(prefix: string): string {
  const dir = mkdtempSync(path.join(tmpdir(), prefix));
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  for (const dir of tempDirs.splice(0)) {
    rmSync(dir, { recursive: true, force: true });
  }
});

describe('electron/paths', () => {
  it('resolves retrorb/roms, emulators, and plugins under appDataDir by default', () => {
    const linux = resolveRetrorbPaths({
      appDataDir: '/home/user/.config',
      appPath: '/opt/retrorb/resources/app.asar',
      resourcesPath: '/opt/retrorb/resources',
      isPackaged: true,
      platform: 'linux',
      env: {},
    });

    expect(linux.dataDir).toBe(path.resolve('/home/user/.config/retrorb'));
    expect(linux.romsDir).toBe(path.resolve('/home/user/.config/retrorb/roms'));
    expect(linux.emulatorsDir).toBe(path.resolve('/home/user/.config/retrorb/emulators'));
    expect(linux.pluginsDir).toBe(path.resolve('/home/user/.config/retrorb/plugins'));
    expect(linux.logsDir).toBe(path.resolve('/home/user/.config/retrorb/logs'));
    expect(linux.catalogPath).toBe(path.join('/opt/retrorb/resources', 'data', 'consoles-definitive.json'));
    expect(linux.apiBinaryPath).toBe(path.join('/opt/retrorb/resources', 'api', 'retrorb-api'));

    const win = resolveRetrorbPaths({
      appDataDir: '/Users/pedro/AppData/Roaming',
      appPath: '/app',
      resourcesPath: '/app/resources',
      isPackaged: true,
      platform: 'win32',
      env: {},
    });
    expect(win.apiBinaryPath.endsWith('retrorb-api.exe')).toBe(true);
  });

  it('respects RETRORB_DATA_DIR and per-folder overrides', () => {
    const customData = createTempDir('retrorb-data-');
    const customPlugins = createTempDir('retrorb-plugins-');
    const resolved = resolveRetrorbPaths({
      appDataDir: '/ignored',
      appPath: '/repo',
      resourcesPath: '/repo/resources',
      isPackaged: false,
      platform: 'linux',
      env: {
        RETRORB_DATA_DIR: customData,
        PROVIDER_MANIFEST_DIR: customPlugins,
      },
    });

    expect(resolved.dataDir).toBe(customData);
    expect(resolved.romsDir).toBe(path.join(customData, 'roms'));
    expect(resolved.emulatorsDir).toBe(path.join(customData, 'emulators'));
    expect(resolved.pluginsDir).toBe(customPlugins);
    expect(resolved.apiBinaryPath).toBe(path.join('/repo', 'api', 'bin', 'retrorb-api'));
  });

  it('creates roms, emulators, plugins, and logs without seeding internal plugins', () => {
    const root = createTempDir('retrorb-dirs-');
    const dataDir = path.join(root, 'userdata', 'retrorb');

    const paths = {
      dataDir,
      romsDir: path.join(dataDir, 'roms'),
      emulatorsDir: path.join(dataDir, 'emulators'),
      pluginsDir: path.join(dataDir, 'plugins'),
      logsDir: path.join(dataDir, 'logs'),
      catalogPath: path.join(root, 'consoles.json'),
      apiBinaryPath: path.join(root, 'retrorb-api'),
    };

    ensureRetrorbDirectories(paths);

    expect(existsSync(paths.romsDir)).toBe(true);
    expect(existsSync(paths.emulatorsDir)).toBe(true);
    expect(existsSync(paths.pluginsDir)).toBe(true);
    expect(existsSync(paths.logsDir)).toBe(true);
    expect(readdirSync(paths.pluginsDir)).toEqual([]);
    expect(existsSync(path.join(paths.pluginsDir, '.seeded'))).toBe(false);

    // Pre-existing external user files in pluginsDir remain untouched across launches.
    const userManifest = path.join(paths.pluginsDir, 'custom.yaml');
    writeFileSync(userManifest, 'provider:\n  id: custom_roms\n');
    ensureRetrorbDirectories(paths);
    expect(readdirSync(paths.pluginsDir)).toEqual(['custom.yaml']);
  });

  it('validates shell:open-local paths against allowed retrorb directories', () => {
    const root = createTempDir('retrorb-allow-');
    const dataDir = path.join(root, 'retrorb');
    const romsDir = path.join(dataDir, 'roms');
    const pluginsDir = path.join(dataDir, 'plugins');
    const outsideDir = path.join(root, 'outside');
    mkdirSync(romsDir, { recursive: true });
    mkdirSync(pluginsDir, { recursive: true });
    mkdirSync(outsideDir, { recursive: true });

    const allowed = [dataDir, romsDir, pluginsDir];
    expect(isWithinAllowedDirs(path.join(romsDir, 'GBA', 'game.zip'), allowed)).toBe(true);
    expect(isWithinAllowedDirs(pluginsDir, allowed)).toBe(true);
    expect(isWithinAllowedDirs(outsideDir, allowed)).toBe(false);
    expect(isWithinAllowedDirs(path.join(dataDir, '..', 'outside'), allowed)).toBe(false);
  });
});
