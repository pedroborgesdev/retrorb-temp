import { createContext, useContext, useEffect, useState, type ReactNode } from 'react';
import { desktopApi } from '../api/desktop';

const FullscreenContext = createContext(false);

export function WindowChromeProvider({ children }: { children: ReactNode }) {
  const [nativeFullscreen, setNativeFullscreen] = useState(false);
  const [documentFullscreen, setDocumentFullscreen] = useState(false);
  useEffect(() => {
    let active = true;
    let revision = 0;
    const unsubscribe = desktopApi.onFullscreenChanged((fullscreen) => {
      revision++;
      setNativeFullscreen(fullscreen);
    });
    const initialRevision = revision;
    void desktopApi.isFullscreen().then((fullscreen) => {
      // A delayed initial reply must not undo a newer window event.
      if (active && revision === initialRevision) setNativeFullscreen(fullscreen);
    }).catch(() => {});
    const syncDocumentFullscreen = () => setDocumentFullscreen(Boolean(document.fullscreenElement));
    syncDocumentFullscreen();
    document.addEventListener('fullscreenchange', syncDocumentFullscreen);
    return () => {
      active = false;
      unsubscribe();
      document.removeEventListener('fullscreenchange', syncDocumentFullscreen);
    };
  }, []);
  return <FullscreenContext.Provider value={nativeFullscreen || documentFullscreen}>{children}</FullscreenContext.Provider>;
}

export function useTitlebarVisible(): boolean {
  const fullscreen = useContext(FullscreenContext);
  return desktopApi.available && !fullscreen;
}
