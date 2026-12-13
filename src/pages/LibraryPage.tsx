import { useEffect, useState } from 'react';
import { BookOpen } from 'lucide-react';
import { Link } from 'react-router-dom';
import { useInstalledGames } from '../hooks/useInstalledGames';
import { button, EmptyState, LoadingState } from '../components/ui';
import { LibrarySidebar } from '../components/LibrarySidebar';
import { useCatalogT } from '../i18n/catalog';
import { InstalledGameView } from './InstalledGamePage';

function useIsDesktop(): boolean {
  const [isDesktop, setIsDesktop] = useState(() =>
    typeof window === 'undefined' || typeof window.matchMedia !== 'function'
      ? true
      : window.matchMedia('(min-width: 768px)').matches,
  );

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mql = window.matchMedia('(min-width: 768px)');
    const update = () => setIsDesktop(mql.matches);
    update();
    mql.addEventListener('change', update);
    return () => mql.removeEventListener('change', update);
  }, []);

  return isDesktop;
}

export function LibraryPage() {
  const t = useCatalogT();
  const isDesktop = useIsDesktop();
  const { data, isPending } = useInstalledGames();
  const installedGames = data?.games ?? [];

  if (isPending && installedGames.length === 0) {
    return <LoadingState label={t('library.loadingLabel')} ariaLabel={t('library.loadingAria')} />;
  }

  if (installedGames.length === 0) {
    return (
      <EmptyState
        icon={BookOpen}
        title={t('library.emptyTitle')}
        description={t('library.emptyDescription')}
      >
        <Link to="/explore" className={button}>
          {t('library.emptyAction')}
        </Link>
      </EmptyState>
    );
  }

  if (!isDesktop) {
    return <LibrarySidebar fullWidth />;
  }

  return <InstalledGameView key={installedGames[0].code} manifest={installedGames[0]} />;
}
