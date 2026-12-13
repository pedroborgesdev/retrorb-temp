import { useState } from 'react';
import { Eye, EyeOff, KeyRound, RotateCcw } from 'lucide-react';
import { useCoreT } from '../../i18n/core';
import { useLibrary } from '../../store/useLibrary';
import { button, input } from '../../components/ui';
import { DEFAULT_HF_MODEL, HF_MODEL_PRESETS } from './config';
import { AISettingRow as Setting } from './AISettingRow';

export function APIDescriptionSettings() {
  const t = useCoreT();
  const preferences = useLibrary((s) => s.preferences);
  const set = useLibrary((s) => s.setPreferences);
  const [showKey, setShowKey] = useState(false);
  const hasHfKey = Boolean(preferences.hfApiKey.trim());
  const currentModel = preferences.hfModel.trim() || DEFAULT_HF_MODEL;
  return <>
    <Setting
      title={t('settings.ai.hfKeyTitle')}
      description={t('settings.ai.hfKeyDesc')}
    >
      <div className="flex w-full flex-col gap-2 sm:max-w-sm">
        <div className="flex items-center gap-1.5">
          <div className="relative flex-1">
            <KeyRound
              size={14}
              aria-hidden="true"
              className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-muted"
            />
            <input
              aria-label={t('settings.ai.hfKeyTitle')}
              type={showKey ? 'text' : 'password'}
              value={preferences.hfApiKey}
              onChange={(event) => set({ hfApiKey: event.target.value })}
              placeholder="hf_..."
              autoComplete="off"
              spellCheck={false}
              className={`${input} pl-9 pr-9 font-mono text-xs`}
            />
            <button
              type="button"
              aria-label={
                showKey ? t('settings.captchas.hideKey') : t('settings.captchas.showKey')
              }
              onClick={() => setShowKey((visible) => !visible)}
              className="absolute right-2 top-1/2 -translate-y-1/2 rounded-md p-1 text-muted transition-colors hover:bg-hover hover:text-ink"
            >
              {showKey ? <EyeOff size={14} /> : <Eye size={14} />}
            </button>
          </div>
          {hasHfKey && (
            <button type="button" className={button} onClick={() => set({ hfApiKey: '' })}>
              {t('settings.captchas.clear')}
            </button>
          )}
        </div>
        <div className="flex items-center justify-between text-[11px]">
          <span
            className={`inline-flex items-center gap-1.5 font-medium ${
              hasHfKey ? 'text-success' : 'text-muted'
            }`}
          >
            <span
              aria-hidden="true"
              className={`size-1.5 rounded-full ${hasHfKey ? 'bg-success' : 'bg-line'}`}
            />
            {hasHfKey ? t('settings.ai.configured') : t('settings.ai.notConfigured')}
          </span>
          <span className="text-muted">{t('settings.ai.recommendedPermission')}</span>
        </div>
      </div>
    </Setting>

    <Setting
      title={t('settings.ai.modelTitle')}
      description={t('settings.ai.modelDesc')}
    >
      <div className="flex w-full flex-col gap-2 sm:max-w-sm">
        <div className="flex items-center gap-1.5">
          <input
            aria-label={t('settings.ai.modelAria')}
            type="text"
            value={preferences.hfModel}
            onChange={(event) => set({ hfModel: event.target.value })}
            placeholder={DEFAULT_HF_MODEL}
            spellCheck={false}
            className={`${input} font-mono text-xs`}
          />
          {currentModel !== DEFAULT_HF_MODEL && (
            <button
              type="button"
              title={t('settings.ai.restoreDefaultModel')}
              aria-label={t('settings.ai.restoreDefaultModel')}
              className={button}
              onClick={() => set({ hfModel: DEFAULT_HF_MODEL })}
            >
              <RotateCcw size={13} />
            </button>
          )}
        </div>
        <div className="flex flex-wrap gap-1.5">
          {HF_MODEL_PRESETS.map((preset) => {
            const selected = currentModel === preset;
            return (
              <button
                key={preset}
                type="button"
                onClick={() => set({ hfModel: preset })}
                className={`rounded-lg border px-2 py-1 font-mono text-[10px] transition-colors ${
                  selected
                    ? 'retro-glass border-accent/50 bg-accent/15 font-semibold text-accent'
                    : 'retro-glass-interactive text-muted hover:border-muted/60 hover:text-ink'
                }`}
              >
                {preset}
                {preset === DEFAULT_HF_MODEL ? t('settings.ai.defaultSuffix') : ''}
              </button>
            );
          })}
        </div>
      </div>
    </Setting>
  </>;
}
