import { create } from 'zustand';
import type { DownloadTask } from '../types/contracts';
import { downloadTaskSchema } from '../types/contracts';
import { downloadsApi } from '../api/downloads';
import { libraryApi, type RegisterInstalledPayload } from '../api/library';

export interface DownloadsAdapter {
  start: typeof downloadsApi.start;
  cancel: typeof downloadsApi.cancel;
  retry: typeof downloadsApi.retry;
  list: typeof downloadsApi.list;
  onChanged: typeof downloadsApi.onChanged;
}

const pendingInstallMetadata = new Map<string, RegisterInstalledPayload>();

export function setPendingInstallMetadata(taskId: string, payload: RegisterInstalledPayload): void {
  pendingInstallMetadata.set(taskId, payload);
}

export function takePendingInstallMetadata(taskId: string): RegisterInstalledPayload | undefined {
  const entry = pendingInstallMetadata.get(taskId);
  if (entry) pendingInstallMetadata.delete(taskId);
  return entry;
}

interface DownloadState {
  tasks: DownloadTask[];
  initialized: boolean;
  initialize: () => Promise<() => void>;
  record: (task: DownloadTask) => void;
  syncServerTasks: (serverTasks: DownloadTask[]) => void;
  pause: (id: string) => Promise<void>;
  resume: (id: string) => Promise<void>;
  cancel: (id: string) => Promise<void>;
  retry: (id: string) => Promise<void>;
}

function applyTask(tasks: DownloadTask[], task: DownloadTask) {
  const remaining = tasks.filter((current) => current.id !== task.id);
  if (task.status === 'cancelled') return remaining;
  return [task, ...remaining]
    .sort((left, right) => right.startedAt.localeCompare(left.startedAt));
}

export function createDownloadsStore(adapter: DownloadsAdapter) {
  return create<DownloadState>((set, get) => ({
    tasks: [],
    initialized: false,
    record: (task) => set((state) => ({ tasks: applyTask(state.tasks, task) })),
    syncServerTasks: (serverTasks) => set((state) => {
      const desktopOnly = state.tasks.filter((t) => t.platform === 'desktop');
      const activeServer = serverTasks.filter((t) => t.status !== 'cancelled');
      const merged = [...desktopOnly, ...activeServer]
        .sort((left, right) => right.startedAt.localeCompare(left.startedAt));
      return { tasks: merged };
    }),
    initialize: async () => {
      const listed = await adapter.list();
      const tasks = listed
        .flatMap((value) => {
          const parsed = downloadTaskSchema.safeParse(value);
          return parsed.success && parsed.data.status !== 'cancelled' ? [parsed.data] : [];
        })
        .sort((left, right) => right.startedAt.localeCompare(left.startedAt));
      set({ tasks, initialized: true });
      const unsubscribe = adapter.onChanged((value) => {
        const parsed = downloadTaskSchema.safeParse(value);
        if (parsed.success) set((state) => ({ tasks: applyTask(state.tasks, parsed.data) }));
      });
      return unsubscribe;
    },
    pause: async (id) => {
      const value = await libraryApi.pauseDownload(id);
      const parsed = downloadTaskSchema.safeParse(value);
      if (parsed.success) set((state) => ({ tasks: applyTask(state.tasks, parsed.data) }));
    },
    resume: async (id) => {
      const target = get().tasks.find((t) => t.id === id);
      const value =
        target?.platform === 'web' && id.startsWith('srv-')
          ? await libraryApi.resumeDownload(id)
          : await adapter.retry(id);
      const parsed = downloadTaskSchema.safeParse(value);
      if (parsed.success) set((state) => ({ tasks: applyTask(state.tasks, parsed.data) }));
    },
    cancel: async (id) => {
      const target = get().tasks.find((t) => t.id === id);
      if (target?.platform === 'web' && id.startsWith('srv-')) {
        await libraryApi.cancelDownload(id);
        set((state) => ({ tasks: state.tasks.filter((current) => current.id !== id) }));
        return;
      }
      pendingInstallMetadata.delete(id);
      await adapter.cancel(id);
      set((state) => ({ tasks: state.tasks.filter((current) => current.id !== id) }));
    },
    retry: async (id) => {
      const target = get().tasks.find((t) => t.id === id);
      const value =
        target?.platform === 'web' && id.startsWith('srv-')
          ? await libraryApi.retryDownload(id)
          : await adapter.retry(id);
      const parsed = downloadTaskSchema.safeParse(value);
      if (parsed.success) set((state) => ({ tasks: applyTask(state.tasks, parsed.data) }));
    },
  }));
}

export const useDownloads = createDownloadsStore(downloadsApi);
