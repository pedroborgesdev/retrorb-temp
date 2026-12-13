import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from './client';
import { fetchProviders } from './providers';
import { useLibrary } from '../store/useLibrary';

describe('providersApi / fetchProviders', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    useLibrary.getState().setPreferences({ captchaApiKey: '' });
  });

  it('carrega lista dinâmica válida de GET /api/providers incluindo provedores YAML', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          providers: [
            { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots' },
            { id: 'example_roms', label: 'Example ROMs', domain: 'example.com', palette: 'blue', texture: 'grid', logo_url: 'https://images.example.com/logo.png', captcha: { required: true, solver: '2captcha', type: 'turnstile' } },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    const providers = await fetchProviders();
    expect(providers).toHaveLength(2);
    expect(providers[1]).toEqual({
      id: 'example_roms',
      label: 'Example ROMs',
      domain: 'example.com',
      palette: 'blue',
      texture: 'grid',
      logo_url: 'https://images.example.com/logo.png',
      enabled_by_default: true,
      captcha: { required: true, solver: '2captcha', type: 'turnstile' },
    });
  });

  it('rejeita resposta com palette inválida ou ID fora do padrão', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          providers: [
            { id: 'INVALID-ID', label: 'Bad', domain: 'example.com', palette: 'blue', texture: 'dots' },
          ],
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    await expect(fetchProviders()).rejects.toBeInstanceOf(ApiError);
  });

  it('propaga falha de rede como ApiError para permitir fallback seguro', async () => {
    vi.spyOn(globalThis, 'fetch').mockRejectedValueOnce(new TypeError('Failed to fetch'));

    await expect(fetchProviders()).rejects.toBeInstanceOf(ApiError);
  });

  it('envia a chave de CAPTCHA apenas para a API local por header', async () => {
    useLibrary.getState().setPreferences({ captchaApiKey: 'local-test-key' });
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response(JSON.stringify({ providers: [] }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    await fetchProviders();

    const headers = new Headers(fetchSpy.mock.calls[0][1]?.headers);
    expect(headers.get('X-Captcha-API-Key')).toBe('local-test-key');
  });
});
