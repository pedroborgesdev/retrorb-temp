import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { spatialTarget, type Direction } from '../lib/spatialNavigation';
import { tCore, useCoreT } from '../i18n/core';

const focusable = 'a[href],button,input,select,textarea,summary,[tabindex="0"]';
const directions: Record<string, Direction> = { ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down' };
const isEditing = (element: Element | null) => Boolean(element?.closest('input,textarea,select,[contenteditable="true"],[role="textbox"],[role="slider"],[role="combobox"][aria-expanded="true"],[role="listbox"]'));
let hasConsoleFocused = false;

function clearConsoleFocus() {
  if (!hasConsoleFocused) return;
  hasConsoleFocused = false;
  document.querySelectorAll('[data-console-focused]').forEach((item) => item.removeAttribute('data-console-focused'));
}

function scope(): Element {
  return document.querySelector('dialog[open]') ?? document.body;
}

function controls(root = scope()): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(focusable)].filter((element) => {
    const rect = element.getBoundingClientRect();
    return element.tabIndex >= 0 && !element.matches(':disabled,[aria-disabled="true"]') && !element.closest('[inert],[hidden]')
      && rect.width > 0 && rect.height > 0 && getComputedStyle(element).visibility !== 'hidden';
  });
}

function focus(element: HTMLElement | undefined) {
  document.querySelectorAll('[data-console-focused]').forEach((item) => item.removeAttribute('data-console-focused'));
  hasConsoleFocused = Boolean(element);
  element?.setAttribute('data-console-focused', '');
  element?.focus({ preventScroll: true });
  element?.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' });
}

function move(direction: Direction) {
  const active = document.activeElement as HTMLElement | null;
  const items = controls();
  if (!active || !items.includes(active)) {
    focus(items.find((item) => item.closest('main')) ?? items[0]);
    return;
  }
  const candidates = items.filter((item) => item !== active);
  const target = spatialTarget(active.getBoundingClientRect(), candidates.map((item) => item.getBoundingClientRect()), direction);
  if (target >= 0) focus(candidates[target]);
}

function switchTab(delta: number) {
  const root = document.activeElement?.closest('[data-console-tabs]') ?? scope().querySelector('[data-console-tabs]');
  if (!root) return;
  const tabs = controls(root).filter((item) => item.hasAttribute('data-console-tab'));
  if (!tabs.length) return;
  const selected = tabs.findIndex((item) => item.getAttribute('aria-pressed') === 'true' || item.getAttribute('aria-selected') === 'true');
  const next = tabs[(Math.max(selected, 0) + delta + tabs.length) % tabs.length];
  next.click();
  focus(next);
}

export function ConsoleNavigation() {
  const t = useCoreT();
  const navigate = useNavigate();
  const [usingGamepad, setUsingGamepad] = useState(false);
  const [selecting, setSelecting] = useState(false);
  useEffect(() => {
    let frame = 0;
    let lastDirection = '';
    let repeatAt = 0;
    let previousButtons: boolean[] = [];
    let previousPad = '';
    let editingSelect: HTMLSelectElement | null = null;
    let editingListbox: HTMLElement | null = null;
    let gamepadActive = false;
    let selectingActive = false;
    const markGamepad = (next: boolean) => {
      if (gamepadActive !== next) {
        gamepadActive = next;
        setUsingGamepad(next);
      }
    };
    const markSelecting = (next: boolean) => {
      if (selectingActive !== next) {
        selectingActive = next;
        setSelecting(next);
      }
    };
    const endSelection = () => { editingSelect = null; editingListbox = null; markSelecting(false); };
    const back = () => {
      const dialog = document.querySelector<HTMLDialogElement>('dialog[open]');
      if (dialog) (dialog.querySelector<HTMLButtonElement>('[data-modal-close]') ?? dialog.querySelector<HTMLButtonElement>(`button[aria-label="${tCore('ui.close')}"]`))?.click();
      else navigate(-1);
    };
    const keyboard = (event: KeyboardEvent) => {
      if (!event.isTrusted) return;
      markGamepad(false);
      endSelection();
      if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || isEditing(event.target as Element)) return;
      if (event.key === 'Escape') {
        if (!document.querySelector('dialog[open]')) { event.preventDefault(); back(); }
        return;
      }

      if (document.querySelector('dialog[open] [data-console-gallery]') && ['ArrowLeft', 'ArrowRight'].includes(event.key)) return;
      const direction = directions[event.key];
      if (direction) { event.preventDefault(); move(direction); }
    };
    const mouse = () => {
      if (gamepadActive) markGamepad(false);
      if (selectingActive || editingSelect || editingListbox) endSelection();
      clearConsoleFocus();
    };
    const focusChanged = (event: FocusEvent) => {
      if (!hasConsoleFocused) return;
      let kept = false;
      document.querySelectorAll('[data-console-focused]').forEach((item) => {
        if (item !== event.target) item.removeAttribute('data-console-focused');
        else kept = true;
      });
      hasConsoleFocused = kept;
    };
    const hasConnectedGamepad = () => {
      if (typeof navigator.getGamepads !== 'function') return false;
      try {
        const rawPads = navigator.getGamepads();
        if (!rawPads) return false;
        for (let i = 0; i < rawPads.length; i += 1) {
          if (rawPads[i]?.connected) return true;
        }
        return false;
      } catch {
        return false;
      }
    };
    const stopPolling = () => {
      if (frame !== 0) {
        cancelAnimationFrame(frame);
        frame = 0;
      }
    };
    const startPolling = () => {
      if (frame === 0 && !document.hidden && typeof navigator.getGamepads === 'function') {
        frame = requestAnimationFrame(poll);
      }
    };
    const disconnected = () => {
      previousButtons = [];
      lastDirection = '';
      endSelection();
      markGamepad(false);
      if (!hasConnectedGamepad()) stopPolling();
    };
    const onVisibilityChange = () => {
      if (document.hidden) stopPolling();
      else if (hasConnectedGamepad()) startPolling();
    };
    const poll = (now: number) => {
      if (document.hidden) {
        frame = 0;
        return;
      }
      let anyConnected = false;
      let pad: Gamepad | null = null;
      try {
        const rawPads = navigator.getGamepads?.();
        if (rawPads) {
          for (let i = 0; i < rawPads.length; i += 1) {
            const candidate = rawPads[i];
            if (!candidate?.connected) continue;
            anyConnected = true;
            if (!pad && candidate.mapping === 'standard') pad = candidate;
          }
        }
      } catch { /* Browser policy may disable Gamepad API. */ }

      if (!anyConnected) {
        previousPad = '';
        previousButtons = [];
        lastDirection = '';
        frame = 0;
        return;
      }

      if (pad) {
        const identity = `${pad.index}:${pad.id}`;
        if (previousPad !== identity) { previousPad = identity; previousButtons = []; lastDirection = ''; }
        const buttons = pad.buttons.map((button) => button.pressed);
        const pressed = (index: number) => buttons[index] && !previousButtons[index];
        const x = pad.axes[0] ?? 0;
        const y = pad.axes[1] ?? 0;
        const key = buttons[14] ? 'ArrowLeft' : buttons[15] ? 'ArrowRight' : buttons[12] ? 'ArrowUp' : buttons[13] ? 'ArrowDown'
          : Math.max(Math.abs(x), Math.abs(y)) < 0.55 ? '' : Math.abs(x) > Math.abs(y) ? (x < 0 ? 'ArrowLeft' : 'ArrowRight') : (y < 0 ? 'ArrowUp' : 'ArrowDown');
        if (editingListbox && (!editingListbox.isConnected || editingListbox.getAttribute('aria-expanded') !== 'true')) {
          endSelection();
        }
        if (key && (key !== lastDirection || now >= repeatAt)) {
          if (editingListbox) {
            if (key === 'ArrowUp' || key === 'ArrowDown') {
              editingListbox.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
            }
          } else if (editingSelect && document.activeElement === editingSelect && editingSelect.isConnected) {
            if (key === 'ArrowUp' || key === 'ArrowDown') {
              const options = [...editingSelect.options];
              const delta = key === 'ArrowDown' ? 1 : -1;
              let index = editingSelect.selectedIndex + delta;
              while (index >= 0 && index < options.length && options[index].disabled) index += delta;
              if (index >= 0 && index < options.length) {
                editingSelect.selectedIndex = index;
                editingSelect.dispatchEvent(new Event('change', { bubbles: true }));
              }
            }
          } else {
            endSelection();
            if (document.querySelector('dialog[open] [data-console-gallery]') && ['ArrowLeft', 'ArrowRight'].includes(key)) {
              window.dispatchEvent(new KeyboardEvent('keydown', { key, cancelable: true }));
            } else move(directions[key]);
          }
          markGamepad(true);
          repeatAt = now + (key === lastDirection ? 150 : 350);
        }
        lastDirection = key;
        if (pressed(0)) {
          if (editingListbox) {
            editingListbox.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
            if (editingListbox.dataset.multiple !== 'true') endSelection();
          } else if (editingSelect) endSelection();
          else if (document.activeElement instanceof HTMLSelectElement) { editingSelect = document.activeElement; markSelecting(true); }
          else if (document.activeElement instanceof HTMLElement && document.activeElement.matches('[role="combobox"][aria-haspopup="listbox"]')) {
            const target = document.activeElement;
            target.click();
            editingListbox = target;
            markSelecting(true);
          }
          else if (!(document.activeElement instanceof HTMLElement) || !controls().includes(document.activeElement)) move('down');
          else document.activeElement.click();
          markGamepad(true);
        }
        if (pressed(1)) {
          if (editingListbox) {
            editingListbox.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
            endSelection();
          } else if (editingSelect) endSelection();
          else back();
          markGamepad(true);
        }
        if (!editingSelect && !editingListbox) {
          if (pressed(4)) { switchTab(-1); markGamepad(true); }
          if (pressed(5)) { switchTab(1); markGamepad(true); }
          if (pressed(9) && !document.querySelector('dialog[open]')) {
            const menu = document.querySelector<HTMLElement>('[data-console-menu]');
            if (menu && menu.getBoundingClientRect().width > 0) menu.click();
            focus(document.querySelector<HTMLElement>('nav[data-main-nav] a') ?? undefined);
            markGamepad(true);
          }
        }
        previousButtons = buttons;
      } else { previousPad = ''; previousButtons = []; lastDirection = ''; }
      frame = requestAnimationFrame(poll);
    };
    window.addEventListener('keydown', keyboard);
    window.addEventListener('pointerdown', mouse);
    window.addEventListener('pointermove', mouse);
    window.addEventListener('gamepadconnected', startPolling);
    window.addEventListener('gamepaddisconnected', disconnected);
    window.addEventListener('focusin', focusChanged);
    document.addEventListener('visibilitychange', onVisibilityChange);
    if (hasConnectedGamepad()) startPolling();
    return () => {
      stopPolling();
      window.removeEventListener('keydown', keyboard);
      window.removeEventListener('pointerdown', mouse);
      window.removeEventListener('pointermove', mouse);
      window.removeEventListener('gamepadconnected', startPolling);
      window.removeEventListener('gamepaddisconnected', disconnected);
      window.removeEventListener('focusin', focusChanged);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [navigate]);
  return usingGamepad ? <div aria-label={t('gamepad.controlsAria')} className="pointer-events-none fixed bottom-[64px] left-1/2 z-40 flex -translate-x-1/2 gap-4 whitespace-nowrap rounded-full border border-line bg-sidebar px-4 py-2 text-[11px] text-muted shadow-lg md:bottom-3"><span><b className="mr-1 text-accent">A</b>{selecting ? t('gamepad.confirm') : t('gamepad.select')}</span><span><b className="mr-1 text-ink">B</b>{selecting ? t('gamepad.closeSelection') : t('gamepad.back')}</span><span className="hidden sm:inline">{selecting ? t('gamepad.optionsHint') : t('gamepad.tabsHint')}</span></div> : null;
}
