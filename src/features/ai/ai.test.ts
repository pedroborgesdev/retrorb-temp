import { afterEach, describe, expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router-dom';
import { z } from 'zod';
import { aiApi } from '../../api/ai';
import { useLibrary, hydrateLibraryState } from '../../store/useLibrary';
import { aiPreferencesShape } from './config';
import { descriptionMetadata } from './contracts';
import { AISettings } from './AISettings';

afterEach(() => { vi.restoreAllMocks(); useLibrary.setState(useLibrary.getInitialState()); });

describe('modular description AI', () => {
  it('defaults new and existing preferences to local while preserving API credentials', () => {
    const schema = z.object(aiPreferencesShape);
    expect(schema.parse({}).aiProvider).toBe('local');
    const hydrated = hydrateLibraryState({ preferences: { hfApiKey: 'hf_saved', hfModel: 'org/custom' } }, useLibrary.getState());
    expect(hydrated.preferences.aiProvider).toBe('local');
    expect(hydrated.preferences.hfApiKey).toBe('hf_saved');
    expect(hydrated.preferences.hfModel).toBe('org/custom');
    useLibrary.getState().setPreferences({ aiProvider: 'api', hfApiKey: 'hf_saved' });
    useLibrary.getState().setPreferences({ aiProvider: 'local' });
    expect(useLibrary.getState().preferences.hfApiKey).toBe('hf_saved');
  });

  it('never sends API credentials or a remote model when the local engine is selected', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ available: false, description: null, model: 'local', reason: 'not_installed' }), { status: 200 }));
    const response = await aiApi.describeGame({ title: 'Game', apiKey: 'hf_secret', model: 'remote/model' });
    expect(response.available).toBe(false);
    const options = fetch.mock.calls[0][1];
    expect(new Headers(options?.headers).has('X-HF-Token')).toBe(false);
    const body = JSON.parse(options?.body as string);
    expect(body.provider).toBe('local');
    expect(body.model).toBeUndefined();
    expect(JSON.stringify(body)).not.toContain('hf_secret');
  });

  it('keeps API generation available with its selected model and credential header', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ available: true, description: 'Generated description', model: 'org/model' }), { status: 200 }));
    await aiApi.describeGame({ provider: 'api', title: 'Game', apiKey: 'hf_secret', model: 'org/model' });
    const options = fetch.mock.calls[0][1];
    expect(new Headers(options?.headers).get('X-HF-Token')).toBe('hf_secret');
    expect(JSON.parse(options?.body as string)).toMatchObject({ provider: 'api', model: 'org/model' });
  });

  it('sends selected UI language in /api/ai/describe payload', async () => {
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response(JSON.stringify({ available: true, description: '## Visão Geral\nTexto.', model: 'local' }), { status: 200 }));
    await aiApi.describeGame({ title: 'Game', language: 'pt-BR' });
    const body = JSON.parse(fetch.mock.calls[0][1]?.body as string);
    expect(body.language).toBe('pt-BR');
  });

  it('omits unavailable metadata while retaining explicit zero/false values', () => {
    expect(descriptionMetadata({ developer: null, genres: [], max_players: 0, cooperative: false })).toEqual({ players: 0, cooperative: false });
  });

  it('renders the two engine choices with local selected by default', () => {
    const client = new QueryClient();
    const html = renderToStaticMarkup(createElement(QueryClientProvider, { client }, createElement(MemoryRouter, {}, createElement(AISettings))));
    expect(html).toContain('aria-pressed="true"');
    expect(html).toContain('Local AI');
    expect(html).toContain('API · Hugging Face');
    expect(html).toContain('Install local AI');
    expect(html).not.toContain('placeholder="hf_..."');
    client.clear();
  });
});
