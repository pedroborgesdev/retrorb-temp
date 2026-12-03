import { afterEach, describe, expect, it } from 'vitest';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';

import { loadAPIEnv } from '../../scripts/api-env.mjs';

const temporaryDirectories: string[] = [];

afterEach(async () => {
  await Promise.all(temporaryDirectories.splice(0).map((directory) => rm(directory, { recursive: true, force: true })));
});

describe('API environment loading', () => {
  it('loads api/.env while preserving root and process precedence', async () => {
    const root = await mkdtemp(join(tmpdir(), 'retromancy-api-env-'));
    temporaryDirectories.push(root);
    const apiDir = join(root, 'api');
    await mkdir(apiDir);
    await writeFile(join(apiDir, '.env'), 'API_PORT=5001\n');
    await writeFile(join(root, '.env'), 'API_PORT=5002\nROOT_ONLY=yes\n');

    const env = loadAPIEnv(root, apiDir, { API_PORT: '5003', PROCESS_ONLY: 'yes' });

    expect(env.API_PORT).toBe('5003');
    expect(env.ROOT_ONLY).toBe('yes');
    expect(env.PROCESS_ONLY).toBe('yes');
  });
});
