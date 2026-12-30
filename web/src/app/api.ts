import { reactive } from 'vue';

// Toast notification helper
export interface ToastMessage {
  id: string;
  type: 'success' | 'error' | 'warning' | 'info';
  title?: string;
  message: string;
  action?: { label: string; run: () => void };
}

export const toastMessages = reactive<ToastMessage[]>([]);

export function showToast(message: string, type: 'success' | 'error' | 'warning' | 'info' = 'success', title?: string, action?: ToastMessage['action']) {
  const id = Math.random().toString(36).substring(2, 9);
  toastMessages.push({ id, message, type, title, action });
  setTimeout(() => {
    const idx = toastMessages.findIndex(t => t.id === id);
    if (idx !== -1) toastMessages.splice(idx, 1);
  }, action ? 6000 : 4000);
}

