// Theme switch: Auto (follow the system) → Light → Dark. Loaded in <head> without defer so
// the saved theme applies before the page draws. The choice is kept per browser.
'use strict';
(() => {
  const KEY = 'nportal.theme';
  const MODES = ['auto', 'light', 'dark'];
  const LABEL = { auto: 'Theme: Auto (follows your system)', light: 'Theme: Light', dark: 'Theme: Dark' };
  const ICON = {
    auto: '<circle cx="8" cy="8" r="6"/><path d="M8 2a6 6 0 0 1 0 12z" fill="currentColor"/>',
    light: '<circle cx="8" cy="8" r="2.8"/><path d="M8 1.2v1.6M8 13.2v1.6M1.2 8h1.6M13.2 8h1.6M3.2 3.2l1.1 1.1M11.7 11.7l1.1 1.1M3.2 12.8l1.1-1.1M11.7 4.3l1.1-1.1"/>',
    dark: '<path d="M13.6 9.9A6 6 0 1 1 6.1 2.4a4.8 4.8 0 0 0 7.5 7.5z"/>',
  };
  const root = document.documentElement;
  let mode = 'auto';
  try { mode = localStorage.getItem(KEY) || 'auto'; } catch (e) { /* storage blocked */ }
  if (!MODES.includes(mode)) mode = 'auto';

  function apply() {
    if (mode === 'auto') delete root.dataset.theme;
    else root.dataset.theme = mode;
    const btn = document.getElementById('theme');
    if (btn) {
      btn.title = LABEL[mode] + '. Click to change.';
      btn.setAttribute('aria-label', LABEL[mode]);
      btn.innerHTML = `<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" aria-hidden="true">${ICON[mode]}</svg>`;
    }
  }
  apply();

  document.addEventListener('DOMContentLoaded', () => {
    apply();
    document.getElementById('theme').addEventListener('click', () => {
      mode = MODES[(MODES.indexOf(mode) + 1) % MODES.length];
      try { if (mode === 'auto') localStorage.removeItem(KEY); else localStorage.setItem(KEY, mode); } catch (e) { /* not saved */ }
      apply();
    });
  });
})();
