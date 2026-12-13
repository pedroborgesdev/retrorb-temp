import type { CSSProperties } from 'react';
import catalog from './color-catalogue.json';
import { sourcePalettes, sourceTextures } from '../config/providers';
import { tCore, type CoreMessageKey } from '../i18n/core';

// The JSON is the source of truth. Components use roles, never copied hex values.
export const brand = catalog.identidade;
export const retroColors = {
  teal: brand.turquesa,
  coral: brand.coral,
  orange: brand.laranja,
  blue: catalog.paletas['Retro Pop'].find((color) => color.nome === 'Azul Piscina')!.hex,
  green: catalog.paletas['Retro Pop'].find((color) => color.nome === 'Verde Menta')!.hex,
  gold: catalog.paletas['Retro Pop'].find((color) => color.nome === 'Amarelo Solar')!.hex,
};
export type FrameColor = keyof typeof retroColors;
export { sourcePalettes, sourceTextures };
export type ThemeVariables = CSSProperties & Record<`--retro-${string}`, string>;
export const accentOptions: Record<'brand' | 'coral' | 'blue' | 'green', { readonly labelKey: CoreMessageKey; readonly label: string; readonly color: string }> = {
  brand: { labelKey: 'accent.brand', get label() { return tCore('accent.brand'); }, color: brand.laranja },
  coral: { labelKey: 'accent.coral', get label() { return tCore('accent.coral'); }, color: brand.coral },
  blue: { labelKey: 'accent.blue', get label() { return tCore('accent.blue'); }, color: retroColors.blue },
  green: { labelKey: 'accent.green', get label() { return tCore('accent.green'); }, color: retroColors.green },
};

export function themeVariables(theme: 'dark' | 'light', accent: keyof typeof accentOptions): ThemeVariables {
  const base = theme === 'light' ? catalog.bases_ui_claro : {
    fundo_principal: '#1B1C1E', fundo_card: '#26282B', card_jogo: '#26282B', borda: '#3C3F43', texto: '#F5F5F5',
  };
  const color = accentOptions[accent].color;
  return {
    '--retro-canvas': base.fundo_principal,
    '--retro-surface': base.fundo_card,
    '--retro-game-card': base.card_jogo,
    '--retro-sidebar': theme === 'dark' ? '#202123' : base.fundo_card,
    '--retro-brand-surface': catalog.bases_ui.fundo_card,
    '--retro-hover': theme === 'dark' ? '#2E3034' : `color-mix(in srgb, ${base.fundo_card} 88%, ${base.texto})`,
    '--retro-inset': theme === 'dark' ? '#222427' : base.fundo_principal,
    '--retro-line': base.borda,
    '--retro-ink': base.texto,
    '--retro-muted': theme === 'dark' ? '#A4A8AD' : `color-mix(in srgb, ${base.texto} 68%, ${base.fundo_card})`,
    '--retro-accent': theme === 'light' ? `color-mix(in srgb, ${color} 50%, ${brand.tinta})` : color,
    '--retro-on-accent': theme === 'light' ? brand.papel : brand.tinta,
    '--retro-success': theme === 'light' ? brand.petroleo : retroColors.green,
    '--retro-danger': theme === 'light' ? `color-mix(in srgb, ${brand.coral} 55%, ${brand.tinta})` : brand.coral,
    '--retro-paper': brand.papel,
    '--retro-brand-ink': brand.tinta,
    '--retro-teal': brand.turquesa,
    '--retro-petrol': brand.petroleo,
    '--retro-coral': brand.coral,
    '--retro-orange': brand.laranja,
    '--retro-gold': retroColors.gold,
    '--retro-blue': retroColors.blue,
    '--retro-green': retroColors.green,
    '--retro-glass': theme === 'dark' ? 'rgba(22, 24, 28, 0.75)' : 'rgba(246, 247, 250, 0.74)',
    '--retro-glass-hover': theme === 'dark' ? 'rgba(34, 37, 42, 0.84)' : 'rgba(255, 255, 255, 0.86)',
    '--retro-glass-strong': theme === 'dark' ? 'rgba(18, 20, 24, 0.88)' : 'rgba(248, 249, 252, 0.88)',
    '--retro-glass-subtle': theme === 'dark' ? 'rgba(16, 18, 22, 0.62)' : 'rgba(236, 238, 243, 0.64)',
    '--retro-glass-border': theme === 'dark' ? 'rgba(255, 255, 255, 0.10)' : 'rgba(15, 23, 42, 0.12)',
    '--retro-glass-border-hover': theme === 'dark' ? 'rgba(255, 255, 255, 0.20)' : 'rgba(15, 23, 42, 0.22)',
  };
}
