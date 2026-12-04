import { isExtensionPage } from '../lib/settings';

// openPage opens the full page at hash, reusing the app.html tab already
// open (the worker finds it). Outside the extension: a new window.
export function openPage(hash = '') {
  if (isExtensionPage()) {
    void chrome.runtime.sendMessage({ type: 'open-page', hash });
    return;
  }
  window.open('app.html' + hash, '_blank');
}
