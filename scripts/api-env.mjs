import { loadEnv } from 'vite';

export function loadAPIEnv(root, apiDir, processEnv = process.env) {
  return {
    ...loadEnv('development', apiDir, ''),
    ...loadEnv('development', root, ''),
    ...processEnv,
  };
}
