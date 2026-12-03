import { writable } from 'svelte/store';

export const AVATAR_MAX = 16 * 1024;
export const ownAvatar = writable('');
export const pictureKind = () => '';
export const profileName = () => '';
export const loadAvatar = () => '';
export const saveAvatar = () => {};
export const pickAvatar = async () => '';
export const publishProfile = async () => {};
export const publisher = () => ({ tick: async () => {} });
export const memberName = () => '';
