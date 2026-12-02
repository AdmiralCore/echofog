import { skin } from './skin.js';
import { SKINS } from '../skins.js';
import { assetsFor, isLandscape } from '../look/art.js';

/**
 * The drawn layers of the landscape themes (LOOK-10): hills, ridges, pines, clouds, stars and the aurora ridge are made by
 * lib/look/art.js as SVG addresses and set as custom properties (--s-*) on <html>, only for the theme that is chosen. A change
 * of theme takes the old ones away. <html data-glass> marks the themes whose panels show the scene through (the registry's flag):
 * skins-landscapes.css draws the glass only under it. Nothing is made for any other theme.
 */
let set = [];

export const scene = {
  apply(id) {
    if (typeof document === 'undefined') return;
    const root = document.documentElement;
    for (const k of set) root.style.removeProperty(k);
    set = [];
    if (!isLandscape(id)) {
      delete root.dataset.glass;
      return;
    }
    const a = assetsFor(id);
    for (const [k, v] of Object.entries(a)) {
      root.style.setProperty(k, v);
      set.push(k);
    }
    const s = SKINS.find((x) => x.id === id);
    if (s && s.glass) root.dataset.glass = '';
    else delete root.dataset.glass;
  },
};

skin.subscribe((id) => scene.apply(id));
