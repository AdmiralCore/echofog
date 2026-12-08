import { writable } from 'svelte/store';
import { App } from '../api.js';

// Achievements are counted by the core on this device (docs/protocol/v2/achievements.md). The store
// only keeps the last list and the switch; opening the screen counts again.

/** @type {import('svelte/store').Writable<Array<object>>} */
export const achievements = writable([]);
/** The local "do not show my achievements" switch, as the core saved it. */
export const achievementsHidden = writable(false);
export const achievementsLoading = writable(false);
export const achievementsError = writable('');

/** Asks the core for a fresh list; the personal items are absent when the switch is on. */
export async function loadAchievements() {
  achievementsLoading.set(true);
  achievementsError.set('');
  try {
    const dto = await App.ChatAchievements();
    achievementsHidden.set(!!dto?.hidden);
    achievements.set(Array.isArray(dto?.items) ? dto.items : []);
  } catch (err) {
    achievementsError.set((err && (err.message || String(err))) || '');
    achievements.set([]);
  } finally {
    achievementsLoading.set(false);
  }
}

/** Reads the switch once for the settings screen. */
export async function loadHiddenSwitch() {
  try {
    achievementsHidden.set(!!(await App.AchievementsHidden()));
  } catch (_) {
    /* no core yet: the default (off) stays */
  }
}

/** Stores the switch; the next count leaves the personal items out. */
export async function setHideMine(on) {
  await App.SetAchievementsHidden(!!on);
  achievementsHidden.set(!!on);
  await loadAchievements();
}
