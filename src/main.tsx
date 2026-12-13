import React from 'react';
import ReactDOM from 'react-dom/client';
import '@fontsource/plus-jakarta-sans/latin-400.css';
import '@fontsource/plus-jakarta-sans/latin-500.css';
import '@fontsource/plus-jakarta-sans/latin-600.css';
import '@fontsource/plus-jakarta-sans/latin-700.css';
import '@fontsource/space-grotesk/latin-500.css';
import '@fontsource/space-grotesk/latin-600.css';
import '@fontsource/space-grotesk/latin-700.css';
import '@fontsource/jetbrains-mono/latin-400.css';
import '@fontsource/jetbrains-mono/latin-500.css';
import '@fontsource/jetbrains-mono/latin-600.css';
import './styles.css';
import App from './App';
import { syncAnimationsAttribute } from './lib/animations';
import { initFrontendTracing, logInfo } from './lib/logger';
import { desktopApi } from './api/desktop';
import { syncDocumentLang } from './i18n';
import { useLibrary } from './store/useLibrary';

syncAnimationsAttribute(useLibrary.getState().preferences.animationsEnabled);
syncDocumentLang(useLibrary.getState().preferences.language);
initFrontendTracing();
logInfo('ui.lifecycle', 'Application initialized', { desktop: desktopApi.available });

if (typeof window !== 'undefined') {
  window.addEventListener('dragstart', (event) => {
    const target = event.target;
    if (
      target instanceof Element &&
      (target.tagName === 'IMG' || target.closest('img') !== null || target.querySelector('img') !== null)
    ) {
      event.preventDefault();
    }
  });
}

ReactDOM.createRoot(document.getElementById('root')!).render(<React.StrictMode><App /></React.StrictMode>);
