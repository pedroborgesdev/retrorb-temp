import type { QueryClient } from '@tanstack/react-query';

export async function invalidateLaunchboxQueries(client: QueryClient): Promise<void> {
  await Promise.all(
    ['search', 'search-group', 'game', 'launchbox-game', 'installed-games', 'installed-game']
      .map((key) => client.invalidateQueries({ queryKey: [key] })),
  );
}
