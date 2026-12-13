import type { CSSProperties, ReactNode } from 'react';

export function ColorPanel({ children, className = '' }: { children: ReactNode; className?: string }) {
  return (
    <div
      style={{ '--lume-color': 'var(--retro-accent)' } as CSSProperties}
      className={`retro-rise retro-lume-rim retro-glass relative isolate overflow-hidden rounded-2xl border p-4 text-paper shadow-2xl sm:rounded-[22px] sm:p-6 lg:p-7 ${className}`}
    >
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-[2px] bg-brand-orange"
      />
      <div
        aria-hidden="true"
        className="retro-lume-wash pointer-events-none absolute inset-0 -z-10"
        style={{ '--lume-color': 'var(--retro-accent)' } as CSSProperties}
      />
      <div
        aria-hidden="true"
        className="retro-grain pointer-events-none absolute inset-0 -z-10"
      />
      {children}
    </div>
  );
}
