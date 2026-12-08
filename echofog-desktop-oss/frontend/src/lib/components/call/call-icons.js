// Icons only the call screens use (Lucide, ISC). They join the shared set when this module loads.
import { ICONS } from '../../icons.js';

Object.assign(ICONS, {
    panelBottom: '<rect width="18" height="18" x="3" y="3" rx="2" /> <path d="M3 15h18" />',
    hand: '<path d="M18 11V6a2 2 0 0 0-2-2a2 2 0 0 0-2 2" /> <path d="M14 10V4a2 2 0 0 0-2-2a2 2 0 0 0-2 2v2" /> <path d="M10 10.5V6a2 2 0 0 0-2-2a2 2 0 0 0-2 2v8" /> <path d="M18 8a2 2 0 1 1 4 0v6a8 8 0 0 1-8 8h-2c-2.8 0-4.5-.86-5.99-2.34l-3.6-3.6a2 2 0 0 1 2.83-2.82L7 15" />',
    ban: '<circle cx="12" cy="12" r="10" /> <path d="m4.9 4.9 14.2 14.2" />',
});
