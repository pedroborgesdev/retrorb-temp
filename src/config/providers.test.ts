import { describe, expect, it } from 'vitest';
import {
  DEFAULT_SOURCE_PALETTE,
  DEFAULT_SOURCE_TEXTURE,
  FALLBACK_PROVIDERS,
  PROVIDER_DEFINITIONS,
  getPaletteThemeTokens,
  getSourceDomain,
  getSourceLabel,
  getSourceLogo,
  getSourcePalette,
  getSourceTexture,
  getSourceThemeTokens,
  isProviderOperational,
  isValidSource,
  matchesSourceDomain,
  mergeEnabledSources,
  providerDescriptorSchema,
  providerImportResponseSchema,
  providersResponseSchema,
  resolvePalette,
  resolveTexture,
  sourceDomains,
  sourceLabels,
  sourcePalettes,
  sourceSchema,
  sourceTextures,
  sourceThemeTokens,
  sources,
  type ProviderDescriptor,
} from './providers';

const TEST_PROVIDERS: readonly ProviderDescriptor[] = [
  { id: 'romsfun', label: 'RomsFun', domain: 'romsfun.com', palette: 'coral', texture: 'dots', enabled_by_default: true },
  { id: 'romspure', label: 'RomsPure', domain: 'romspure.cc', palette: 'orange', texture: 'grid', enabled_by_default: true },
  { id: 'romsgames', label: 'RomsGames', domain: 'romsgames.net', palette: 'teal', texture: 'dots', enabled_by_default: true },
  { id: 'wowroms', label: 'WowRoms', domain: 'wowroms.com', palette: 'gold', texture: 'grid', enabled_by_default: true },
];

describe('providers registry', () => {
  it('não embute provedores estáticos e inicia vazio até descobrir o YAML no backend', () => {
    expect(PROVIDER_DEFINITIONS).toEqual([]);
    expect(FALLBACK_PROVIDERS).toEqual([]);
    expect(sources).toEqual([]);
    expect(sourceLabels).toEqual({});
    expect(sourceDomains).toEqual({});
    expect(sourcePalettes).toEqual({});
    expect(sourceTextures).toEqual({});
    expect(sourceThemeTokens).toEqual({});
    expect(getSourceLogo('romsfun')).toBeUndefined();
  });

  it('valida IDs dinâmicos contra /^[a-z][a-z0-9_]{1,31}$/', () => {
    expect(isValidSource('example_roms')).toBe(true);
    expect(isValidSource('a1')).toBe(true);
    expect(isValidSource('a'.repeat(32))).toBe(true);
    expect(sourceSchema.safeParse('custom_provider_2026').success).toBe(true);

    expect(isValidSource('a')).toBe(false);
    expect(isValidSource('a'.repeat(33))).toBe(false);
    expect(isValidSource('1invalid')).toBe(false);
    expect(isValidSource('UpperCase')).toBe(false);
    expect(isValidSource('has-hyphen')).toBe(false);
    expect(isValidSource('roms;background:red')).toBe(false);
    expect(isValidSource(null)).toBe(false);
  });

  it('usa a logo informada pela API e não associa imagens fixas ao ID', () => {
    const provider = providerDescriptorSchema.parse({
      ...TEST_PROVIDERS[0],
      logo_url: 'https://cdn.example.com/custom-logo.svg?v=2',
    });
    expect(getSourceLogo('romsfun', [provider])).toBe(provider.logo_url);
    expect(getSourceLogo('romsfun', TEST_PROVIDERS)).toBeUndefined();
    expect(getSourceLogo('removed_source', [provider])).toBeUndefined();

    for (const logo_url of ['http://example.com/logo.png', '/logo.png', 'javascript:alert(1)', 'data:image/png;base64,AAAA']) {
      expect(providerDescriptorSchema.safeParse({ ...provider, logo_url }).success).toBe(false);
    }
  });

  it('valida payload de /api/providers e rejeita palette/texture arbitrários', () => {
    const valid = providersResponseSchema.safeParse({
      providers: [
        { id: 'example_roms', label: 'Example ROMs', domain: 'example.com', palette: 'blue', texture: 'dots', captcha: { required: true, solver: '2captcha', type: 'turnstile' } },
        { id: 'opt_in', label: 'Opt In', domain: 'optin.example', palette: 'green', texture: 'grid', enabled_by_default: false },
      ],
      import_dir: '/tmp/sources',
      source_files: { example_roms: 'example_roms.yaml' },
    });
    expect(valid.success).toBe(true);
    if (valid.success) {
      expect(valid.data.providers[0].enabled_by_default).toBe(true);
      expect(valid.data.providers[0].captcha).toEqual({ required: true, solver: '2captcha', type: 'turnstile' });
      expect(valid.data.providers[1].enabled_by_default).toBe(false);
      expect(valid.data.import_dir).toBe('/tmp/sources');
      expect(valid.data.source_files?.example_roms).toBe('example_roms.yaml');
    }

    expect(
      providerImportResponseSchema.safeParse({
        imported: { id: 'example_roms', label: 'Example ROMs', domain: 'example.com', palette: 'blue', texture: 'dots' },
        source_file: 'example_roms.yaml',
        providers: [
          { id: 'example_roms', label: 'Example ROMs', domain: 'example.com', palette: 'blue', texture: 'dots' },
        ],
        import_dir: '/tmp/sources',
        source_files: { example_roms: 'example_roms.yaml' },
      }).success,
    ).toBe(true);

    expect(
      providerDescriptorSchema.safeParse({
        id: 'example_roms',
        label: 'Bad Palette',
        domain: 'example.com',
        palette: 'red; url(javascript:alert(1))',
        texture: 'dots',
      }).success,
    ).toBe(false);

    expect(
      providerDescriptorSchema.safeParse({
        id: 'example_roms',
        label: 'Bad Texture',
        domain: 'example.com',
        palette: 'blue',
        texture: 'stripes',
      }).success,
    ).toBe(false);
  });

  it('considera fonte com CAPTCHA inoperante até existir uma chave local', () => {
    const provider = providerDescriptorSchema.parse({
      id: 'vimm', label: "Vimm's Lair", domain: 'vimm.net', palette: 'blue', texture: 'grid',
      captcha: { required: true, solver: '2captcha', type: 'turnstile' },
    });
    expect(isProviderOperational(provider, '')).toBe(false);
    expect(isProviderOperational(provider, '  ')).toBe(false);
    expect(isProviderOperational(provider, 'configured-key')).toBe(true);
    expect(isProviderOperational(TEST_PROVIDERS[0], '')).toBe(true);
  });

  it('permite FlareSolverr sem chave paga', () => {
    const provider = providerDescriptorSchema.parse({
      id: 'vimm_flaresolverr', label: 'Vimm (FlareSolverr)', domain: 'vimm.net', palette: 'blue', texture: 'grid',
      captcha: { required: true, solver: 'flaresolverr', type: 'turnstile' },
    });
    expect(isProviderOperational(provider, '')).toBe(true);
  });

  it('resolve paletas, texturas e metadados com fallback fechado e seguro para fontes dinâmicas/desconhecidas', () => {
    const dynamicList: ProviderDescriptor[] = [
      ...TEST_PROVIDERS,
      { id: 'example_roms', label: 'Example ROMs', domain: 'example.com', palette: 'green', texture: 'grid', enabled_by_default: true },
    ];

    expect(getSourceLabel('example_roms', dynamicList)).toBe('Example ROMs');
    expect(getSourceDomain('example_roms', dynamicList)).toBe('example.com');
    expect(getSourcePalette('example_roms', dynamicList)).toBe('green');
    expect(getSourceTexture('example_roms', dynamicList)).toBe('grid');
    expect(getSourceThemeTokens('example_roms', dynamicList).dot).toBe('bg-brand-green');
    expect(getSourceLogo('example_roms')).toBeUndefined();
    expect(matchesSourceDomain('https://cdn.example.com/rom.zip', 'example_roms', dynamicList)).toBe(true);
    expect(matchesSourceDomain('https://example.com.evil/rom.zip', 'example_roms', dynamicList)).toBe(false);

    // Fonte desconhecida / removida: fallback seguro sem injeção CSS
    expect(getSourceLabel('removed_source', dynamicList)).toBe('Removed Source');
    expect(getSourceDomain('removed_source', dynamicList)).toBeUndefined();
    expect(matchesSourceDomain('https://removed.example/rom', 'removed_source', dynamicList)).toBe(false);
    expect(resolvePalette('coral; color: red')).toBe(DEFAULT_SOURCE_PALETTE);
    expect(resolvePalette('__proto__')).toBe(DEFAULT_SOURCE_PALETTE);
    expect(resolveTexture('background-image:url(x)')).toBe(DEFAULT_SOURCE_TEXTURE);
    expect(getPaletteThemeTokens('unknown')).toEqual(getPaletteThemeTokens(DEFAULT_SOURCE_PALETTE));
  });

  it('valida domínios HTTPS exatos e subdomínios de cada provedor descoberto', () => {
    expect(matchesSourceDomain('https://romsfun.com/roms/gba/game.html', 'romsfun', TEST_PROVIDERS)).toBe(true);
    expect(matchesSourceDomain('https://www.romsgames.net/gba-rom-game/', 'romsgames', TEST_PROVIDERS)).toBe(true);
    expect(matchesSourceDomain('http://romsfun.com/roms/gba/game.html', 'romsfun', TEST_PROVIDERS)).toBe(false);
    expect(matchesSourceDomain('https://evilromsfun.com/roms/gba/game.html', 'romsfun', TEST_PROVIDERS)).toBe(false);
  });

  it('auto-habilita novos provedores preservando os que o usuário desativou manualmente e fontes temporariamente ausentes', () => {
    const allFive = ['romsfun', 'romspure', 'romsgames', 'wowroms', 'fifthprov'] as const;

    const firstDiscovery = mergeEnabledSources(
      [],
      undefined,
      allFive,
    );
    expect(firstDiscovery.enabledSources).toEqual([...allFive]);
    expect(firstDiscovery.knownSources).toEqual([...allFive]);

    const subsequentLoad = mergeEnabledSources(
      ['romsfun', 'romspure'],
      firstDiscovery.knownSources,
      allFive,
    );
    expect(subsequentLoad.enabledSources).toEqual(['romsfun', 'romspure']);

    // Fonte dinâmica temporariamente ausente permanece preservada em enabledSources/knownSources,
    // enquanto nova fonte com enabled_by_default: false não é auto-habilitada.
    const nonDestructive = mergeEnabledSources(
      ['romsfun', 'temp_absent'],
      ['romsfun', 'romspure', 'temp_absent'],
      [
        { id: 'romsfun', enabled_by_default: true },
        { id: 'romspure', enabled_by_default: true },
        { id: 'new_default_on', enabled_by_default: true },
        { id: 'new_default_off', enabled_by_default: false },
      ],
    );
    expect(nonDestructive.enabledSources).toEqual(['romsfun', 'temp_absent', 'new_default_on']);
    expect(nonDestructive.knownSources).toContain('temp_absent');
    expect(nonDestructive.knownSources).toContain('new_default_off');
  });
});
