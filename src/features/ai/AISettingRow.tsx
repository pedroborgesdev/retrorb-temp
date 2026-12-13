import type { ReactNode } from 'react';

export function AISettingRow({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line py-3.5 last:border-0 sm:py-4">
    <div className="min-w-0 flex-1 basis-56">
      <h3 className="text-xs font-medium text-ink">{title}</h3>
      <p className="mt-1 max-w-lg text-[11px] leading-4 text-muted sm:leading-5">{description}</p>
    </div>
    {children}
  </div>;
}

export function AIToggle({ label, checked, onChange }: { label: string; checked: boolean; onChange: (value: boolean) => void }) {
  return <button type="button" role="switch" aria-checked={checked} aria-label={label} onClick={() => onChange(!checked)}
    className={`flex h-5 w-9 items-center rounded-full p-0.5 transition-colors focus-visible:outline-2 focus-visible:outline-accent ${checked ? 'bg-accent' : 'bg-line'}`}>
    <span aria-hidden="true" className={`size-4 rounded-full bg-white shadow-sm transition-transform ${checked ? 'translate-x-4' : ''}`} />
  </button>;
}
